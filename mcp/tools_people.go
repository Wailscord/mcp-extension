package mcp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/snowflake"
)

const opRequestGuildMembers = 8

const memberTimeout = 10 * time.Second

type member struct {
	User                       *user    `json:"user,omitempty"`
	Nick                       string   `json:"nick,omitempty"`
	Roles                      []string `json:"roles,omitempty"`
	JoinedAt                   string   `json:"joined_at,omitempty"`
	PremiumSince               string   `json:"premium_since,omitempty"`
	CommunicationDisabledUntil string   `json:"communication_disabled_until,omitempty"`
	Pending                    bool     `json:"pending,omitempty"`
}

func (s *session) member(raw json.RawMessage, gid, uid snowflake.ID) (member, bool) {
	var m *struct {
		member
		GuildID snowflake.ID `json:"guild_id"`
		UserID  snowflake.ID `json:"user_id"`
	}
	if json.Unmarshal(raw, &m) != nil || m == nil || m.GuildID != 0 && m.GuildID != gid {
		return member{}, false
	}
	if m.User == nil {
		if m.UserID == 0 && (m.Roles != nil || m.JoinedAt != "") {
			m.UserID = uid
		}
		m.User = &user{ID: m.UserID}
	}
	if m.User.ID == 0 || uid != 0 && m.User.ID != uid || m.UserID != 0 && m.UserID != m.User.ID {
		return member{}, false
	}
	m.User.trim(s)
	return m.member, true
}

type listMembersIn struct {
	GuildID string   `json:"guild_id" jsonschema:"server ID"`
	Query   string   `json:"query,omitempty" jsonschema:"start of a username or nickname"`
	UserIDs []string `json:"user_ids,omitempty" jsonschema:"user IDs to look up instead of a query"`
	Limit   int      `json:"limit,omitempty" jsonschema:"maximum number of members, default 25"`
}

func listMembers(ctx context.Context, s *session, in listMembersIn) (any, error) {
	gid, err := s.readGuild(in.GuildID)
	if err != nil {
		return nil, err
	}
	if s.st().lurking(gid) {
		return nil, errors.New("Discord doesn't list the members of a server in preview mode")
	}
	limit := in.Limit
	if limit <= 0 || limit > 100 {
		limit = 25
	}
	nonce := rand.Text()[:16]
	d := map[string]any{"guild_id": []string{gid.String()}, "presences": false, "nonce": nonce}
	switch {
	case len(in.UserIDs) > 0:
		ids := make([]string, 0, len(in.UserIDs))
		for _, raw := range in.UserIDs {
			id, err := parseID("user_ids", raw)
			if err != nil {
				return nil, err
			}
			ids = append(ids, id.String())
		}
		d["user_ids"] = ids
	case in.Query != "":
		d["query"], d["limit"] = in.Query, limit
	default:
		return nil, errors.New("set query or user_ids")
	}
	w := s.e.members.start(nonce, gid)
	defer s.e.members.cancel(nonce)
	if !s.active() {
		return nil, errGrantChanged
	}
	if err := s.d.GatewaySend(ctx, opRequestGuildMembers, d); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, memberTimeout)
	defer cancel()
	select {
	case <-w.done:
	case <-ctx.Done():
		return nil, errors.New("the member request timed out")
	}
	if !s.guildReadable(gid) {
		return nil, notFound("server")
	}
	out := []member{}
	for _, raw := range w.members {
		if m, ok := s.member(raw, gid, 0); ok {
			out = append(out, m)
		}
	}
	return map[string]any{"members": out}, nil
}

type memberRequests struct {
	mu      sync.Mutex
	waiting map[string]*memberWait
}

type memberWait struct {
	guildID snowflake.ID
	members []json.RawMessage
	done    chan struct{}
}

func newMemberRequests() *memberRequests {
	return &memberRequests{waiting: map[string]*memberWait{}}
}

func (m *memberRequests) start(nonce string, gid snowflake.ID) *memberWait {
	w := &memberWait{guildID: gid, done: make(chan struct{})}
	m.mu.Lock()
	m.waiting[nonce] = w
	m.mu.Unlock()
	return w
}

func (m *memberRequests) cancel(nonce string) {
	m.mu.Lock()
	delete(m.waiting, nonce)
	m.mu.Unlock()
}

func (m *memberRequests) dispatch(ev sdk.Event) {
	d, ok := ev.Dispatch()
	if !ok {
		return
	}
	var chunk struct {
		GuildID    snowflake.ID      `json:"guild_id"`
		Nonce      string            `json:"nonce"`
		Members    []json.RawMessage `json:"members"`
		ChunkIndex int               `json:"chunk_index"`
		ChunkCount int               `json:"chunk_count"`
	}
	if json.Unmarshal(d.Data, &chunk) != nil || chunk.Nonce == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	w := m.waiting[chunk.Nonce]
	if w == nil || w.guildID != chunk.GuildID {
		return
	}
	w.members = append(w.members, chunk.Members...)
	if chunk.ChunkIndex >= chunk.ChunkCount-1 {
		delete(m.waiting, chunk.Nonce)
		close(w.done)
	}
}

type memberIn struct {
	GuildID string `json:"guild_id" jsonschema:"server ID"`
	UserID  string `json:"user_id" jsonschema:"user ID"`
}

func getMember(ctx context.Context, s *session, in memberIn) (any, error) {
	gid, err := s.readGuild(in.GuildID)
	if err != nil {
		return nil, err
	}
	uid, err := parseID("user_id", in.UserID)
	if err != nil {
		return nil, err
	}
	if raw, ok := s.st().Lookup(sdk.EntityMember, gid, uid); ok {
		m, valid := s.member(raw, gid, uid)
		if !valid {
			return nil, notFound("member")
		}
		return m, nil
	}
	p, err := s.fetchProfile(ctx, uid, gid, false)
	if err != nil || p.GuildMember == nil {
		return nil, notFound("member")
	}
	return p.GuildMember, nil
}

type profileFields struct {
	User        user `json:"user"`
	UserProfile *struct {
		Bio      string `json:"bio,omitempty"`
		Pronouns string `json:"pronouns,omitempty"`
	} `json:"user_profile,omitempty"`
	PremiumSince  string        `json:"premium_since,omitempty"`
	MutualGuilds  []mutualGuild `json:"mutual_guilds,omitempty"`
	MutualFriends []user        `json:"mutual_friends,omitempty"`
}

type profile struct {
	profileFields
	ConnectedAccounts []profileConnection `json:"connected_accounts,omitempty"`
	GuildMember       *member             `json:"guild_member,omitempty"`
}

type profileConnection struct {
	Type     string `json:"type"`
	Name     string `json:"name"`
	Verified bool   `json:"verified,omitempty"`
}

type connectionData struct {
	profileConnection
	ID         string          `json:"id"`
	Visibility json.RawMessage `json:"visibility"`
	Settings   json.RawMessage `json:"settings"`
	Hidden     bool            `json:"hidden"`
	Revoked    bool            `json:"revoked"`
}

func accountText(text string) bool {
	return strings.TrimSpace(text) != "" && text != "." && text != ".." && !strings.ContainsFunc(text, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
	})
}

func (c connectionData) public() bool {
	if c.Hidden || c.Revoked || c.Settings != nil || c.Visibility != nil && string(c.Visibility) != "1" {
		return false
	}
	switch c.Type {
	case "amazon-music", "battlenet", "bluesky", "bungie", "crunchyroll", "domain", "ebay", "epicgames",
		"facebook", "github", "instagram", "leagueoflegends", "letterboxd", "mastodon", "meta_quest_or_horizon",
		"paypal", "playstation", "reddit", "riotgames", "roblox", "samsung", "skype", "spotify", "steam",
		"tiktok", "twitch", "twitter", "twitter_legacy", "xbox", "youtube":
		return accountText(c.ID) && accountText(c.Name)
	}
	return false
}

type mutualGuild struct {
	ID   snowflake.ID `json:"id"`
	Nick string       `json:"nick,omitempty"`
}

func (s *session) fetchProfile(ctx context.Context, uid, gid snowflake.ID, full bool) (profile, error) {
	friends := full && s.policy().ClassAccess(ClassRelationships).Read
	q := url.Values{
		"with_mutual_guilds":  {strconv.FormatBool(full)},
		"with_mutual_friends": {strconv.FormatBool(friends)},
	}
	if !gid.IsZero() {
		q.Set("guild_id", gid.String())
	}
	var response struct {
		profileFields
		Private           bool              `json:"private"`
		ConnectedAccounts []json.RawMessage `json:"connected_accounts"`
		GuildMember       json.RawMessage   `json:"guild_member"`
	}
	if err := s.get(ctx, "/users/"+uid.String()+"/profile", q, &response); err != nil {
		return profile{}, err
	}
	if response.User.ID != uid {
		return profile{}, notFound("user")
	}
	if gid != 0 && !s.guildReadable(gid) {
		return profile{}, notFound("server")
	}
	p := profile{profileFields: response.profileFields}
	p.User.trim(s)
	if gid != 0 && response.GuildMember != nil {
		if m, ok := s.member(response.GuildMember, gid, uid); ok {
			m.User = &p.User
			p.GuildMember = &m
		}
	}
	if !full {
		return p, nil
	}
	if response.Private {
		p.UserProfile, p.PremiumSince = nil, ""
	} else {
		for _, account := range response.ConnectedAccounts {
			var c connectionData
			if json.Unmarshal(account, &c) == nil && c.public() {
				p.ConnectedAccounts = append(p.ConnectedAccounts, c.profileConnection)
			}
		}
	}
	p.MutualGuilds = slices.DeleteFunc(p.MutualGuilds, func(g mutualGuild) bool { return !s.guildReadable(g.ID) })
	if !friends {
		p.MutualFriends = nil
	}
	for i := range p.MutualFriends {
		p.MutualFriends[i].trim(s)
	}
	return p, nil
}

type userIn struct {
	UserID  string `json:"user_id" jsonschema:"user ID"`
	Profile bool   `json:"profile,omitempty" jsonschema:"also fetch the profile with bio and mutual servers"`
	GuildID string `json:"guild_id,omitempty" jsonschema:"server whose member profile to include"`
}

func getUser(ctx context.Context, s *session, in userIn) (any, error) {
	uid, err := parseID("user_id", in.UserID)
	if err != nil {
		return nil, err
	}
	if !s.visibleUsers()(uid) {
		return nil, notFound("user")
	}
	var gid snowflake.ID
	if in.GuildID != "" {
		if gid, err = s.readGuild(in.GuildID); err != nil {
			return nil, err
		}
	}
	if !in.Profile {
		if raw, ok := s.st().Lookup(sdk.EntityUser, uid); ok {
			var u user
			if json.Unmarshal(raw, &u) != nil || u.ID != uid {
				return nil, notFound("user")
			}
			u.trim(s)
			return u, nil
		}
	}
	p, err := s.fetchProfile(ctx, uid, gid, in.Profile)
	if !s.visibleUsers()(uid) {
		return nil, notFound("user")
	}
	if err != nil {
		return nil, err
	}
	if in.Profile {
		return p, nil
	}
	return p.User, nil
}

func (s *session) visibleUsers() func(snowflake.ID) bool {
	var recipients map[snowflake.ID]bool
	var guilds []snowflake.ID
	return func(uid snowflake.ID) bool {
		if s.tok.AccountID == uid {
			return true
		}
		if recipients == nil {
			recipients = make(map[snowflake.ID]bool)
			channels, st := s.st().PrivateChannels(), newCachedView(s.st())
			for _, raw := range channels {
				var c struct {
					ID snowflake.ID `json:"id"`
				}
				if json.Unmarshal(raw, &c) != nil || c.ID == 0 {
					continue
				}
				info, access, ok := s.policy().lookupChannel(st, c.ID)
				if !ok || !access.Read || !info.DM && !info.GroupDM {
					continue
				}
				for _, id := range info.Recipients {
					recipients[id] = true
				}
			}
		}
		if recipients[uid] {
			return true
		}
		if guilds == nil {
			all, s := s.st().Guilds(), s.cached()
			guilds = make([]snowflake.ID, 0, len(all))
			for _, raw := range all {
				var g struct {
					ID snowflake.ID `json:"id"`
				}
				if json.Unmarshal(raw, &g) == nil && s.guildReadable(g.ID) {
					guilds = append(guilds, g.ID)
				}
			}
		}
		for _, gid := range guilds {
			if raw, ok := s.st().Lookup(sdk.EntityMember, gid, uid); ok {
				if _, valid := s.member(raw, gid, uid); valid {
					return true
				}
			}
		}
		return false
	}
}

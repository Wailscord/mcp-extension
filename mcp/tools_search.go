package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/snowflake"
)

var errOneCursor = errors.New("set only one of before, after and around")

type searchIn struct {
	GuildID   string   `json:"guild_id,omitempty" jsonschema:"server to search, unless channel_id is set"`
	ChannelID string   `json:"channel_id,omitempty" jsonschema:"channel, thread, DM or group DM to search"`
	Content   string   `json:"content,omitempty" jsonschema:"text to search for"`
	AuthorID  []string `json:"author_id,omitempty" jsonschema:"only messages by these user IDs"`
	Mentions  []string `json:"mentions,omitempty" jsonschema:"only messages mentioning these user IDs"`
	Has       []string `json:"has,omitempty" jsonschema:"only messages that have these kinds of content"`
	Before    string   `json:"before,omitempty" jsonschema:"only messages older than this message ID"`
	After     string   `json:"after,omitempty" jsonschema:"only messages newer than this message ID"`
	Pinned    *bool    `json:"pinned,omitempty" jsonschema:"only pinned or only unpinned messages"`
	Offset    int      `json:"offset,omitempty" jsonschema:"number of results to skip, in steps of 25"`
}

type searchResult struct {
	Messages [][]json.RawMessage `json:"messages"`
	Threads  []json.RawMessage   `json:"threads"`
	Message  string              `json:"message"`
}

func searchMessages(ctx context.Context, s *session, in searchIn) (any, error) {
	q := url.Values{}
	target, err := s.searchTarget(ctx, in, q)
	if err != nil {
		return nil, err
	}
	if err := searchQuery(in, q); err != nil {
		return nil, err
	}
	var res searchResult
	if err := s.get(ctx, target.path, q, &res); err != nil {
		return nil, err
	}
	if target.channelID != 0 {
		if !s.historyReadable(target.channelID) {
			return nil, notFound("channel")
		}
	} else if _, visible := s.visibleGuild(target.guildID); !visible {
		return nil, notFound("server")
	}
	if res.Messages == nil && res.Message != "" {
		return nil, errors.New(res.Message)
	}
	st := s.overlay(res.Threads)
	s = s.over(st)
	out := make([]message, 0, len(res.Messages))
	for _, group := range res.Messages {
		m, ok := decodeMessage(searchHit(group))
		if !ok {
			continue
		}
		info, d, ok := s.policy().lookupChannel(s.st(), m.ChannelID)
		if !ok || !d.Read || d.HistoryDenied || info.GuildID != target.guildID ||
			!target.channelID.IsZero() && info.ID != target.channelID && !(info.Thread && info.ParentID == target.channelID) {
			continue
		}
		if t, found := st.extra[m.ChannelID]; found {
			t.GuildID = info.GuildID
			s.tok.grant.threads.remember(t)
		}
		s.trimMessage(&m, info.DownloadsHidden)
		out = append(out, m)
	}
	return map[string]any{"messages": out}, nil
}

func searchHit(group []json.RawMessage) json.RawMessage {
	var first json.RawMessage
	for i, raw := range group {
		var m struct {
			Hit *bool `json:"hit"`
		}
		if json.Unmarshal(raw, &m) != nil {
			return nil
		}
		if m.Hit == nil {
			if i == 0 {
				first = raw
			}
			continue
		}
		if *m.Hit {
			return raw
		}
		first = nil
	}
	return first
}

type searchScope struct {
	path      string
	guildID   snowflake.ID
	channelID snowflake.ID
}

func (s *session) searchTarget(ctx context.Context, in searchIn, q url.Values) (searchScope, error) {
	if in.ChannelID != "" {
		info, err := s.readHistory(ctx, in.ChannelID)
		if err != nil {
			return searchScope{}, err
		}
		if info.GuildID.IsZero() {
			return searchScope{path: "/channels/" + info.ID.String() + "/messages/search", channelID: info.ID}, nil
		}
		q.Add("channel_id", info.ID.String())
		return searchScope{path: "/guilds/" + info.GuildID.String() + "/messages/search", guildID: info.GuildID, channelID: info.ID}, nil
	}
	if in.GuildID == "" {
		return searchScope{}, errors.New("set guild_id or channel_id")
	}
	gid, err := parseID("guild_id", in.GuildID)
	if err != nil {
		return searchScope{}, err
	}
	if _, visible := s.visibleGuild(gid); !visible {
		return searchScope{}, notFound("server")
	}
	var readable []snowflake.ID
	all := true
	channels, st := s.st().Channels(gid), newCachedView(s.st())
	for _, raw := range channels {
		var c struct {
			ID snowflake.ID `json:"id"`
		}
		if json.Unmarshal(raw, &c) != nil || c.ID.IsZero() {
			all = false
			continue
		}
		info, d, ok := s.policy().lookupChannel(st, c.ID)
		if !ok || info.GuildID != gid {
			all = false
			continue
		}
		if info.Type == discord.ChannelGuildCategory {
			continue
		}
		if d.Read && !d.HistoryDenied {
			readable = append(readable, c.ID)
		} else {
			all = false
		}
	}
	if len(readable) == 0 {
		return searchScope{}, notFound("channel")
	}
	if !all {
		for _, id := range readable {
			q.Add("channel_id", id.String())
		}
	}
	return searchScope{path: "/guilds/" + gid.String() + "/messages/search", guildID: gid}, nil
}

func searchQuery(in searchIn, q url.Values) error {
	if in.Content != "" {
		q.Set("content", in.Content)
	}
	for _, list := range []struct {
		key string
		ids []string
	}{{"author_id", in.AuthorID}, {"mentions", in.Mentions}} {
		for _, raw := range list.ids {
			id, err := parseID(list.key, raw)
			if err != nil {
				return err
			}
			q.Add(list.key, id.String())
		}
	}
	for _, h := range in.Has {
		q.Add("has", h)
	}
	for key, raw := range map[string]string{"max_id": in.Before, "min_id": in.After} {
		if raw == "" {
			continue
		}
		id, err := parseID(key, raw)
		if err != nil {
			return err
		}
		q.Set(key, id.String())
	}
	if in.Pinned != nil {
		q.Set("pinned", strconv.FormatBool(*in.Pinned))
	}
	if in.Offset > 0 {
		q.Set("offset", strconv.Itoa(in.Offset))
	}
	q.Set("include_nsfw", "true")
	return nil
}

type overlayState struct {
	view
	extra map[snowflake.ID]archivedThread
}

type archivedThread struct {
	ID       snowflake.ID `json:"id"`
	GuildID  snowflake.ID `json:"guild_id"`
	ParentID snowflake.ID `json:"parent_id"`
	Type     int          `json:"type"`
	NSFW     bool         `json:"nsfw"`
	Flags    int          `json:"flags"`
}

func (t archivedThread) matches(parent, guild snowflake.ID, kind int) bool {
	return t.ParentID == parent && t.Type == kind && (t.GuildID.IsZero() || t.GuildID == guild)
}

func (o overlayState) ChannelInfo(id snowflake.ID) (sdk.ChannelInfo, bool) {
	t, extra := o.extra[id]
	info, cached := o.view.ChannelInfo(id)
	if !extra {
		return info, cached
	}
	if t.ID != id || cached && (!info.Thread || !t.matches(info.ParentID, info.GuildID, info.Type)) {
		return sdk.ChannelInfo{}, false
	}
	denied := t.Flags&discord.ChannelFlagIsScheduledForDeletion != 0
	if t.NSFW && !denied {
		var user struct {
			Allowed bool `json:"nsfw_allowed"`
		}
		me, ok := o.Me()
		denied = !ok || json.Unmarshal(me, &user) != nil || !user.Allowed
	}
	if !cached {
		info = sdk.ChannelInfo{ID: t.ID, GuildID: t.GuildID, ParentID: t.ParentID, Type: t.Type, Thread: true}
	}
	info.ViewDenied = info.ViewDenied || denied
	info.DownloadsHidden = info.DownloadsHidden || t.Flags&discord.ChannelFlagHideMediaDownloadOptions != 0
	return info, true
}

func (s *session) overlay(threads []json.RawMessage) overlayState {
	o := overlayState{view: s.st()}
	if len(threads) == 0 {
		return o
	}
	o.extra = make(map[snowflake.ID]archivedThread, len(threads))
	for _, raw := range threads {
		var t archivedThread
		if json.Unmarshal(raw, &t) != nil || t.ID.IsZero() || t.ParentID.IsZero() || !discord.IsThreadType(t.Type) {
			continue
		}
		if _, duplicate := o.extra[t.ID]; duplicate {
			o.extra[t.ID] = archivedThread{}
			continue
		}
		o.extra[t.ID] = t
	}
	return o
}

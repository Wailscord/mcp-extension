package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	mcpframework "github.com/myoo-ai/mcp-framework"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/snowflake"
)

const exposes = mcpframework.PrivateData | mcpframework.UntrustedContent

type noInput struct{}

type guildIn struct {
	GuildID string `json:"guild_id" jsonschema:"server ID"`
}

type channelIn struct {
	ChannelID string `json:"channel_id" jsonschema:"channel, thread, DM or group DM ID"`
}

func readTools(srv toolServer) {
	read := func(name, title, desc string, ex mcpframework.Exposure) mcpframework.Tool {
		return mcpframework.Tool{Name: name, Title: title, Description: desc, Class: mcpframework.Read, Exposes: ex}
	}
	srv.Tool(read("whoami", "Who am I", "Returns the logged-in Discord user and this token's access by class.", mcpframework.PrivateData), AreaProfile, "", whoami)
	srv.Tool(read("list_servers", "List servers", "Lists the servers this token can see. With preview, the user isn't a member.", mcpframework.PrivateData), AreaServer, "", listServers)
	srv.Tool(read("get_server", "Get server", "Returns a server's details and roles.", mcpframework.PrivateData), AreaServer, "", getServer)
	const channelHint = " Forum and media channels include available_tags. With Debug enabled, live Stage channels include stage_instance_id."
	srv.Tool(read("list_channels", "List channels", "Lists the channels of a server that this token can read. Active threads are included."+channelHint, exposes), AreaChannels, "", listChannels)
	srv.Tool(read("get_channel", "Get channel", "Returns a channel, thread, DM or group DM."+channelHint, exposes), AreaChannels, "", getChannel)
	srv.Tool(read("list_events", "List scheduled events", "Lists cached active and scheduled events in a readable server, active first. Each recurring series appears once. Requires read access to any associated Stage or voice channel.", exposes), AreaEvents, "", listEvents)
	srv.Tool(mcpframework.Tool{Name: "list_expressions", Title: "List emoji, stickers or sounds", Class: mcpframework.Read, Exposes: exposes,
		Description: "Lists cached custom emoji and stickers in a readable server by increasing ID. Set kind to sound for Soundboard metadata instead (requires Create or Manage Expressions). Pass next_after as after for another page. Availability does not grant permission to use an expression.",
		Properties: map[string]func(*jsonschema.Schema){
			"kind":  mcpframework.Enum("emoji", "sticker", "sound"),
			"limit": mcpframework.Between(1, 100),
		}}, AreaExpressions, "", listExpressions)
	srv.Tool(read("list_dms", "List DMs", "Lists the readable DMs and group DMs.", mcpframework.PrivateData), AreaMessages, "", listDMs)
	srv.Tool(mcpframework.Tool{Name: "read_messages", Title: "Read messages", Class: mcpframework.Read, Exposes: exposes,
		Description: "Reads messages newest first. Set at most one cursor (before/after/around) to a message ID. If the network fails, requests without a cursor may return incomplete or outdated cached messages.",
		Properties:  map[string]func(*jsonschema.Schema){"limit": mcpframework.Between(1, 100)}}, AreaMessages, "", readMessages)
	srv.Tool(read("get_message", "Get message", "Returns one message.", exposes), AreaMessages, "", getMessage)
	srv.Tool(mcpframework.Tool{Name: "search_messages", Title: "Search messages", Class: mcpframework.Read, Exposes: exposes,
		Description: "Search a server (guild_id) or a channel or DM (channel_id). Increase offset by 25 for another page. Filtering can leave a page short or empty.",
		Properties: map[string]func(*jsonschema.Schema){
			"has": mcpframework.Items(mcpframework.Enum("link", "embed", "poll", "file", "video", "image", "sound", "sticker", "snapshot")),
		}}, AreaMessages, "", searchMessages)
	srv.Tool(mcpframework.Tool{Name: "list_members", Title: "List members", Class: mcpframework.Read, Exposes: mcpframework.PrivateData,
		Description: "Finds server members whose username or nickname starts with query, or the members with user_ids.",
		Properties:  map[string]func(*jsonschema.Schema){"limit": mcpframework.Between(1, 100)}}, AreaServer, "", listMembers)
	srv.Tool(read("get_member", "Get member", "Returns a server member.", mcpframework.PrivateData), AreaServer, "", getMember)
	srv.Tool(read("get_user", "Get user", "Returns a user, with their profile when profile is true.", exposes), AreaFriends, "", getUser)
	srv.Tool(read("list_threads", "List threads", "Lists active threads. Match applied_tags to available_tags on the parent forum. Set archived to true to find older threads, then pass a returned ID to read_messages.", exposes), AreaThreads, "", listThreads)
	srv.Tool(mcpframework.Tool{Name: "list_pins", Title: "List pins", Class: mcpframework.Read, Exposes: exposes,
		Description: "Lists a channel's pinned messages, newest pin first.",
		Properties:  map[string]func(*jsonschema.Schema){"limit": mcpframework.Between(1, 50)}}, AreaMessages, "", listPins)
	srv.Tool(read("get_settings", "Get settings", "Returns user_settings (protobuf JSON) and guild_settings (notifications). Partially visible servers include only readable channel overrides. After the desktop UI sends its first snapshot, device_settings exposes read-only display and typing preferences.", mcpframework.PrivateData), AreaSettings, needs(ClassSettings), getSettings)
	srv.Tool(read("list_extensions", "List extensions", "Lists the installed Wailscord extensions with their state, settings and current values. A secret setting is true if it is set.", mcpframework.PrivateData), AreaSettings, needs(ClassSettings), listExtensions)
	srv.Tool(read("list_relationships", "List relationships", "Lists friends, blocked users and pending friend requests.", mcpframework.PrivateData), AreaFriends, needs(ClassRelationships), listRelationships)
}

func whoami(_ context.Context, s *session, _ noInput) (any, error) {
	var me user
	if raw, ok := s.st().Me(); ok {
		if err := json.Unmarshal(raw, &me); err != nil {
			return nil, err
		}
		me.trim(s)
	}
	p := s.policy()
	classes := map[Class]*access{}
	for _, c := range Classes {
		classes[c] = accessOf(p.ClassAccess(c))
	}
	return map[string]any{
		"user":      me,
		"connected": s.d.Connected(),
		"token":     map[string]string{"name": s.tok.Name, "prefix": s.tok.Prefix},
		"access":    classes,
		"overrides": map[string]int{"servers": len(p.Guilds), "channels": len(p.Channels)},
		"debug":     s.debugEnabled(),
	}, nil
}

type serverSummary struct {
	ID          snowflake.ID `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description,omitempty"`
	MemberCount int          `json:"member_count,omitempty"`
	Partial     bool         `json:"partial,omitempty"`
	Preview     bool         `json:"preview,omitempty"`
	Debug       *debugInfo   `json:"debug,omitempty"`
}

func listServers(_ context.Context, s *session, _ noInput) (any, error) {
	out := []serverSummary{}
	guilds := s.st().Guilds()
	s = s.cached()
	for _, raw := range guilds {
		g, ok := decodeGuild(raw)
		if !ok {
			continue
		}
		d, visible := s.visibleGuild(g.ID)
		if !visible {
			continue
		}
		sum := serverSummary{ID: g.ID, Name: g.Name, Preview: isLurking(s.st(), g.ID, raw), Debug: s.debugOf(g.ID)}
		if d.Read {
			sum.Description, sum.MemberCount = g.Description, g.MemberCount
		} else {
			sum.Partial = true
		}
		out = append(out, sum)
	}
	return map[string]any{"servers": out}, nil
}

func getServer(_ context.Context, s *session, in guildIn) (any, error) {
	id, err := parseID("guild_id", in.GuildID)
	if err != nil {
		return nil, err
	}
	d, visible := s.visibleGuild(id)
	if !visible {
		return nil, notFound("server")
	}
	raw, ok := s.st().Lookup(sdk.EntityGuild, id)
	if !ok {
		return nil, notFound("server")
	}
	g, ok := decodeGuild(raw)
	if !ok || g.ID != id {
		return nil, notFound("server")
	}
	if !d.Read {
		return serverSummary{ID: g.ID, Name: g.Name, Partial: true}, nil
	}
	g.Preview = isLurking(s.st(), id, raw)
	g.Access, g.Debug = accessOf(d), s.debugOf(g.ID)
	g.Roles = slices.DeleteFunc(g.Roles, func(r role) bool { return r.ID == 0 || r.guildID != 0 && r.guildID != id })
	slices.SortFunc(g.Roles, func(a, b role) int {
		return cmp.Or(cmp.Compare(b.Position, a.Position), cmp.Compare(a.ID, b.ID))
	})
	if g.Debug != nil {
		for i := range g.Roles {
			g.Roles[i].Debug = s.debugOf(g.Roles[i].ID)
		}
	}
	return g, nil
}

func listChannels(_ context.Context, s *session, in guildIn) (any, error) {
	id, err := parseID("guild_id", in.GuildID)
	if err != nil {
		return nil, err
	}
	if _, visible := s.visibleGuild(id); !visible {
		return nil, notFound("server")
	}
	st := s.st()
	out := s.readableChannels(st, id, st.Channels(id))
	slices.SortStableFunc(out, func(a, b channel) int {
		return cmp.Or(cmp.Compare(a.ParentID, b.ParentID), cmp.Compare(a.Position, b.Position))
	})
	return map[string]any{"channels": out}, nil
}

func (s *session) eventReadable(st view, event *discord.ScheduledEventSummary) bool {
	if event.ChannelID == 0 {
		return event.EntityType == 3
	}
	room, grant, ok := s.policy().lookupChannel(st, event.ChannelID)
	return ok && grant.Read && event.MatchesRoom(room.GuildID, room.ID, room.Type)
}

func listEvents(_ context.Context, s *session, in guildIn) (any, error) {
	id, err := s.readGuild(in.GuildID)
	if err != nil {
		return nil, err
	}
	type event struct {
		discord.ScheduledEventSummary
		Debug *debugInfo `json:"debug,omitempty"`
	}
	rows := s.st().ScheduledEvents(id)
	st := newCachedView(s.st())
	rooms := make(map[snowflake.ID]snowflake.ID, len(rows))
	for i := range rows {
		row := &rows[i]
		if row.GuildID == id && s.eventReadable(st, row) {
			rooms[row.ID] = row.ChannelID
		}
	}
	out := make([]event, 0, len(rooms))
	if len(rooms) != 0 {
		rows = s.st().ScheduledEvents(id)
		st = newCachedView(s.st())
		for i := range rows {
			row := &rows[i]
			room, ok := rooms[row.ID]
			if ok && room == row.ChannelID && row.GuildID == id && s.eventReadable(st, row) {
				out = append(out, event{*row, s.debugOf(row.ID)})
				delete(rooms, row.ID)
			}
		}
	}
	if !s.guildReadable(id) {
		return nil, notFound("server")
	}
	slices.SortFunc(out, func(a, b event) int {
		return cmp.Or(cmp.Compare(b.Status, a.Status), a.Start.Compare(b.Start), cmp.Compare(a.ID, b.ID))
	})
	return map[string]any{"events": out}, nil
}

type expressionsIn struct {
	GuildID string `json:"guild_id" jsonschema:"server ID"`
	Kind    string `json:"kind,omitempty" jsonschema:"emoji, sticker or sound; omit for emoji and stickers"`
	Query   string `json:"query,omitempty" jsonschema:"case-insensitive substring of the name"`
	After   string `json:"after,omitempty" jsonschema:"return expressions with IDs greater than this ID"`
	Limit   int    `json:"limit,omitempty" jsonschema:"number of expressions, 1 to 100, default 50"`
}

func listExpressions(_ context.Context, s *session, in expressionsIn) (any, error) {
	id, err := s.readGuild(in.GuildID)
	if err != nil {
		return nil, err
	}
	var after snowflake.ID
	if in.After != "" {
		after, err = parseID("after", in.After)
		if err != nil {
			return nil, err
		}
	}
	var rows []discord.ExpressionSummary
	if in.Kind == "sound" {
		rows = s.st().GuildSounds(id)
	} else {
		rows = s.st().GuildExpressions(id)
	}
	query := strings.ToLower(in.Query)
	rows = slices.DeleteFunc(rows, func(row discord.ExpressionSummary) bool {
		return row.GuildID != id || row.ID <= after || in.Kind != "" && row.Kind != in.Kind ||
			query != "" && !strings.Contains(strings.ToLower(row.Name), query)
	})
	slices.SortFunc(rows, func(a, b discord.ExpressionSummary) int { return cmp.Compare(a.ID, b.ID) })
	type expression struct {
		discord.ExpressionSummary
		Debug *debugInfo `json:"debug,omitempty"`
	}
	var page struct {
		Expressions []expression `json:"expressions"`
		NextAfter   snowflake.ID `json:"next_after,omitzero"`
	}
	if limit := cmp.Or(in.Limit, 50); len(rows) > limit {
		rows = rows[:limit]
		page.NextAfter = rows[limit-1].ID
	}
	page.Expressions = make([]expression, len(rows))
	for i, row := range rows {
		page.Expressions[i] = expression{row, s.debugOf(row.ID)}
	}
	if !s.guildReadable(id) {
		return nil, notFound("server")
	}
	return page, nil
}

func getChannel(ctx context.Context, s *session, in channelIn) (any, error) {
	info, _, err := s.readChannel(ctx, in.ChannelID)
	if err != nil {
		return nil, err
	}
	var c channel
	raw, ok := s.st().Lookup(sdk.EntityChannel, info.ID)
	if !ok && s.opened != nil {
		raw = s.opened.raw
	}
	if raw != nil {
		if err := json.Unmarshal(raw, &c.channelData); err != nil {
			return nil, err
		}
		if c.ID != info.ID {
			return nil, notFound("channel")
		}
	}
	info, d, ok := s.policy().lookupChannel(s.st(), info.ID)
	if !ok || !d.Read {
		return nil, notFound("channel")
	}
	c.Name = cmp.Or(c.Name, info.Name)
	s.projectChannel(&c, &info, d)
	return c, nil
}

func forumChannel(kind int) bool {
	return kind == discord.ChannelGuildForum || kind == discord.ChannelGuildMedia
}

func (s *session) projectChannel(c *channel, info *sdk.ChannelInfo, d Decision) {
	if !forumChannel(info.Type) || c.Type != info.Type {
		c.forumData = forumData{}
	}
	c.ID, c.Type = info.ID, info.Type
	c.ApplicationID = info.AppBinding().ApplicationID
	c.Access, c.Debug = accessOf(d), s.debugOf(c.ID)
	if c.Debug != nil {
		c.StageID = liveStageID(info)
	}
	if d.HistoryDenied {
		c.LastMessageID, c.MessageCount = "", 0
	}
	sourceParent, tags := c.ParentID, c.AppliedTags
	c.GuildID, c.ParentID, c.AppliedTags = "", "", nil
	if !info.GuildID.IsZero() {
		c.GuildID = info.GuildID.String()
	}
	if !info.GuildID.IsZero() && !info.ParentID.IsZero() {
		parent, grant, ok := s.policy().lookupChannel(s.st(), info.ParentID)
		if ok && grant.Read && parent.GuildID == info.GuildID {
			c.ParentID = info.ParentID.String()
			if info.Thread && forumChannel(parent.Type) && sourceParent == c.ParentID {
				c.AppliedTags = tags
			}
		}
	}
	for _, id := range info.Recipients {
		u := user{ID: id}
		if raw, ok := s.st().Lookup(sdk.EntityUser, id); ok {
			if json.Unmarshal(raw, &u) != nil || u.ID != id {
				u = user{ID: id}
			}
		}
		u.trim(s)
		c.Recipients = append(c.Recipients, u)
	}
}

func listDMs(_ context.Context, s *session, _ noInput) (any, error) {
	st := s.st()
	return map[string]any{"channels": s.readableChannels(st, 0, st.PrivateChannels())}, nil
}

type readMessagesIn struct {
	ChannelID string `json:"channel_id" jsonschema:"channel, thread, DM or group DM ID"`
	Before    string `json:"before,omitempty" jsonschema:"return messages before this message ID"`
	After     string `json:"after,omitempty" jsonschema:"return messages after this message ID"`
	Around    string `json:"around,omitempty" jsonschema:"return messages around this message ID"`
	Limit     int    `json:"limit,omitempty" jsonschema:"number of messages, 1 to 100, default 50"`
}

func channelUnavailable(err error) bool {
	api, ok := errors.AsType[*sdk.APIError](err)
	return ok && (api.Status == http.StatusForbidden || api.Status == http.StatusNotFound)
}

func readMessages(ctx context.Context, s *session, in readMessagesIn) (any, error) {
	info, err := s.readHistory(ctx, in.ChannelID)
	if err != nil {
		return nil, err
	}
	limit := in.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	q := url.Values{}
	var around snowflake.ID
	for _, p := range []struct{ key, val string }{{"before", in.Before}, {"after", in.After}, {"around", in.Around}} {
		if p.val == "" {
			continue
		}
		if len(q) > 0 {
			return nil, errOneCursor
		}
		id, err := parseID(p.key, p.val)
		if err != nil {
			return nil, err
		}
		q.Set(p.key, id.String())
		if p.key == "around" {
			around = id
		}
	}
	latest := len(q) == 0
	q.Set("limit", strconv.Itoa(limit))
	var raws []json.RawMessage
	err = s.get(ctx, "/channels/"+info.ID.String()+"/messages", q, &raws)
	if err != nil {
		if !s.historyReadable(info.ID) || channelUnavailable(err) {
			return nil, notFound("channel")
		}
		if _, network := errors.AsType[*sdk.NetworkError](err); !network || !latest || ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return nil, err
		}
		raws = s.st().Messages(info.ID, limit)
	}
	current, ok := s.historyChannel(info.ID)
	if !ok {
		return nil, notFound("channel")
	}
	msgs := s.messages(current, raws)
	if !s.historyReadable(info.ID) {
		return nil, notFound("channel")
	}
	msgs = historyPage(msgs, limit, in.After != "", around)
	if err != nil {
		if len(msgs) == 0 {
			return nil, err
		}
		return map[string]any{
			"channel_id": info.ID, "source": "cache", "partial": true, "messages": msgs,
			"error": "Network unavailable. Cached messages can be incomplete or out of date.",
		}, nil
	}
	return map[string]any{"channel_id": info.ID, "source": "api", "messages": msgs}, nil
}

func historyPage(msgs []message, limit int, after bool, around snowflake.ID) []message {
	sort.Slice(msgs, func(i, j int) bool { return msgs[i].ID > msgs[j].ID })
	if len(msgs) <= limit {
		return msgs
	}
	if after {
		return msgs[len(msgs)-limit:]
	}
	if !around.IsZero() {
		for i := range msgs {
			if msgs[i].ID == around {
				start := min(max(0, i-limit/2), len(msgs)-limit)
				return msgs[start : start+limit]
			}
		}
	}
	return msgs[:limit]
}

func (s *session) get(ctx context.Context, path string, q url.Values, v any) error {
	body, err := s.request(ctx, "GET", path, q, nil)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

type messageIn struct {
	ChannelID string `json:"channel_id" jsonschema:"channel, thread, DM or group DM ID"`
	MessageID string `json:"message_id" jsonschema:"message ID"`
}

func getMessage(ctx context.Context, s *session, in messageIn) (any, error) {
	info, err := s.readHistory(ctx, in.ChannelID)
	if err != nil {
		return nil, err
	}
	mid, err := parseID("message_id", in.MessageID)
	if err != nil {
		return nil, err
	}
	if cached, ok := s.st().Lookup(sdk.EntityMessage, info.ID, mid); ok {
		current, readable := s.historyChannel(info.ID)
		if !readable {
			return nil, notFound("channel")
		}
		m, valid := s.message(cached, current)
		if !valid || m.ID != mid {
			return nil, notFound("message")
		}
		return m, nil
	}
	var raws []json.RawMessage
	q := url.Values{"limit": {"1"}, "around": {mid.String()}}
	if err := s.get(ctx, "/channels/"+info.ID.String()+"/messages", q, &raws); err != nil {
		return nil, err
	}
	current, ok := s.historyChannel(info.ID)
	if !ok {
		return nil, notFound("channel")
	}
	for _, raw := range raws {
		if m, ok := s.message(raw, current); ok && m.ID == mid {
			return m, nil
		}
	}
	return nil, notFound("message")
}

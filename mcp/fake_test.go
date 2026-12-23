package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/snowflake"
)

const (
	gAlpha, gBeta                              snowflake.ID = 100, 200
	catA, general, staff, lobby, thPub, thPriv snowflake.ID = 110, 111, 112, 113, 114, 115
	betaChat                                   snowflake.ID = 211
	dmHuman, dmBot, groupDM                    snowflake.ID = 300, 301, 302
	me, human, bot, other                      snowflake.ID = 1, 2, 3, 4
)

type fakeState struct {
	guildReads    int
	voice         map[snowflake.ID][]discord.VoiceState
	unavailable   snowflake.ID
	expressions   map[snowflake.ID][]discord.ExpressionSummary
	sounds        map[snowflake.ID][]discord.ExpressionSummary
	infos         map[snowflake.ID]sdk.ChannelInfo
	lookups       map[string]json.RawMessage
	history       map[snowflake.ID][]json.RawMessage
	settings      json.RawMessage
	guildSettings []json.RawMessage
	restrictions  discord.SettingsRestrictions
}

func lookupKey(kind sdk.Entity, ids ...snowflake.ID) string {
	parts := []string{string(kind)}
	for _, id := range ids {
		parts = append(parts, id.String())
	}
	return strings.Join(parts, ":")
}

func newFakeState() *fakeState {
	s := &fakeState{infos: map[snowflake.ID]sdk.ChannelInfo{}, lookups: map[string]json.RawMessage{}}
	add := func(i sdk.ChannelInfo) {
		s.infos[i.ID] = i
		s.lookups[lookupKey(sdk.EntityChannel, i.ID)] = raw(map[string]any{
			"id": i.ID.String(), "type": i.Type, "name": i.Name, "guild_id": idOrNil(i.GuildID), "parent_id": idOrNil(i.ParentID),
		})
	}
	add(sdk.ChannelInfo{ID: catA, GuildID: gAlpha, Type: 4, Name: "Text", Public: true})
	add(sdk.ChannelInfo{ID: general, GuildID: gAlpha, ParentID: catA, Name: "general", Public: true})
	add(sdk.ChannelInfo{ID: staff, GuildID: gAlpha, ParentID: catA, Name: "staff"})
	add(sdk.ChannelInfo{ID: lobby, GuildID: gAlpha, Name: "lobby", Public: true})
	add(sdk.ChannelInfo{ID: thPub, GuildID: gAlpha, ParentID: general, Type: 11, Name: "pub-thread", Thread: true, Public: true})
	add(sdk.ChannelInfo{ID: thPriv, GuildID: gAlpha, ParentID: general, Type: 12, Name: "priv-thread", Thread: true})
	add(sdk.ChannelInfo{ID: betaChat, GuildID: gBeta, Name: "chat", Public: true})
	add(sdk.ChannelInfo{ID: dmHuman, Type: 1, DM: true, Recipients: []snowflake.ID{human}})
	add(sdk.ChannelInfo{ID: dmBot, Type: 1, DM: true, BotDM: true, Recipients: []snowflake.ID{bot}})
	add(sdk.ChannelInfo{ID: groupDM, Type: 3, GroupDM: true, Name: "group", Recipients: []snowflake.ID{human, other}})
	for _, g := range []struct {
		id   snowflake.ID
		name string
	}{{gAlpha, "Alpha"}, {gBeta, "Beta"}} {
		s.lookups[lookupKey(sdk.EntityGuild, g.id)] = raw(map[string]any{"id": g.id.String(), "properties": map[string]any{"name": g.name}})
	}
	for _, u := range []struct {
		id    snowflake.ID
		name  string
		isBot bool
	}{{me, "me", false}, {human, "human", false}, {bot, "bot", true}, {other, "other", false}} {
		s.lookups[lookupKey(sdk.EntityUser, u.id)] = raw(map[string]any{"id": u.id.String(), "username": u.name, "bot": u.isBot})
	}
	s.lookups[lookupKey(sdk.EntityMember, gAlpha, human)] = raw(map[string]any{"user": map[string]any{"id": human.String(), "username": "human"}})
	return s
}

func idOrNil(id snowflake.ID) any {
	if id.IsZero() {
		return nil
	}
	return id.String()
}

func raw(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func (s *fakeState) Me() (json.RawMessage, bool) { return s.Lookup(sdk.EntityUser, me) }

func (s *fakeState) Guilds() []json.RawMessage {
	return []json.RawMessage{s.lookups[lookupKey(sdk.EntityGuild, gAlpha)], s.lookups[lookupKey(sdk.EntityGuild, gBeta)]}
}

func (s *fakeState) channelsWhere(keep func(sdk.ChannelInfo) bool) []json.RawMessage {
	var out []json.RawMessage
	for _, id := range []snowflake.ID{catA, general, staff, lobby, thPub, thPriv, betaChat, dmHuman, dmBot, groupDM} {
		if keep(s.infos[id]) {
			out = append(out, s.lookups[lookupKey(sdk.EntityChannel, id)])
		}
	}
	return out
}

func (s *fakeState) Channels(guildID snowflake.ID) []json.RawMessage {
	return s.channelsWhere(func(i sdk.ChannelInfo) bool { return i.GuildID == guildID })
}

func (s *fakeState) ScheduledEvents(guildID snowflake.ID) []discord.ScheduledEventSummary {
	var events []discord.ScheduledEventSummary
	for key, data := range s.lookups {
		if !strings.HasPrefix(key, lookupKey(sdk.EntityEvent, guildID)+":") {
			continue
		}
		if event, ok := discord.ParseScheduledEvent(data); ok && (event.Status == 1 || event.Status == 2) && !event.Start.IsZero() && event.Name != "" {
			events = append(events, event)
		}
	}
	return events
}

func (s *fakeState) PrivateChannels() []json.RawMessage {
	return s.channelsWhere(func(i sdk.ChannelInfo) bool { return i.GuildID.IsZero() })
}

func (s *fakeState) Lookup(kind sdk.Entity, ids ...snowflake.ID) (json.RawMessage, bool) {
	if kind == sdk.EntityGuild {
		s.guildReads++
	}
	r, ok := s.lookups[lookupKey(kind, ids...)]
	return r, ok
}

func (s *fakeState) GuildExpressions(guildID snowflake.ID) []discord.ExpressionSummary {
	return slices.Clone(s.expressions[guildID])
}

func (s *fakeState) GuildSounds(guildID snowflake.ID) []discord.ExpressionSummary {
	return slices.Clone(s.sounds[guildID])
}

func (s *fakeState) GuildExpression(kind sdk.Entity, id snowflake.ID) (json.RawMessage, snowflake.ID) {
	for _, owner := range []snowflake.ID{gAlpha, gBeta} {
		if data, ok := s.Lookup(kind, id, owner); ok {
			return data, owner
		}
	}
	return nil, 0
}

func (s *fakeState) CanViewGuild(id snowflake.ID) bool {
	_, ok := s.lookups[lookupKey(sdk.EntityGuild, id)]
	return ok && id != s.unavailable
}

func (s *fakeState) ChannelInfo(id snowflake.ID) (sdk.ChannelInfo, bool) {
	i, ok := s.infos[id]
	if i.GuildID != 0 && !s.CanViewGuild(i.GuildID) {
		i.ViewDenied = true
	}
	return i, ok
}

func (s *fakeState) Permissions(snowflake.ID) (uint64, bool)      { return 0, false }
func (s *fakeState) GuildPermissions(snowflake.ID) (uint64, bool) { return 0, false }

func (s *fakeState) Messages(id snowflake.ID, limit int) []json.RawMessage {
	page := s.history[id]
	return page[max(0, len(page)-limit):]
}

func (s *fakeState) Settings() (json.RawMessage, bool) {
	if s.settings != nil {
		return s.settings, true
	}
	return raw(map[string]any{"guildFolders": map[string]any{"folders": []any{map[string]any{"guildIds": []string{"100", "200"}}}}}), true
}

func (s *fakeState) SettingsRestrictions() discord.SettingsRestrictions { return s.restrictions }

func (s *fakeState) VoiceStates(guildID snowflake.ID) []discord.VoiceState { return s.voice[guildID] }

func (s *fakeState) GuildSettings() []json.RawMessage {
	if s.guildSettings != nil {
		return s.guildSettings
	}
	return []json.RawMessage{
		raw(map[string]any{"guild_id": "100", "muted": false, "channel_overrides": []any{map[string]any{"channel_id": "111"}, map[string]any{"channel_id": "112"}}}),
		raw(map[string]any{"guild_id": "200", "muted": true}),
	}
}

type request struct {
	Method, Path string
	Query        url.Values
	Body         json.RawMessage
}

type fakeDiscord struct {
	st          *fakeState
	historyPage json.RawMessage
	historyErr  error

	mu         sync.Mutex
	account    snowflake.ID
	generation uint64
	requests   []request
}

func (d *fakeDiscord) Connected() bool { return true }

func (d *fakeDiscord) CurrentLogin() sdk.Login {
	d.mu.Lock()
	defer d.mu.Unlock()
	return sdk.Login{AccountID: d.account, Generation: d.generation}
}

func (d *fakeDiscord) rotateLogin() {
	d.mu.Lock()
	d.generation++
	d.mu.Unlock()
}

func (d *fakeDiscord) Request(_ context.Context, method, path string, q url.Values, body json.RawMessage) (json.RawMessage, error) {
	d.mu.Lock()
	d.requests = append(d.requests, request{method, path, q, body})
	d.mu.Unlock()
	var ch string
	if _, err := fmt.Sscanf(path, "/channels/%s", &ch); err == nil {
		ch, _, _ = strings.Cut(ch, "/")
	}
	if method == "GET" && strings.HasSuffix(path, "/messages") {
		if d.historyPage != nil || d.historyErr != nil {
			return d.historyPage, d.historyErr
		}
		return raw([]any{fakeMessage(ch, "2"), fakeMessage(ch, "1")}), nil
	}
	if method == "POST" && strings.HasSuffix(path, "/messages") {
		return raw(fakeMessage(ch, "9")), nil
	}
	return raw(map[string]any{}), nil
}

func fakeMessage(channel, id string) map[string]any {
	return map[string]any{"id": "10" + id + "0000000000000000", "channel_id": channel, "content": "hello " + id,
		"author": map[string]any{"id": "2", "username": "human"}}
}

func (d *fakeDiscord) UpdateUserSettings(ctx context.Context, patch json.RawMessage) error {
	if guard := sdk.SettingsGuardOf(ctx); guard != nil {
		if _, err := guard(); err != nil {
			return err
		}
	}
	_, err := d.Request(ctx, "PATCH", "/users/@me/settings-proto/1", nil, patch)
	return err
}

func (d *fakeDiscord) Upload(ctx context.Context, channel snowflake.ID, name string, data []byte) (string, error) {
	_, err := d.Request(ctx, "UPLOAD", "/channels/"+channel.String()+"/attachments", nil, data)
	return "stored/" + name, err
}

func (d *fakeDiscord) CreateSticker(ctx context.Context, guild snowflake.ID, s sdk.Sticker) (json.RawMessage, error) {
	return d.Request(ctx, "POST", "/guilds/"+guild.String()+"/stickers", nil, raw(s))
}

func (d *fakeDiscord) SessionID() string { return "session" }

func (d *fakeDiscord) GatewaySend(context.Context, int, any) error { return nil }

func (d *fakeDiscord) State() sdk.State { return d.st }

type otherState struct {
	*fakeDiscord
	state sdk.State
}

func (d otherState) State() sdk.State { return d.state }

func (d *fakeDiscord) sent(method string) []request {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []request
	for _, r := range d.requests {
		if r.Method == method {
			out = append(out, r)
		}
	}
	return out
}

type inspectIn struct {
	Kind string   `json:"kind"`
	IDs  []string `json:"ids"`
}

var noDebug = map[string]Rule{debugID: {Read: Deny}}

func withDebug(p Policy) Policy {
	if p.Extensions == nil {
		p.Extensions = map[string]Rule{debugID: {Read: Allow}}
	}
	return p
}

func only(names ...string) map[string]Mode {
	actions := map[string]Mode{"*": Deny}
	for _, name := range names {
		actions[name] = Allow
	}
	return actions
}

func inspectResource(ctx context.Context, s *session, in inspectIn) (any, error) {
	for _, p := range s.e.tools.Load().extensions {
		for _, tool := range p.Tools {
			if tool.Name == "inspect_resource" {
				ids := make([]any, len(in.IDs))
				for i, id := range in.IDs {
					ids[i] = id
				}
				return s.callExtension(ctx, p, tool, "debug_inspect_resource", map[string]any{"kind": in.Kind, "ids": ids})
			}
		}
	}
	return nil, errNotFound
}

func (e *instance) actionNames(kinds ...needs) []string {
	var names []string
	for _, t := range e.tools.Load().tools {
		if t.Class != "read" && slices.Contains(kinds, t.Needs) {
			names = append(names, t.Name)
		}
	}
	return names
}

func bareInstance() *instance {
	e := &instance{}
	e.tools.Store(&toolset{})
	return e
}

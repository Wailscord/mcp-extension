package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/settingsproto"
	"github.com/Wailscord/app/sdk/snowflake"
)

type threadsIn struct {
	ChannelID string `json:"channel_id" jsonschema:"parent channel ID"`
	Archived  bool   `json:"archived,omitempty" jsonschema:"list archived threads instead of active ones"`
	Offset    int    `json:"offset,omitempty" jsonschema:"archived threads to skip, in steps of 25"`
}

func listThreads(ctx context.Context, s *session, in threadsIn) (any, error) {
	info, _, err := s.readChannel(ctx, in.ChannelID)
	if err != nil {
		return nil, err
	}
	if info.GuildID.IsZero() {
		return nil, errors.New("DMs have no threads")
	}
	if info.Thread {
		return nil, errors.New("threads cannot contain threads")
	}
	if !in.Archived {
		var raws []json.RawMessage
		channels := s.st().Channels(info.GuildID)
		s = s.cached()
		for _, raw := range channels {
			var c struct {
				ID snowflake.ID `json:"id"`
			}
			if json.Unmarshal(raw, &c) != nil {
				continue
			}
			if t, ok := s.st().ChannelInfo(c.ID); ok && t.Thread && t.ParentID == info.ID {
				raws = append(raws, raw)
			}
		}
		return map[string]any{"threads": s.readableChannels(s.st(), info.GuildID, raws)}, nil
	}
	q := url.Values{
		"archived":   {"true"},
		"sort_by":    {"last_message_time"},
		"sort_order": {"desc"},
		"limit":      {"25"},
		"offset":     {strconv.Itoa(max(in.Offset, 0))},
	}
	var res struct {
		Threads []json.RawMessage `json:"threads"`
		HasMore bool              `json:"has_more"`
	}
	if err := s.get(ctx, "/channels/"+info.ID.String()+"/threads/search", q, &res); err != nil {
		return nil, err
	}
	if !s.channelReadable(info.ID) {
		return nil, notFound("channel")
	}
	view := s.overlay(res.Threads)
	threads := s.readableChannels(view, info.GuildID, res.Threads)
	threads = slices.DeleteFunc(threads, func(c channel) bool {
		t, ok := view.extra[c.ID]
		return !ok || !t.matches(info.ID, info.GuildID, c.Type) || c.ParentID != info.ID.String() ||
			c.Metadata != nil && !c.Metadata.Archived
	})
	for i := range threads {
		t := view.extra[threads[i].ID]
		t.GuildID = info.GuildID
		threads[i].GuildID = info.GuildID.String()
		s.tok.grant.threads.remember(t)
	}
	return map[string]any{"threads": threads, "has_more": res.HasMore}, nil
}

func (s *session) readableChannels(st view, guild snowflake.ID, raws []json.RawMessage) []channel {
	s = s.over(st)
	out := []channel{}
	for _, raw := range raws {
		var c channel
		if json.Unmarshal(raw, &c.channelData) != nil || c.ID.IsZero() {
			continue
		}
		info, d, ok := s.policy().lookupChannel(s.st(), c.ID)
		if !ok || !d.Read || info.GuildID != guild || (info.DM || info.GroupDM) != (guild == 0) {
			continue
		}
		s.projectChannel(&c, &info, d)
		out = append(out, c)
	}
	return out
}

type pinsIn struct {
	ChannelID string `json:"channel_id" jsonschema:"channel, thread, DM or group DM ID"`
	Before    string `json:"before,omitempty" jsonschema:"ISO 8601 time, pins made before it"`
	Limit     int    `json:"limit,omitempty" jsonschema:"number of pins, default 50"`
}

func listPins(ctx context.Context, s *session, in pinsIn) (any, error) {
	info, err := s.readHistory(ctx, in.ChannelID)
	if err != nil {
		return nil, err
	}
	limit := in.Limit
	if limit <= 0 || limit > 50 {
		limit = 50
	}
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if in.Before != "" {
		q.Set("before", in.Before)
	}
	var res struct {
		Items []struct {
			PinnedAt string          `json:"pinned_at"`
			Message  json.RawMessage `json:"message"`
		} `json:"items"`
		HasMore bool `json:"has_more"`
	}
	if err := s.get(ctx, "/channels/"+info.ID.String()+"/messages/pins", q, &res); err != nil {
		return nil, err
	}
	current, ok := s.historyChannel(info.ID)
	if !ok {
		return nil, notFound("channel")
	}
	type pin struct {
		PinnedAt string  `json:"pinned_at"`
		Message  message `json:"message"`
	}
	pins := []pin{}
	s = s.cached()
	for _, it := range res.Items {
		if m, ok := s.message(it.Message, current); ok {
			pins = append(pins, pin{PinnedAt: it.PinnedAt, Message: m})
		}
	}
	return map[string]any{"pins": pins, "has_more": res.HasMore}, nil
}

func getSettings(_ context.Context, s *session, _ noInput) (any, error) {
	if !s.policy().ClassAccess(ClassSettings).Read {
		return nil, notFound("settings")
	}
	return s.settings()
}

func (s *session) settings() (map[string]any, error) {
	out := map[string]any{}
	if device := s.e.device.Load(); device != nil {
		out["device_settings"] = device
	}
	if raw, ok := s.st().Settings(); ok {
		var us settingsproto.PreloadedUserSettings
		if err := protojson.Unmarshal(raw, &us); err != nil {
			return nil, fmt.Errorf("decode user settings: %w", err)
		}
		if s.filterUserSettings(&us, &us) {
			filtered, err := protojson.Marshal(&us)
			if err != nil {
				return nil, err
			}
			raw = filtered
		}
		out["user_settings"] = raw
	}
	guilds := []map[string]any{}
	saved := s.st().GuildSettings()
	s = s.cached()
	for _, raw := range saved {
		var gs map[string]any
		if json.Unmarshal(raw, &gs) != nil {
			continue
		}
		var guildID snowflake.ID
		if gs["guild_id"] != nil {
			var ok bool
			guildID, ok = idOf(gs["guild_id"])
			if !ok || guildID.IsZero() {
				continue
			}
		}
		var overrides []any
		if items, exists := gs["channel_overrides"]; exists {
			rows, _ := items.([]any)
			overrides = slices.DeleteFunc(rows, func(v any) bool {
				m, _ := v.(map[string]any)
				id, ok := idOf(m["channel_id"])
				return !ok || !s.settingsChannel(guildID, id)
			})
			gs["channel_overrides"] = overrides
		}
		if !guildID.IsZero() && !s.guildReadable(guildID) {
			if len(overrides) == 0 {
				continue
			}
			gs = map[string]any{"guild_id": guildID, "channel_overrides": overrides}
		}
		guilds = append(guilds, gs)
	}
	out["guild_settings"] = guilds
	return out, nil
}

func (s *session) channelReadable(id snowflake.ID) bool {
	d, ok := s.policy().ChannelAccess(s.st(), id)
	return ok && d.Read
}

func idOf(v any) (snowflake.ID, bool) {
	str, ok := v.(string)
	if !ok {
		return 0, false
	}
	id, err := snowflake.Parse(str)
	return id, err == nil && !id.IsZero()
}

func listRelationships(ctx context.Context, s *session, _ noInput) (any, error) {
	if !s.policy().ClassAccess(ClassRelationships).Read {
		return nil, notFound("relationships")
	}
	var raws []struct {
		ID       snowflake.ID `json:"id"`
		Type     int          `json:"type"`
		Nickname string       `json:"nickname,omitempty"`
		Since    string       `json:"since,omitempty"`
		User     user         `json:"user"`
	}
	if err := s.get(ctx, "/users/@me/relationships", nil, &raws); err != nil {
		return nil, err
	}
	for i := range raws {
		raws[i].User.trim(s)
	}
	return map[string]any{"relationships": raws, "types": "1 friend, 2 blocked, 3 incoming request, 4 outgoing request"}, nil
}

func (s *session) expressionGuild(kind sdk.Entity, id snowflake.ID) snowflake.ID {
	raw, owner := s.st().GuildExpression(kind, id)
	if raw == nil || !s.guildReadable(owner) {
		return 0
	}
	return owner
}

func (s *session) applicationBinding(channel, app snowflake.ID) sdk.ChannelAppBinding {
	room, grant, ok := s.policy().lookupChannel(s.st(), channel)
	if !ok || !grant.Read || room.ID != channel || room.ApplicationID != app {
		return sdk.ChannelAppBinding{}
	}
	return room.AppBinding()
}

func liveStageID(info *sdk.ChannelInfo) snowflake.ID {
	if info.Type != discord.ChannelGuildStageVoice || info.GuildID.IsZero() {
		return 0
	}
	return info.StageID
}

func (s *session) stageReadable(channelID, stageID snowflake.ID) bool {
	info, grant, ok := s.policy().lookupChannel(s.st(), channelID)
	return ok && grant.Read && info.ID == channelID && liveStageID(&info) == stageID
}

func (s *session) eventRoom(guildID, eventID snowflake.ID) (snowflake.ID, bool) {
	if !s.guildReadable(guildID) {
		return 0, false
	}
	st := s.st()
	raw, ok := st.Lookup(sdk.EntityEvent, guildID, eventID)
	event, valid := discord.ParseScheduledEvent(raw)
	if !ok || !valid || event.ID != eventID || event.GuildID != guildID {
		return 0, false
	}
	return event.ChannelID, s.eventReadable(st, &event)
}

func (s *session) objectReadable(ctx context.Context, kind sdk.Entity, ids []snowflake.ID) error {
	switch kind {
	case sdk.EntityUser:
		if !s.visibleUsers()(ids[0]) {
			return notFound("user")
		}
	case sdk.EntityGuild, sdk.EntityMember, sdk.EntityRole:
		if !s.guildReadable(ids[0]) {
			return notFound("server")
		}
	case sdk.EntityMessage, sdk.EntityAttachment:
		_, err := s.readHistory(ctx, ids[0].String())
		return err
	case sdk.EntitySound:
		st := s.st()
		if !s.guildReadable(ids[0]) {
			return notFound("sound")
		}
		raw, ok := st.Lookup(kind, ids...)
		var sound struct {
			GuildID string `json:"guild_id"`
			SoundID string `json:"sound_id"`
		}
		if !ok || json.Unmarshal(raw, &sound) != nil || sound.GuildID != ids[0].String() || sound.SoundID != ids[1].String() {
			return notFound("sound")
		}
	default:
		return fmt.Errorf("unknown kind %q", kind)
	}
	return nil
}

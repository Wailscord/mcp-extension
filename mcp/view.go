package mcp

import (
	"encoding/json"
	"sync"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/snowflake"
)

type view interface {
	sdk.State
	lurking(guild snowflake.ID) bool
}

type live struct{ sdk.State }

func (v live) lurking(guild snowflake.ID) bool { return guildIsLurking(v, guild) }

type cachedView struct {
	view
	channels map[snowflake.ID]*sdk.ChannelInfo
	guilds   map[snowflake.ID]bool
	lurks    map[snowflake.ID]bool
	me       func() (json.RawMessage, bool)
}

func newCachedView(v view) *cachedView {
	if s, ok := v.(*cachedView); ok {
		return s
	}
	return &cachedView{view: v, channels: map[snowflake.ID]*sdk.ChannelInfo{}, guilds: map[snowflake.ID]bool{},
		lurks: map[snowflake.ID]bool{}, me: sync.OnceValues(v.Me)}
}

func (s *cachedView) Me() (json.RawMessage, bool) { return s.me() }

func (s *cachedView) ChannelInfo(id snowflake.ID) (sdk.ChannelInfo, bool) {
	info, known := s.channels[id]
	if !known {
		if fresh, ok := s.view.ChannelInfo(id); ok {
			info = &fresh
		}
		s.channels[id] = info
	}
	if info == nil {
		return sdk.ChannelInfo{}, false
	}
	return *info, true
}

func (s *cachedView) CanViewGuild(id snowflake.ID) bool {
	return remember(s.guilds, id, s.view.CanViewGuild)
}

func (s *cachedView) lurking(id snowflake.ID) bool { return remember(s.lurks, id, s.view.lurking) }

func remember(known map[snowflake.ID]bool, id snowflake.ID, read func(snowflake.ID) bool) bool {
	v, ok := known[id]
	if !ok {
		v = read(id)
		known[id] = v
	}
	return v
}

func (s *session) st() view {
	switch {
	case s.frozen != nil:
		return s.frozen
	case s.opened != nil:
		return overlayState{view: live{s.d.State()}, extra: s.opened.extra}
	}
	return live{s.d.State()}
}

func (s *session) cached() *session { return s.over(s.st()) }

func (s *session) over(v view) *session {
	c := *s
	c.frozen = newCachedView(v)
	return &c
}

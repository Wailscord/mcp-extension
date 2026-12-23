package mcp

import (
	"container/list"
	"context"
	"encoding/json"
	"net/http"
	"sync"

	"github.com/Wailscord/app/sdk/snowflake"
)

type threadIndex struct {
	mu     sync.Mutex
	byID   map[snowflake.ID]*list.Element
	recent list.List
}

func (idx *threadIndex) remember(t archivedThread) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if item := idx.byID[t.ID]; item != nil {
		item.Value = t
		idx.recent.MoveToFront(item)
		return
	}
	if idx.byID == nil {
		idx.byID = make(map[snowflake.ID]*list.Element)
	}
	if len(idx.byID) == 256 {
		oldest := idx.recent.Remove(idx.recent.Back()).(archivedThread)
		delete(idx.byID, oldest.ID)
	}
	idx.byID[t.ID] = idx.recent.PushFront(t)
}

func (idx *threadIndex) lookup(id snowflake.ID) (archivedThread, bool) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if item := idx.byID[id]; item != nil {
		return item.Value.(archivedThread), true
	}
	return archivedThread{}, false
}

type openedThread struct {
	extra map[snowflake.ID]archivedThread
	raw   json.RawMessage
}

func (s *session) openThread(ctx context.Context, id snowflake.ID) error {
	hint, ok := s.tok.grant.threads.lookup(id)
	if !ok {
		return notFound("channel")
	}
	extra := map[snowflake.ID]archivedThread{id: hint}
	view := overlayState{view: live{s.d.State()}, extra: extra}
	if d, ok := s.policy().ChannelAccess(view, id); !ok || !d.Read {
		return notFound("channel")
	}
	raw, err := s.request(ctx, http.MethodGet, "/channels/"+id.String(), nil, nil)
	if err != nil {
		if channelUnavailable(err) {
			return notFound("channel")
		}
		return err
	}
	var current archivedThread
	if json.Unmarshal(raw, &current) != nil || current.ID != id || !current.matches(hint.ParentID, hint.GuildID, hint.Type) {
		return notFound("channel")
	}
	current.GuildID = hint.GuildID
	extra[id] = current
	s.opened = &openedThread{extra: extra, raw: raw}
	return nil
}

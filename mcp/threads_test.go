package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/snowflake"
)

const archivePage = `{"threads":[
	{"id":"900","parent_id":"111","type":11,"name":"old title","thread_metadata":{"archived":true}},
	{"id":"901","parent_id":"111","type":12,"name":"restricted"},
	{"id":"902","parent_id":"111","type":11,"guild_id":"200","name":"wrong guild"},
	{"id":"903","parent_id":"113","type":11,"name":"wrong parent"},
	{"id":"904","parent_id":"111","type":11,"name":"blocked"},
	{"id":"905","parent_id":"111","type":11,"name":"active","thread_metadata":{"archived":false}},
	{"id":"300","parent_id":"111","type":11,"name":"not a thread"}
],"has_more":true}`

const archivedRoom = `{"id":"900","parent_id":"111","type":11,"name":"new title","thread_metadata":{"archived":true,"locked":true}}`

type threadDiscord struct {
	*fakeDiscord
	page        json.RawMessage
	room        json.RawMessage
	roomErr     error
	duringFetch func()
}

func (d *threadDiscord) Request(ctx context.Context, method, path string, q url.Values, body json.RawMessage) (json.RawMessage, error) {
	res, err := d.fakeDiscord.Request(ctx, method, path, q, body)
	switch path {
	case "/channels/111/threads/search", "/guilds/100/messages/search":
		return d.page, nil
	case "/channels/900", "/channels/901":
		return d.room, d.roomErr
	case "/channels/900/messages":
		if d.duringFetch != nil {
			d.duringFetch()
		}
	}
	return res, err
}

func (h *harness) archive() *threadDiscord {
	d := &threadDiscord{fakeDiscord: h.d, page: json.RawMessage(archivePage), room: json.RawMessage(archivedRoom)}
	h.setDiscord(d)
	return d
}

func TestArchivedThreadToolsAndResources(t *testing.T) {
	h := newHarness(t)
	h.archive()
	cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{904: {Read: Deny}, lobby: {Write: Allow}}}))
	out, failed := callTool(t, cs, "list_threads", threadsIn{ChannelID: "111", Archived: true})
	var page struct {
		Threads []channel `json:"threads"`
		HasMore bool      `json:"has_more"`
	}
	if failed || json.Unmarshal([]byte(out), &page) != nil || len(page.Threads) != 1 || !page.HasMore || page.Threads[0].ID != 900 || page.Threads[0].GuildID != "100" {
		t.Fatalf("archive page: %s", out)
	}
	other := h.session(h.token(Policy{}))
	for _, id := range []string{"900", "901", "902", "903", "904", "905", "999"} {
		reader := cs
		if id == "900" {
			reader = other
		}
		if text, denied := callTool(t, reader, "get_channel", channelIn{ChannelID: id}); !denied || text != "channel not found" {
			t.Errorf("unexpected access to %s: %s", id, text)
		}
	}
	if got := h.d.sent("GET"); len(got) != 1 || got[0].Query.Get("archived") != "true" {
		t.Fatalf("lookups outside the returned page: %v", got)
	}
	for tool, args := range map[string]any{
		"list_channels": guildIn{GuildID: "100"}, "list_threads": threadsIn{ChannelID: "111"},
	} {
		if text, denied := callTool(t, cs, tool, args); denied || strings.Contains(text, `"900"`) || !strings.Contains(text, "pub-thread") {
			t.Fatalf("active threads in %s: %s", tool, text)
		}
	}
	room, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/900"})
	if err != nil || len(room.Contents) != 1 || !strings.Contains(room.Contents[0].Text, "new title") || !strings.Contains(room.Contents[0].Text, `"locked"`) {
		t.Fatalf("current channel: %v, %v", room, err)
	}
	out, failed = callTool(t, cs, "read_messages", readMessagesIn{ChannelID: "900", Limit: 1})
	if failed {
		t.Fatal(out)
	}
	checkHistory(t, out, "api", "hello 2")
	messages, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/900/messages"})
	if err != nil || len(messages.Contents) != 1 {
		t.Fatalf("thread resource: %v, %v", messages, err)
	}
	checkHistory(t, messages.Contents[0].Text, "api", "hello 2", "hello 1")
	if text, denied := callTool(t, cs, "send_message", sendIn{ChannelID: "900", Content: "test"}); !denied || !strings.Contains(text, "no write access") || len(h.d.sent("POST")) != 0 {
		t.Fatalf("write grant escaped its channel: %s", text)
	}
}

func TestArchivedForumTags(t *testing.T) {
	h := newHarness(t)
	parent := h.d.st.infos[general]
	parent.Type = 16
	h.d.st.infos[general] = parent
	d := h.archive()
	d.page = json.RawMessage(`{"threads":[
		{"id":"900","parent_id":"111","type":19,"applied_tags":["700"]},
		{"id":"901","parent_id":"111","type":19,"applied_tags":["701"]},
		{"id":"902","parent_id":"113","type":19,"applied_tags":["702"]}
	]}`)
	cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{901: {Read: Deny}}}))
	out, failed := callTool(t, cs, "list_threads", threadsIn{ChannelID: "111", Archived: true})
	if failed || !strings.Contains(out, `"700"`) || strings.Contains(out, `"701"`) || strings.Contains(out, `"702"`) {
		t.Fatalf("archived post tags: %s", out)
	}
}

func TestThreadDiscoveryFromSearch(t *testing.T) {
	h := newHarness(t)
	d := h.archive()
	d.page = json.RawMessage(`{"threads":[
		{"id":"900","type":19,"parent_id":"111"}, {"id":"901","type":11,"parent_id":"111"},
		{"id":"902","type":11,"parent_id":"211"}, {"id":"903","type":12,"parent_id":"111"}
	],"messages":[
		[{"id":"8","channel_id":"900","content":"visible"}],
		[{"id":"9","channel_id":"901","content":"secret","flags":64}],
		[{"id":"10","channel_id":"902","content":"secret"}],
		[{"id":"11","channel_id":"903","content":"secret"}]
	],"total_results":4}`)
	d.room = json.RawMessage(`{"id":"900","type":19,"parent_id":"111","guild_id":"100"}`)
	d.historyPage = json.RawMessage(`[{"id":"8","channel_id":"900","content":"selected","attachments":[{"id":"7","filename":"wave.png"}]}]`)
	h.startDebug()
	cs := h.session(h.token(Policy{}))
	out, failed := callTool(t, cs, "search_messages", searchIn{GuildID: "100", Content: "query"})
	if failed || !strings.Contains(out, "visible") || strings.Contains(out, "secret") || strings.Contains(out, "total_results") {
		t.Fatalf("search: %s", out)
	}
	for _, id := range []string{"901", "902", "903"} {
		if out, failed := callTool(t, cs, "get_channel", channelIn{ChannelID: id}); !failed || out != "channel not found" {
			t.Errorf("filtered search match %s: %s", id, out)
		}
	}
	if got := d.sent("GET"); len(got) != 1 {
		t.Fatalf("filtered search matches triggered requests: %v", got)
	}
	if out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: "900", MessageID: "8"}); failed || !strings.Contains(out, "selected") {
		t.Fatalf("open search result: %s", out)
	}
	if out, failed := callTool(t, cs, "debug_inspect_resource", inspectIn{Kind: "attachment", IDs: []string{"900", "8", "7"}}); failed || !strings.Contains(out, "wave.png") || strings.Contains(out, "selected") {
		t.Fatalf("inspect selected attachment: %s", out)
	}
}

func TestArchivedThreadHiddenDownloads(t *testing.T) {
	h := newHarness(t)
	d := h.archive()
	cs := h.session(h.token(Policy{}))
	const msg = `{"id":"8","channel_id":"900","content":"visible","attachments":[{"id":"7","filename":"file.png","url":"download"}]}`
	const hidden = `{"id":"900","parent_id":"111","type":11,"flags":32768}`
	d.historyPage = json.RawMessage(`[` + msg + `]`)
	for _, room := range []string{hidden, archivedRoom} {
		d.page = json.RawMessage(`{"threads":[` + room + `],"messages":[[` + msg + `]]}`)
		d.room = json.RawMessage(room)
		out, failed := callTool(t, cs, "search_messages", searchIn{GuildID: "100", Content: "visible"})
		if failed || !strings.Contains(out, "file.png") || strings.Contains(out, "download") != (room == archivedRoom) {
			t.Fatalf("archived search: %s", out)
		}
	}
	setParent := func(hidden bool) {
		parent := d.st.infos[general]
		parent.DownloadsHidden = hidden
		d.st.infos[general] = parent
	}
	for _, tc := range []struct {
		room          string
		parent, allow bool
	}{
		{hidden, false, false}, {archivedRoom, true, false}, {archivedRoom, false, true},
	} {
		setParent(false)
		d.room = json.RawMessage(tc.room)
		d.duringFetch = func() { setParent(tc.parent) }
		out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: "900", MessageID: "8"})
		if failed || !strings.Contains(out, "file.png") || strings.Contains(out, "download") != tc.allow {
			t.Fatalf("archived access %+v: %s", tc, out)
		}
	}
	setParent(true)
	h.d.st.history = map[snowflake.ID][]json.RawMessage{900: {json.RawMessage(msg)}}
	d.duringFetch = nil
	d.historyErr = &sdk.NetworkError{Message: "timeout"}
	out, failed := callTool(t, cs, "read_messages", readMessagesIn{ChannelID: "900"})
	if failed || !strings.Contains(out, `"source":"cache"`) || !strings.Contains(out, "file.png") || strings.Contains(out, "download") {
		t.Fatalf("archived cache: %s", out)
	}
}
func TestArchivedThreadRechecksDiscordAccess(t *testing.T) {
	h := newHarness(t)
	d := h.archive()
	cs := h.session(h.token(Policy{}))
	if out, failed := callTool(t, cs, "list_threads", threadsIn{ChannelID: "111", Archived: true}); failed || !strings.Contains(out, "old title") {
		t.Fatal(out)
	}
	denied := func() {
		t.Helper()
		if out, failed := callTool(t, cs, "read_messages", readMessagesIn{ChannelID: "900"}); !failed || out != "channel not found" {
			t.Fatalf("access after change: %s", out)
		}
	}
	for _, room := range []string{
		`{"id":"300","type":11,"parent_id":"111"}`, `{"id":"900","type":1,"parent_id":"111"}`,
		`{"id":"900","type":12,"parent_id":"111"}`, `{"id":"900","type":11,"parent_id":"113"}`,
		`{"id":"900","type":11,"parent_id":"111","guild_id":"200"}`,
		`{"id":"900","type":11,"parent_id":"111","nsfw":true}`, `{"id":"900","type":11,"parent_id":"111","flags":512}`,
	} {
		d.room = json.RawMessage(room)
		denied()
	}
	d.room = json.RawMessage(archivedRoom)
	for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
		d.roomErr = &sdk.APIError{Status: status, Message: "private"}
		denied()
	}
	d.roomErr = nil
	parent := d.st.infos[general]
	parent.HistoryDenied = true
	d.st.infos[general] = parent
	denied()
	parent.HistoryDenied = false
	parent.ViewDenied = true
	d.st.infos[general] = parent
	before := len(d.sent("GET"))
	denied()
	parent.ViewDenied = false
	d.st.infos[general] = parent
	d.st.infos[900] = sdk.ChannelInfo{ID: 900, ParentID: general, GuildID: gAlpha, Type: 11, Thread: true, ViewDenied: true}
	denied()
	delete(d.st.infos, 900)
	if got := len(d.sent("GET")); got != before {
		t.Fatal("requested a channel after the gateway denied access")
	}
	for _, req := range d.sent("GET") {
		if strings.HasSuffix(req.Path, "/messages") {
			t.Fatalf("requested inaccessible history: %v", req)
		}
	}
	d.duringFetch = func() {
		parent.Public = false
		d.st.infos[general] = parent
	}
	denied()
}

func TestArchivedThreadPageEviction(t *testing.T) {
	h := newHarness(t)
	d := h.archive()
	cs := h.session(h.token(Policy{}))
	for offset := 0; offset < 257; offset += 25 {
		var rows []archivedThread
		for i := offset; i < min(offset+25, 257); i++ {
			rows = append(rows, archivedThread{ID: snowflake.ID(900 + i), ParentID: general, Type: 11})
		}
		d.page = raw(map[string]any{"threads": rows})
		if out, failed := callTool(t, cs, "list_threads", threadsIn{ChannelID: "111", Archived: true, Offset: offset}); failed {
			t.Fatal(out)
		}
	}
	before := len(d.sent("GET"))
	if out, failed := callTool(t, cs, "get_channel", channelIn{ChannelID: "900"}); !failed || out != "channel not found" || len(d.sent("GET")) != before {
		t.Fatalf("evicted thread still opened: %s", out)
	}
	d.room = json.RawMessage(`{"id":"901","parent_id":"111","type":11,"name":"retained"}`)
	if out, failed := callTool(t, cs, "get_channel", channelIn{ChannelID: "901"}); failed || !strings.Contains(out, "retained") {
		t.Fatalf("oldest retained page: %s", out)
	}
}

func TestThreadDiscoveryExpiresWithGrant(t *testing.T) {
	h := newHarness(t)
	d := h.archive()
	d.room = json.RawMessage(`{"id":"901","type":12,"parent_id":"111","name":"restricted"}`)
	policy := Policy{Channels: map[snowflake.ID]Rule{901: {Read: Allow}}}
	secret := h.token(policy)
	id := rpc[[]TokenInfo](h, "tokens.list", nil)[0].ID
	for _, change := range []string{"policy", "logout", "new authorization"} {
		cs := h.session(secret)
		out, failed := callTool(t, cs, "list_threads", threadsIn{ChannelID: "111", Archived: true})
		if failed || !strings.Contains(out, "restricted") {
			t.Fatal(out)
		}
		if out, failed := callTool(t, cs, "get_channel", channelIn{ChannelID: "901"}); failed || !strings.Contains(out, "restricted") {
			t.Fatal(out)
		}
		switch change {
		case "new authorization":
			h.d.rotateLogin()
		case "policy":
			h.call("tokens.update", updateArgs{ID: id, Policy: &Policy{}})
			h.call("tokens.update", updateArgs{ID: id, Policy: &policy})
		case "logout":
			h.setDiscord(nil)
			h.publish("discord.connection")
			h.setDiscord(d)
		}
		before := len(d.sent("GET"))
		if out, failed := callTool(t, h.session(secret), "read_messages", readMessagesIn{ChannelID: "901"}); !failed || out != "channel not found" || len(d.sent("GET")) != before {
			t.Fatalf("thread discovery survived %s: %s", change, out)
		}
	}
}

package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/snowflake"
)

func checkHistory(t *testing.T, text, source string, want ...string) {
	t.Helper()
	var page struct {
		Source   string
		Partial  bool
		Error    string
		Messages []struct{ Content string }
	}
	if err := json.Unmarshal([]byte(text), &page); err != nil {
		t.Fatalf("history: %v: %s", err, text)
	}
	var got []string
	for _, m := range page.Messages {
		got = append(got, m.Content)
	}
	if !slices.Equal(got, want) || page.Source != source || page.Partial != (source == "cache") || (page.Error != "") != page.Partial {
		t.Errorf("history = %s, want %s %q", text, source, want)
	}
}

func TestHistoryRefreshesSparseCache(t *testing.T) {
	h := newHarness(t)
	var cached []json.RawMessage
	for i := 1; i <= 50; i++ {
		cached = append(cached, raw(map[string]any{"channel_id": "111", "id": fmt.Sprint(i), "content": "old"}))
	}
	h.d.st.history = map[snowflake.ID][]json.RawMessage{general: cached}
	h.d.historyPage = json.RawMessage(`[
		{"id":"99","channel_id":"111","content":"first"},
		{"id":"101","channel_id":"111","content":"last"},
		{"id":"102","channel_id":"111","flags":64,"content":"private"},
		{"id":"103","channel_id":"300","content":"wrong channel"},
		{"id":"100","channel_id":"111","content":"middle"}
	]`)
	cs := h.session(h.token(Policy{}))
	out, failed := callTool(t, cs, "read_messages", readMessagesIn{ChannelID: "111", Limit: 2})
	if failed {
		t.Fatal(out)
	}
	checkHistory(t, out, "api", "last", "middle")
	res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/111/messages"})
	if err != nil || len(res.Contents) != 1 {
		t.Fatalf("history resource: %v, %v", res, err)
	}
	checkHistory(t, res.Contents[0].Text, "api", "last", "middle", "first")
	for _, tc := range []struct{ cursor, id, want string }{
		{"before", "102", "last"}, {"after", "98", "first"}, {"around", "100", "middle"},
	} {
		out, failed := callTool(t, cs, "read_messages", map[string]any{"channel_id": "111", tc.cursor: tc.id, "limit": 1})
		if failed {
			t.Fatal(out)
		}
		checkHistory(t, out, "api", tc.want)
		reqs := h.d.sent("GET")
		q := reqs[len(reqs)-1].Query
		if q.Get(tc.cursor) != tc.id || q.Get("limit") != "1" {
			t.Errorf("%s page requested with %v", tc.cursor, q)
		}
	}
}

func TestHistoryFallback(t *testing.T) {
	h := newHarness(t)
	h.d.st.history = map[snowflake.ID][]json.RawMessage{dmBot: {
		json.RawMessage(`{"id":"9","channel_id":"301","content":"older"}`),
		json.RawMessage(`{"id":"10","channel_id":"301","content":"newer","message_reference":{"channel_id":"300"},"referenced_message":{"channel_id":"300","content":"secret"}}`),
		json.RawMessage(`{"id":"11","channel_id":"301","flags":"64","content":"secret"}`),
		json.RawMessage(`{"id":"12","channel_id":"300","content":"secret"}`),
		json.RawMessage(`{"id":"13","channel_id":"301","flags":"4295098368","content":"secret"}`),
	}}
	h.d.historyErr = &sdk.NetworkError{Message: "transport: lookup test.invalid"}
	cs := h.session(h.token(Policy{}))
	out, failed := callTool(t, cs, "read_messages", readMessagesIn{ChannelID: "301", Limit: 5})
	if failed {
		t.Fatal(out)
	}
	res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/301/messages"})
	if err != nil || len(res.Contents) != 1 {
		t.Fatalf("history resource: %v, %v", res, err)
	}
	for _, text := range []string{out, res.Contents[0].Text} {
		checkHistory(t, text, "cache", "newer", "older")
		if strings.Contains(text, "secret") || strings.Contains(text, "test.invalid") {
			t.Errorf("history exposed private data: %s", text)
		}
	}
	for _, in := range []readMessagesIn{
		{ChannelID: "301", Limit: 1}, {ChannelID: "111"}, {ChannelID: "300"},
		{ChannelID: "301", Before: "10"}, {ChannelID: "301", After: "9"}, {ChannelID: "301", Around: "9"},
	} {
		if out, failed := callTool(t, cs, "read_messages", in); !failed || strings.Contains(out, "newer") {
			t.Errorf("unexpected cache fallback for %+v: %s", in, out)
		}
	}
}

func TestHistoryErrorsWithWarmCache(t *testing.T) {
	for _, failure := range []error{
		&sdk.APIError{Status: http.StatusForbidden}, &sdk.APIError{Status: http.StatusNotFound},
		&sdk.APIError{Status: http.StatusTooManyRequests}, sdk.ErrOffline,
		&url.Error{Op: "GET", Err: context.Canceled}, nil,
	} {
		t.Run(fmt.Sprint(failure), func(t *testing.T) {
			h := newHarness(t)
			h.d.st.history = map[snowflake.ID][]json.RawMessage{general: {raw(fakeMessage("111", "2"))}}
			h.d.historyErr = failure
			h.d.historyPage = json.RawMessage(`{"invalid":true}`)
			cs := h.session(h.token(Policy{}))
			if out, failed := callTool(t, cs, "read_messages", readMessagesIn{ChannelID: "111", Limit: 1}); !failed || strings.Contains(out, "hello") {
				t.Errorf("history returned %s for %v", out, failure)
			}
			if res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/111/messages"}); err == nil {
				t.Errorf("history resource returned %v for %v", res, failure)
			}
		})
	}
}

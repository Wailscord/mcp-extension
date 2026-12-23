package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/myoo-ai/mcp-framework/approval"
	"github.com/myoo-ai/mcp-framework/audit"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/sdktest"
	"github.com/Wailscord/app/sdk/snowflake"
)

func manager(rule Mode) Policy {
	return Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Allow, Manage: rule}}}
}

func (h *harness) expect(secret, tool string, args any, want string) {
	h.t.Helper()
	if out, failed := callTool(h.t, h.session(secret), tool, args); !failed || !strings.Contains(out, want) {
		h.t.Errorf("%s = %q, want %q", tool, out, want)
	}
}

func TestWriteAccessDoesNotManage(t *testing.T) {
	h := newHarness(t)
	names := toolNames(t, h.session(h.token(Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Allow, Write: Allow}}})))
	for _, name := range []string{"ban_member", "edit_server", "delete_channel", "create_role", "call_api", "join_server", "send_friend_request"} {
		if slices.Contains(names, name) {
			t.Errorf("a token that may write is offered %s", name)
		}
	}
}

func TestManagingAServer(t *testing.T) {
	h := newHarness(t)
	secret := h.token(manager(Allow))
	cs := h.session(secret)
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"create_channel", map[string]any{"guild_id": "100", "name": "news", "parent_id": "110", "slowmode": 5, "permission_overwrites": []any{
			map[string]any{"id": "100", "type": "role", "deny": []string{"VIEW_CHANNEL"}}}},
			`POST /guilds/100/channels {"name":"news","parent_id":"110","permission_overwrites":[{"allow":"0","deny":"1024","id":"100","type":0}],"rate_limit_per_user":5}`},
		{"set_channel_permissions", map[string]any{"channel_id": "111", "overwrite_id": "2", "type": "member", "allow": []string{"SEND_MESSAGES", "VIEW_CHANNEL"}},
			`PUT /channels/111/permissions/2 {"allow":"3072","deny":"0","id":"2","type":1}`},
		{"move_channels", map[string]any{"guild_id": "100", "channels": []any{map[string]any{"id": "111", "position": 2}}}, `PATCH /guilds/100/channels [{"id":"111","position":2}]`},
		{"timeout_member", map[string]any{"guild_id": "100", "user_id": "2", "minutes": 0}, `PATCH /guilds/100/members/2 {"communication_disabled_until":null}`},
		{"ban_member", map[string]any{"guild_id": "100", "user_id": "2", "delete_message_seconds": 60}, `PUT /guilds/100/bans/2 {"delete_message_seconds":60}`},
		{"delete_role", map[string]any{"guild_id": "100", "role_id": "5"}, `DELETE /guilds/100/roles/5 `},
	} {
		h.d.requests = nil
		if out, failed := callTool(t, cs, tc.tool, tc.args); failed {
			t.Errorf("%s: %s", tc.tool, out)
			continue
		}
		r := h.d.requests[0]
		if got := fmt.Sprintf("%s %s %s", r.Method, r.Path, string(r.Body)); got != tc.want {
			t.Errorf("%s sent %s, want %s", tc.tool, got, tc.want)
		}
	}
	h.d.requests = nil
	for _, tc := range []struct {
		tool, want string
		args       map[string]any
	}{
		{"edit_server", "server not found", map[string]any{"guild_id": "300", "name": "x"}},
		{"edit_server", "no manage access", map[string]any{"guild_id": "200", "name": "x"}},
		{"delete_channel", "no manage access", map[string]any{"channel_id": "211"}},
		{"create_channel", "channel 211 not found", map[string]any{"guild_id": "100", "name": "x", "parent_id": "211"}},
		{"move_channels", "channel 211 not found", map[string]any{"guild_id": "100", "channels": []any{map[string]any{"id": "211"}}}},
		{"delete_webhook", "", map[string]any{"guild_id": "100", "webhook_id": "9"}},
	} {
		h.expect(secret, tc.tool, tc.args, tc.want)
	}
	for _, r := range h.d.requests {
		if r.Method != "GET" {
			t.Errorf("a refused call reached Discord: %+v", r)
		}
	}
}

func TestActionTables(t *testing.T) {
	seen := map[string]bool{}
	for _, table := range [][]action{messageActions, threadActions, channelActions, serverActions, roleActions, moderationActions,
		expressionActions, eventActions, inviteActions, integrationActions, friendActions, membershipActions, profileActions} {
		for _, a := range table {
			schema := a.schema()
			if seen[a.name] || a.title == "" || a.about == "" || a.area == "" {
				t.Errorf("%s is incomplete or repeated", a.name)
			}
			seen[a.name] = true
			for _, m := range placeholder.FindAllStringSubmatch(a.path, -1) {
				if p := schema.Properties[m[1]]; p == nil || !slices.Contains(schema.Required, m[1]) || p.Pattern == "" && m[1] != "emoji" {
					t.Errorf("%s: {%s} is not a checked argument", a.name, m[1])
				}
			}
			if a.class == destructive && a.on.needs() == "" {
				t.Errorf("%s is destructive but needs no access", a.name)
			}
		}
	}
	if !regexp.MustCompile(idPattern).MatchString("123") || regexp.MustCompile(idPattern).MatchString("1/2") {
		t.Error("ID pattern")
	}
}

func TestListsHaveADefaultSize(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(manager(Allow)))
	for args, want := range map[string]string{`{"guild_id":"100"}`: "limit=100", `{"guild_id":"100","limit":5,"after":"2"}`: "after=2&limit=5"} {
		h.d.requests = nil
		if out, failed := callTool(t, cs, "list_bans", json.RawMessage(args)); failed || h.d.requests[0].Query.Encode() != want {
			t.Errorf("list_bans %s: %s, %+v", args, out, h.d.requests)
		}
	}
}

func TestFieldErrors(t *testing.T) {
	err := explain(&sdk.APIError{Status: 400, Code: 50035, Message: "Invalid Form Body", Errors: json.RawMessage(
		`{"channels":{"0":{"name":{"_errors":[{"code":"BASE_TYPE_REQUIRED","message":"This field is required"}]}}},"_errors":[{"message":"Too many"}]}`)})
	if got := err.Error(); !strings.HasSuffix(got, "request: Too many. channels.0.name: This field is required") {
		t.Errorf("explain = %s", got)
	}
}

func TestActionLimits(t *testing.T) {
	h := newHarness(t)
	policy := manager(Allow)
	policy.Actions = map[string]Mode{"@moderation": Ask, "kick_member": Deny, "@roles": Deny, "create_role": Allow}
	secret := h.token(policy)
	names := toolNames(t, h.session(secret))
	for name, want := range map[string]bool{"ban_member": true, "kick_member": false, "delete_role": false, "create_role": true, "edit_channel": true, "list_bans": true} {
		if slices.Contains(names, name) != want {
			t.Errorf("%s offered = %v", name, !want)
		}
	}
	h.expect(secret, "ban_member", map[string]any{"guild_id": "100", "user_id": "2"}, "waits for the user's approval")
	if out, failed := callTool(t, h.session(secret), "create_role", map[string]any{"guild_id": "100", "name": "x"}); failed {
		t.Errorf("create_role: %s", out)
	}
	policy = manager(Ask)
	policy.Actions = map[string]Mode{"*": Allow}
	h.expect(h.token(policy), "create_role", map[string]any{"guild_id": "100", "name": "x"}, "waits for the user's approval")
}

func TestApproveAll(t *testing.T) {
	h := newHarness(t)
	secret, other := h.token(manager(Ask)), h.token(manager(Ask))
	ban := func(user string) map[string]any { return map[string]any{"guild_id": "100", "user_id": user} }
	h.expect(secret, "ban_member", ban("2"), "waits")
	h.expect(secret, "ban_member", ban("3"), "waits")
	h.expect(other, "ban_member", ban("2"), "waits")
	pending := rpc[[]approval.Request](h, "approvals.list", nil)
	h.reject("approvals.allow", allowArgs{ID: pending[0].ID, Minutes: 7})
	info := rpc[TokenInfo](h, "approvals.allow", allowArgs{ID: pending[0].ID, Minutes: 30})
	if left := time.Until(info.AutoApprove); left < 29*time.Minute || left > 30*time.Minute {
		t.Fatalf("approves for %v", left)
	}
	if rest := rpc[[]approval.Request](h, "approvals.list", nil); len(rest) != 1 {
		t.Fatalf("%d requests still wait, want the other token's", len(rest))
	}
	cs := h.session(secret)
	for _, user := range []string{"2", "3", "4"} {
		if out, failed := callTool(t, cs, "ban_member", ban(user)); failed {
			t.Errorf("ban %s: %s", user, out)
		}
	}
	h.expect(other, "ban_member", ban("4"), "waits")
	h.call("approvals.stop", idArgs{ID: info.ID})
	h.expect(secret, "ban_member", ban("5"), "waits")

	pending = rpc[[]approval.Request](h, "approvals.list", nil)
	i := slices.IndexFunc(pending, func(r approval.Request) bool { return strings.Contains(string(r.Arguments), `"5"`) })
	h.call("approvals.allow", allowArgs{ID: pending[i].ID, Minutes: 5})
	policy := manager(Ask)
	policy.Actions = map[string]Mode{"@roles": Deny}
	h.call("tokens.update", updateArgs{ID: info.ID, Policy: &policy})
	h.expect(secret, "ban_member", ban("6"), "waits")
}

func TestRawAPI(t *testing.T) {
	h := newHarness(t)
	policy := manager(Allow)
	if names := toolNames(t, h.session(h.token(policy))); slices.Contains(names, "read_api") || slices.Contains(names, "call_api") {
		t.Fatal("the raw API is open without its own grant")
	}
	policy.Classes = map[Class]Rule{ClassAPI: {Read: Allow, Write: Allow}}
	secret := h.token(policy)
	h.d.requests = nil
	for path, want := range map[string]string{
		"/auth/login": "not available", "/users/@me/billing/payment-sources": "not available", "/users/@me/../@me/billing": "simplest form",
		"/users/@me/%62illing/payment-sources": "not available", "/channels/112/webhooks?x=1": "no query", "/guilds/300/roles": "server not found",
		"/channels/300/messages": "channel not found",
	} {
		h.expect(secret, "read_api", map[string]any{"path": path}, want)
	}
	h.expect(secret, "call_api", map[string]any{"method": "PATCH", "path": "/users/@me", "body": map[string]any{"password": "x"}}, "how the user signs in")
	h.expect(secret, "call_api", map[string]any{"method": "POST", "path": "/guilds/200/roles", "body": map[string]any{}}, "no access")
	for path, want := range map[string]string{
		"/Users/@me/Billing": "not available", "/Channels/300/messages": "channel not found", "/CHANNELS/300/webhooks": "channel not found",
		"/GUILDS/300/roles": "server not found", "/Guilds/300": "server not found", "/Stage-Instances/300": "channel not found", "/%43hannels/300": "channel not found",
	} {
		h.expect(secret, "read_api", map[string]any{"path": path}, want)
	}
	h.expect(secret, "call_api", map[string]any{"method": "DELETE", "path": "/Channels/211"}, "no access")
	h.expect(secret, "call_api", map[string]any{"method": "POST", "path": "/GUILDS/200/roles", "body": map[string]any{}}, "no access")
	h.expect(secret, "read_api", map[string]any{"path": "/applications/1/commands", "query": map[string]string{"guild_id": "300"}}, "server not found")
	forward := map[string]any{"message_reference": map[string]any{"type": 1, "channel_id": "300", "message_id": "9"}}
	h.expect(secret, "call_api", map[string]any{"method": "POST", "path": "/channels/111/messages", "body": forward}, "channel not found")
	h.expect(secret, "call_api", map[string]any{"method": "POST", "path": "/interactions", "body": map[string]any{"data": []any{map[string]any{"channel_id": "211"}}}}, "no access")
	if len(h.d.requests) != 0 {
		t.Fatalf("refused paths reached Discord: %+v", h.d.requests)
	}
	if out, failed := callTool(t, h.session(secret), "call_api", map[string]any{"method": "POST", "path": "/guilds/100/roles", "body": map[string]any{"name": "x"}}); failed || len(h.d.requests) != 1 {
		t.Fatalf("call_api: %s", out)
	}
}

func notesManifest() sdk.Manifest {
	schema := json.RawMessage(`{"type":"object","required":["channel_id"],"properties":{"channel_id":{"type":"string"},"note":{"type":"string"}}}`)
	return sdk.Manifest{API: 1, ID: "notes.app", Name: "Notes", Version: "1.0.0", Tools: []sdk.Tool{
		{Name: "read_note", Title: "Read note", Description: "Reads a note.", Class: sdk.ToolRead, Input: schema,
			References: []sdk.ToolReference{{Argument: "channel_id", Kind: sdk.EntityChannel}}},
		{Name: "save_note", Title: "Save note", Description: "Saves a note.", Class: sdk.ToolWrite, Input: schema,
			References: []sdk.ToolReference{{Argument: "channel_id", Kind: sdk.EntityChannel, Access: sdk.AccessWrite}}},
	}}
}

func TestToolsOfOtherExtensions(t *testing.T) {
	h := newHarness(t)
	var calls []sdk.ToolCall
	policy := Policy{Extensions: map[string]Rule{"notes.app": {Read: Allow, Write: Allow}}, Channels: map[snowflake.ID]Rule{general: {Write: Ask}, lobby: {Write: Allow}}}
	secret := h.token(policy)
	if slices.Contains(toolNames(t, h.session(secret)), "notes_app_read_note") {
		t.Fatal("listed a tool of a stopped extension")
	}
	h.client.Start(notesManifest(), func(_ context.Context, host *sdk.Host) error {
		host.HandleTools(func(_ context.Context, call sdk.ToolCall) (any, error) {
			calls = append(calls, call)
			return map[string]string{"note": "kept"}, nil
		})
		return nil
	})
	h.settle()
	if out, failed := callTool(t, h.session(secret), "notes_app_read_note", map[string]any{"channel_id": "111"}); failed || !strings.Contains(out, "kept") {
		t.Fatalf("read: %s", out)
	}
	if c := calls[0]; c.Name != "read_note" || len(c.Targets) != 1 || c.Targets[0].IDs[0] != general {
		t.Fatalf("call %+v", c)
	}
	h.expect(secret, "notes_app_read_note", map[string]any{"channel_id": "112"}, "channel not found")
	h.expect(secret, "notes_app_save_note", map[string]any{"channel_id": "111"}, "waits for the user's approval")
	h.expect(secret, "notes_app_save_note", map[string]any{"channel_id": "211"}, "no write access")
	if out, failed := callTool(t, h.session(secret), "notes_app_save_note", map[string]any{"channel_id": "113", "note": "x"}); failed {
		t.Fatalf("save: %s", out)
	}
	if len(calls) != 2 {
		t.Fatalf("refused calls reached the extension: %+v", calls)
	}
	policy.Extensions = map[string]Rule{"notes.app": {Read: Deny}}
	if slices.Contains(toolNames(t, h.session(h.token(policy))), "notes_app_read_note") {
		t.Fatal("listed a tool of a denied extension")
	}
	if (Policy{}).ExtensionAccess("notes.app").Read {
		t.Fatal("an extension is open without a grant")
	}
}

func TestApprovalRechecksTheTargetsOfAnExtension(t *testing.T) {
	for want, change := range map[string]func(*sdk.ChannelInfo){
		"channel not found": func(c *sdk.ChannelInfo) { c.ViewDenied = true },
		"no write access":   func(c *sdk.ChannelInfo) { c.ParticipationDenied = true },
	} {
		t.Run(want, func(t *testing.T) {
			h := newHarness(t)
			called := false
			h.client.Start(notesManifest(), func(_ context.Context, host *sdk.Host) error {
				host.HandleTools(func(context.Context, sdk.ToolCall) (any, error) {
					called = true
					return nil, nil
				})
				return nil
			})
			h.settle()
			secret := h.token(Policy{Extensions: map[string]Rule{"notes.app": {Read: Allow, Write: Allow}}, Channels: map[snowflake.ID]Rule{general: {Write: Ask}}})
			h.approveAfter(func() {
				c := h.d.st.infos[general]
				change(&c)
				h.d.st.infos[general] = c
			})
			h.expect(secret, "notes_app_save_note", map[string]any{"channel_id": "111"}, want)
			if called {
				t.Fatal("the extension ran after the account lost access")
			}
		})
	}
}

func TestAuditLogSurvivesLargeEntries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	old := `{"kind":"tool","target":"huge","error":"` + strings.Repeat("x", 5<<20) + "\"}\n{broken\n"
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	account := func() snowflake.ID { return me }
	open := func() *auditLog {
		log, err := openAudit(path, account, func(audit.Entry) {})
		if err != nil {
			t.Fatal(err)
		}
		return log
	}
	log := open()
	action, err := json.Marshal(map[string]any{"action": map[string]string{"base64": strings.Repeat("A", 5<<20)}})
	if err != nil {
		t.Fatal(err)
	}
	log.Log(t.Context(), audit.Entry{Kind: audit.KindApproval, Subject: accountPrefix(me), Target: "send_message", Arguments: action})
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	log = open()
	defer log.Close()
	entries := log.Recent(10, "")
	if len(entries) != 1 || entries[0].Target != "send_message" || len(entries[0].Arguments) > 2*auditMaxArguments {
		t.Fatalf("%d entries after reopening", len(entries))
	}
}

func TestSendingFilesAndPolls(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{general: {Write: Allow}}}))
	args := map[string]any{"channel_id": "111", "files": []any{map[string]any{"name": "a.txt", "text": "hi"}}, "silent": true,
		"poll": map[string]any{"question": "Lunch?", "answers": []string{"yes"}}}
	if out, failed := callTool(t, cs, "send_message", args); failed {
		t.Fatal(out)
	}
	post := h.d.sent("POST")[0]
	for _, part := range []string{`"uploaded_filename":"stored/a.txt"`, `"flags":4096`, `"poll_media":{"text":"yes"}`} {
		if !strings.Contains(string(post.Body), part) {
			t.Errorf("message lacks %s: %s", part, post.Body)
		}
	}
	for _, bad := range []map[string]any{{"channel_id": "111"}, {"channel_id": "111", "files": []any{map[string]any{"name": "../x", "text": "hi"}}}} {
		if out, failed := callTool(t, cs, "send_message", bad); !failed {
			t.Errorf("sent %v: %s", bad, out)
		}
	}
}

func TestVoiceNeedsTheCallsChannel(t *testing.T) {
	h := newHarness(t)
	at := func(ch snowflake.ID, user snowflake.ID) discord.VoiceState {
		return discord.VoiceState{ChannelID: &ch, UserID: user}
	}
	h.d.st.voice = map[snowflake.ID][]discord.VoiceState{gAlpha: {at(lobby, me), at(staff, other)}}
	var sent []clientRequest
	h.onEmit(func(ev sdktest.Emitted) {
		var r clientRequest
		if ev.Event != "client" || json.Unmarshal(ev.Payload, &r) != nil {
			return
		}
		sent = append(sent, r)
		if err := h.running.Call(t.Context(), "client.done", clientResult{ID: r.ID}, nil); err != nil {
			t.Error(err)
		}
	})
	reader := h.token(Policy{Channels: map[snowflake.ID]Rule{general: {Write: Allow}}})
	out, failed := callTool(t, h.session(reader), "list_voice", map[string]any{"guild_id": "100"})
	if failed || !strings.Contains(out, `"channel_id":"113"`) || strings.Contains(out, `"112"`) {
		t.Fatalf("list_voice: %s", out)
	}
	h.expect(reader, "leave_voice", map[string]any{}, "no write access")
	writer := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{lobby: {Write: Allow}}}))
	if out, failed := callTool(t, writer, "set_voice", map[string]any{"mute": true}); failed {
		t.Fatalf("set_voice: %s", out)
	}
	if len(sent) != 1 || sent[0].Action != "voice" || sent[0].ChannelID != lobby.String() || !*sent[0].Mute {
		t.Fatalf("window got %+v", sent)
	}
	h.d.st.voice = nil
	h.expect(reader, "leave_voice", map[string]any{}, "in no call")
}

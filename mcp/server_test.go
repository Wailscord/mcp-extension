package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	mcpframework "github.com/myoo-ai/mcp-framework"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/sdktest"
	"github.com/Wailscord/app/sdk/snowflake"
	"github.com/Wailscord/debug-extension/debug"
)

type harness struct {
	t       *testing.T
	client  *sdktest.Client
	running *sdktest.Extension
	debug   *sdktest.Extension
	ext     *instance
	d       *fakeDiscord
	barrier chan struct{}
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	t.Parallel()
	d := &fakeDiscord{st: newFakeState(), account: me}
	h := &harness{t: t, client: sdktest.New(t, d), d: d, barrier: make(chan struct{}, 1)}
	h.start(t.TempDir())
	return h
}

const barrier = "barrier"

func (h *harness) start(dir string) {
	h.t.Helper()
	h.running = h.client.Start(sdktest.ReadManifest(h.t, "../manifest.json"), func(ctx context.Context, host *sdk.Host) (err error) {
		host.OnSettingChange(func(key string, _ any) {
			if key == barrier {
				host.Emit(barrier, nil)
			}
		})
		h.ext, err = start(ctx, host, 50*time.Millisecond)
		return err
	}, sdktest.WithDataDir(dir), sdktest.WithSetting("port", 0))
	h.onEmit(func(sdktest.Emitted) {})
}

func (h *harness) restart() {
	h.t.Helper()
	h.running.Stop()
	h.start(h.running.DataDir)
}

func (h *harness) onEmit(fn func(sdktest.Emitted)) {
	h.running.OnEmit(func(ev sdktest.Emitted) {
		if ev.Event == barrier {
			h.barrier <- struct{}{}
			return
		}
		fn(ev)
	})
}

func (h *harness) settle() {
	h.t.Helper()
	h.running.SetSetting(barrier, true)
	select {
	case <-h.barrier:
	case <-time.After(5 * time.Second):
		h.t.Fatal("the extension does not handle its events")
	}
}

func (h *harness) publish(topic string) {
	h.t.Helper()
	h.client.Publish(topic, struct{}{})
	h.settle()
}

func (h *harness) setDiscord(d sdk.Discord) {
	if d == nil {
		d = &fakeDiscord{st: &fakeState{}}
	}
	h.client.Discord = d
}

var debugManifest = sync.OnceValues(func() (string, error) {
	dir, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/Wailscord/debug-extension").Output()
	return filepath.Join(strings.TrimSpace(string(dir)), "manifest.json"), err
})

func (h *harness) startDebug() {
	h.t.Helper()
	file, err := debugManifest()
	if err != nil {
		h.t.Fatal(err)
	}
	h.debug = h.client.Start(sdktest.ReadManifest(h.t, file), debug.Start)
	h.settle()
}

func (h *harness) stopDebug() {
	h.t.Helper()
	h.debug.Stop()
	h.settle()
}

func (h *harness) call(method string, args any) {
	h.t.Helper()
	rpc[json.RawMessage](h, method, args)
}

func rpc[T any](h *harness, method string, args any) T {
	h.t.Helper()
	var out T
	if err := h.running.Call(h.t.Context(), method, args, &out); err != nil {
		h.t.Fatalf("%s: %v", method, err)
	}
	return out
}

func (h *harness) token(p Policy) string {
	h.t.Helper()
	return rpc[struct{ Secret string }](h, "tokens.create", map[string]any{"name": "agent", "policy": withDebug(p)}).Secret
}

func (h *harness) url() string {
	h.t.Helper()
	s := h.ext.status()
	if !s.Running {
		h.t.Fatalf("server is not running: %s", s.Error)
	}
	return s.URL
}

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func (h *harness) session(secret string) *mcp.ClientSession {
	h.t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := c.Connect(h.t.Context(), &mcp.StreamableClientTransport{Endpoint: h.url(), HTTPClient: &http.Client{Transport: bearer{secret}}}, nil)
	if err != nil {
		h.t.Fatalf("connect: %v", err)
	}
	h.t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func callTool(t *testing.T, cs *mcp.ClientSession, name string, args any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n"), res.IsError
}

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func postTools(t *testing.T, url, token string) int {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), "POST", url, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return res.StatusCode
}

func TestBrowserOrigin(t *testing.T) {
	handler := guardOrigin(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, tc := range []struct {
		origins []string
		want    int
	}{
		{nil, http.StatusNoContent},
		{[]string{"http://127.0.0.1:9245"}, http.StatusNoContent},
		{[]string{"http://[::1]"}, http.StatusNoContent},
		{[]string{"https://localhost"}, http.StatusNoContent},
		{[]string{"https://example.org"}, http.StatusForbidden},
		{[]string{"http://[invalid"}, http.StatusForbidden},
		{[]string{"null"}, http.StatusForbidden},
		{[]string{"https://localhost", "https://example.org"}, http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
		for _, origin := range tc.origins {
			req.Header.Add("Origin", origin)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Errorf("origins %q returned %d, want %d", tc.origins, w.Code, tc.want)
		}
	}
}

func TestRetiredServerRejectsTokensAfterRestart(t *testing.T) {
	h := newHarness(t)
	first := h.token(Policy{})
	old := httptest.NewServer(h.ext.tools.Load())
	defer old.Close()
	if postTools(t, old.URL+path, first) != http.StatusOK {
		t.Fatal("initial server rejected its token")
	}
	h.restart()
	for _, secret := range []string{first, h.token(Policy{})} {
		if postTools(t, old.URL+path, secret) != http.StatusUnauthorized {
			t.Fatal("retired server authenticated a token after restart")
		}
		if postTools(t, h.url(), secret) != http.StatusOK {
			t.Fatal("current server rejected a token after restart")
		}
	}
}

func TestTokenAuth(t *testing.T) {
	h := newHarness(t)
	secret := h.token(Policy{})
	if !strings.HasPrefix(secret, tokenPrefix) {
		t.Errorf("secret %q lacks prefix %q", secret, tokenPrefix)
	}
	stored, err := openTokens(filepath.Join(h.ext.h.DataDir(), "tokens.json"), h.ext.h)
	if err != nil {
		t.Fatal(err)
	}
	list := stored.list()
	if len(list) != 1 {
		t.Fatalf("stored tokens = %d; want 1", len(list))
	}
	if b, _ := json.Marshal(stored.tokens); strings.Contains(string(b), secret) {
		t.Error("the token file contains the secret")
	}
	if _, ok, _, _ := stored.lookup(mcpframework.HashToken(secret), time.Now()); !ok {
		t.Error("lookup by hash failed")
	}

	url := h.url()
	post := func(token string) int { return postTools(t, url, token) }
	if got := post(""); got != http.StatusUnauthorized {
		t.Errorf("no token: status %d; want 401", got)
	}
	if got := post(tokenPrefix + "wrong"); got != http.StatusUnauthorized {
		t.Errorf("wrong token: status %d; want 401", got)
	}
	if got := post(secret); got != http.StatusOK {
		t.Errorf("valid token: status %d; want 200", got)
	}
	h.call("tokens.revoke", map[string]string{"id": list[0].ID})
	if got := post(secret); got != http.StatusUnauthorized {
		t.Errorf("revoked token: status %d; want 401", got)
	}
}

func TestToolsFilteredByPolicy(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{}))
	names := toolNames(t, cs)
	for _, hidden := range []string{"send_message", "delete_message", "join_thread", "leave_thread", "add_thread_member", "remove_thread_member", "update_settings", "list_relationships", "debug_inspect_resource"} {
		if slices.Contains(names, hidden) {
			t.Errorf("default token lists %s", hidden)
		}
	}
	for _, shown := range []string{"whoami", "read_messages", "get_settings", "list_dms"} {
		if !slices.Contains(names, shown) {
			t.Errorf("default token lacks %s", shown)
		}
	}

	out, _ := callTool(t, cs, "list_dms", map[string]any{})
	if !strings.Contains(out, dmBot.String()) || strings.Contains(out, dmHuman.String()) || strings.Contains(out, `"`+groupDM.String()+`"`) {
		t.Errorf("list_dms = %s; want only the bot DM", out)
	}
	out, _ = callTool(t, cs, "list_channels", map[string]any{"guild_id": gAlpha.String()})
	if !strings.Contains(out, `"general"`) || strings.Contains(out, "staff") || strings.Contains(out, "priv-thread") {
		t.Errorf("list_channels = %s; want public channels only", out)
	}
	for _, ch := range []snowflake.ID{staff, dmHuman, groupDM, 999} {
		out, isErr := callTool(t, cs, "read_messages", map[string]any{"channel_id": ch.String()})
		if !isErr || out != "channel not found" {
			t.Errorf("read_messages(%v) = %q, error %v; want channel not found", ch, out, isErr)
		}
	}
	out, isErr := callTool(t, cs, "read_messages", map[string]any{"channel_id": general.String(), "limit": 2})
	if isErr || !strings.Contains(out, "hello 2") {
		t.Errorf("read_messages(general) = %s", out)
	}
	out, _ = callTool(t, cs, "get_settings", map[string]any{})
	if strings.Contains(out, `"112"`) || !strings.Contains(out, `"111"`) {
		t.Errorf("get_settings leaks the private channel: %s", out)
	}
	if len(h.d.sent("POST")) != 0 {
		t.Error("a read-only token sent a POST")
	}
}

func TestDeviceSettingsPrivacy(t *testing.T) {
	h := newHarness(t)
	secret := h.token(Policy{})
	cs := h.session(secret)
	h.call("device.publish", map[string]any{
		"zoom": 125, "messageGroupSpacing": 0, "spellcheck": false, "roleStyle": "dot", "officialMessageStyle": "no_text_color",
		"highContrastMode": true, "syncForcedColors": true, "switchIconsEnabled": true, "displayNameStylesEnabled": true,
		"systemForcedColors":            "active",
		"syncProfileThemeWithUserTheme": true,
		"expressionPickerFormat":        "flexible", "condensePickerWhenNarrow": true, "appsButtonEnabled": true,
		"emojiButtonEnabled": true, "gifButtonEnabled": false, "stickerButtonEnabled": true,
		"learnedWords": []string{"sensitive"}, "deviceId": "sensitive", "token": "sensitive",
	})
	h.reject("device.publish", map[string]any{"roleStyle": "hidden", "officialMessageStyle": "hidden", "expressionPickerFormat": "flexible", "theme": "sensitive"})
	h.reject("device.publish", map[string]any{"roleStyle": "sensitive", "officialMessageStyle": "default", "expressionPickerFormat": "flexible"})
	h.reject("device.publish", map[string]any{"roleStyle": "hidden", "officialMessageStyle": "default", "expressionPickerFormat": "sensitive"})
	h.reject("device.publish", map[string]any{"roleStyle": "hidden", "officialMessageStyle": "sensitive", "expressionPickerFormat": "flexible"})
	out, failed := callTool(t, cs, "get_settings", noInput{})
	if failed {
		t.Fatal(out)
	}
	params := &mcp.ReadResourceParams{URI: "discord://settings"}
	res, err := cs.ReadResource(t.Context(), params)
	if err != nil || len(res.Contents) != 1 {
		t.Fatalf("read settings: %v, %v", res, err)
	}
	for _, text := range []string{out, res.Contents[0].Text} {
		var reply struct {
			Device map[string]any `json:"device_settings"`
		}
		if err := json.Unmarshal([]byte(text), &reply); err != nil {
			t.Fatal(err)
		}
		d := reply.Device
		if d["highContrastMode"] != true || d["syncForcedColors"] != true || d["switchIconsEnabled"] != true || d["systemForcedColors"] != nil {
			t.Errorf("unexpected contrast preferences: %v", d)
		}
		if d["zoom"] != 125.0 || d["messageGroupSpacing"] != 0.0 || d["spellcheck"] != false || d["roleStyle"] != "dot" ||
			d["syncProfileThemeWithUserTheme"] != true || d["officialMessageStyle"] != "no_text_color" || d["displayNameStylesEnabled"] != true {
			t.Errorf("missing device preferences: %v", d)
		}
		if d["expressionPickerFormat"] != "flexible" || d["condensePickerWhenNarrow"] != true || d["appsButtonEnabled"] != true ||
			d["emojiButtonEnabled"] != true || d["gifButtonEnabled"] != false || d["stickerButtonEnabled"] != true {
			t.Errorf("missing chat bar preferences: %v", d)
		}
		if strings.Contains(text, "sensitive") {
			t.Errorf("private device data: %s", text)
		}
	}
	denied := Policy{Classes: map[Class]Rule{ClassSettings: {Read: Deny}}}
	id := rpc[[]TokenInfo](h, "tokens.list", nil)[0].ID
	h.call("tokens.update", updateArgs{ID: id, Policy: &denied})
	if slices.Contains(toolNames(t, cs), "get_settings") {
		t.Error("settings tool visible after access revoked")
	}
	if got, err := cs.ReadResource(t.Context(), params); err == nil {
		t.Errorf("settings after access revoked: %v", got)
	}
}

func TestDeviceSettingsAreReadOnly(t *testing.T) {
	h := newHarness(t)
	secret := h.token(Policy{Classes: map[Class]Rule{ClassSettings: {Write: Allow}}})
	cs := h.session(secret)
	h.call("device.publish", map[string]any{"roleStyle": "dot", "officialMessageStyle": "default", "expressionPickerFormat": "condensed", "zoom": 125})
	h.call("device.publish", map[string]any{"roleStyle": "hidden", "officialMessageStyle": "no_gradient", "expressionPickerFormat": "hidden", "zoom": 175})
	args := map[string]any{"device_settings": map[string]int{"zoom": 50}, "user_settings": map[string]any{"appearance": map[string]string{"theme": "LIGHT"}}}
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "update_settings", Arguments: args})
	if err == nil && !res.IsError || len(h.d.sent("PATCH")) != 0 {
		t.Fatalf("device write accepted: %v, %v", res, err)
	}
	out, failed := callTool(t, cs, "get_settings", noInput{})
	var reply struct {
		Device deviceSettings `json:"device_settings"`
	}
	if err := json.Unmarshal([]byte(out), &reply); err != nil || failed || reply.Device.Zoom != 175 {
		t.Fatalf("expected latest desktop zoom: %s, %v", out, err)
	}
	h.setDiscord(alternateAccount())
	if got, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://settings"}); err == nil {
		t.Fatalf("previous account read settings: %v", got)
	}
	h.setDiscord(h.d)
	h.restart()
	if out, failed := callTool(t, h.session(secret), "get_settings", noInput{}); failed || strings.Contains(out, "device_settings") {
		t.Fatalf("expected no device snapshot until UI reconnects: %s", out)
	}
}

func TestExplicitGrantsFromCreation(t *testing.T) {
	h := newHarness(t)
	p := Policy{DenyByDefault: true, Channels: map[snowflake.ID]Rule{dmHuman: {Read: Allow, Write: Allow}}}
	cs := h.session(h.token(p))
	if slices.Contains(toolNames(t, cs), "get_settings") {
		t.Fatal("DM-only token exposes settings")
	}
	if out, failed := callTool(t, cs, "list_servers", noInput{}); failed || strings.Contains(out, "Alpha") || strings.Contains(out, "Beta") {
		t.Fatalf("DM-only servers: %s", out)
	}
	if out, failed := callTool(t, cs, "list_dms", noInput{}); failed || !strings.Contains(out, dmHuman.String()) || strings.Contains(out, dmBot.String()) {
		t.Fatalf("expected just the human DM: %s", out)
	}
	if out, failed := callTool(t, cs, "send_message", sendIn{ChannelID: dmHuman.String(), Content: "hi"}); failed {
		t.Fatalf("allowed DM: %s", out)
	}
	for _, id := range []snowflake.ID{general, dmBot, groupDM} {
		if out, failed := callTool(t, cs, "send_message", sendIn{ChannelID: id.String(), Content: "hi"}); !failed || out != "channel not found" {
			t.Errorf("ungranted channel %s: %s", id, out)
		}
	}
	if len(h.d.sent("POST")) != 1 {
		t.Fatal("expected only the explicitly allowed DM to reach Discord")
	}

	id := rpc[[]TokenInfo](h, "tokens.list", nil)[0].ID
	p.Channels = map[snowflake.ID]Rule{general: {Read: Allow}}
	h.call("tokens.update", updateArgs{ID: id, Policy: &p})
	if out, failed := callTool(t, cs, "list_servers", noInput{}); failed || !strings.Contains(out, "Alpha") || !strings.Contains(out, `"partial"`) || strings.Contains(out, "Beta") {
		t.Fatalf("expected the channel's partial server: %s", out)
	}
	if out, failed := callTool(t, cs, "get_channel", channelIn{ChannelID: dmHuman.String()}); !failed || out != "channel not found" {
		t.Errorf("previously granted DM: %s", out)
	}
	resources, err := cs.ListResources(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(resources.Resources) != 1 || resources.Resources[0].URI != "discord://guild/"+gAlpha.String() {
		t.Fatalf("channel-only resources: %+v", resources.Resources)
	}
}

func TestServerDenyHidesServer(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Deny}}}))
	out, _ := callTool(t, cs, "list_servers", map[string]any{})
	if strings.Contains(out, "Alpha") || !strings.Contains(out, "Beta") {
		t.Errorf("list_servers = %s; want only Beta", out)
	}
	out, isErr := callTool(t, cs, "get_server", map[string]any{"guild_id": gAlpha.String()})
	if !isErr || out != "server not found" {
		t.Errorf("get_server(denied) = %q", out)
	}
	out, _ = callTool(t, cs, "get_settings", map[string]any{})
	if strings.Contains(out, `"100"`) {
		t.Errorf("get_settings names the hidden server: %s", out)
	}
}

func checkServerResources(t *testing.T, cs *mcp.ClientSession, visible bool) {
	t.Helper()
	const uri = "discord://guild/100"
	res, err := cs.ListResources(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(res.Resources, func(r *mcp.Resource) bool { return r.URI == uri }) != visible {
		t.Errorf("resources (Alpha visible=%v): %+v", visible, res.Resources)
	}
	for resource, name := range map[string]string{uri: "Alpha", "discord://channel/111": "general"} {
		got, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: resource})
		if visible {
			if err != nil || len(got.Contents) != 1 || !strings.Contains(got.Contents[0].Text, name) {
				t.Errorf("read %s: %v, %v", resource, got, err)
			}
		} else if err == nil {
			t.Errorf("read restricted %s: %v", resource, got)
		}
	}
}

func checkServerDetails(t *testing.T, cs *mcp.ClientSession, visible bool) {
	t.Helper()
	member := memberIn{GuildID: gAlpha.String(), UserID: human.String()}
	user := userIn{UserID: human.String()}
	for name, args := range map[string]any{"get_member": member, "get_user": user} {
		out, failed := callTool(t, cs, name, args)
		if visible && (failed || !strings.Contains(out, "human")) || !visible && (!failed || !strings.HasSuffix(out, "not found")) {
			t.Errorf("%s (Alpha visible=%v): %s", name, visible, out)
		}
	}
	out, failed := callTool(t, cs, "get_settings", noInput{})
	wantAlpha := 0
	if visible {
		wantAlpha = 2
	}
	if failed || strings.Count(out, `"200"`) != 2 || strings.Count(out, `"100"`) != wantAlpha || strings.Contains(out, `"111"`) != visible {
		t.Errorf("folders and notification settings (Alpha visible=%v): %s", visible, out)
	}
}

func TestServerAccessFollowsDiscord(t *testing.T) {
	grant := Rule{Read: Allow, Write: Allow}
	for _, tc := range []struct {
		name   string
		policy Policy
	}{
		{"default", Policy{}},
		{"server", Policy{
			Classes: map[Class]Rule{ClassSettings: grant},
			Guilds:  map[snowflake.ID]Rule{gAlpha: grant},
		}},
		{"channel only", Policy{
			DenyByDefault: true,
			Channels:      map[snowflake.ID]Rule{general: grant},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			cs := h.session(h.token(tc.policy))
			guild := guildIn{GuildID: gAlpha.String()}
			send := sendIn{ChannelID: general.String(), Content: "hi"}
			mute := settingsIn{GuildID: guild.GuildID, GuildSettings: map[string]any{"muted": true}}
			folders := settingsIn{UserSettings: map[string]any{"guildFolders": map[string]any{"guildPositions": []string{"200"}}}}

			checkVisible := func(visible bool) {
				t.Helper()
				out, failed := callTool(t, cs, "list_servers", noInput{})
				if failed || strings.Contains(out, "Alpha") != visible || strings.Contains(out, "Beta") == tc.policy.DenyByDefault {
					t.Errorf("list_servers (Alpha visible=%v): %s", visible, out)
				}
				checkServerResources(t, cs, visible)
				if !tc.policy.DenyByDefault {
					checkServerDetails(t, cs, visible)
				}
			}

			checkVisible(true)
			h.d.st.unavailable = gAlpha
			checkVisible(false)
			deny := func(name string, args any, want string) {
				t.Helper()
				if out, failed := callTool(t, cs, name, args); !failed || !strings.Contains(out, want) {
					t.Errorf("%s = %q, error %v; want %q", name, out, failed, want)
				}
			}
			deny("get_server", guild, "server not found")
			deny("list_channels", guild, "server not found")
			deny("list_members", listMembersIn{GuildID: guild.GuildID, Query: "hu"}, "server not found")
			deny("get_member", memberIn{GuildID: guild.GuildID, UserID: other.String()}, "server not found")
			deny("get_user", userIn{UserID: me.String(), GuildID: guild.GuildID, Profile: true}, "server not found")
			deny("read_messages", readMessagesIn{ChannelID: general.String()}, "channel not found")
			if tc.policy.grants(writeOf) || tc.policy.ClassAccess(ClassSettings).Writable() {
				deny("send_message", send, "channel not found")
			}
			if tc.policy.Classes[ClassSettings].Write == Allow {
				deny("update_settings", mute, "server not found")
				deny("update_settings", folders, "every server")
			}
			for _, method := range []string{"GET", "POST", "PATCH"} {
				if got := h.d.sent(method); len(got) != 0 {
					t.Errorf("sent requests for a restricted server: %+v", got)
				}
			}

			h.d.st.unavailable = 0
			checkVisible(true)
			if tc.policy.grants(writeOf) || tc.policy.ClassAccess(ClassSettings).Writable() {
				if out, failed := callTool(t, cs, "send_message", send); failed || len(h.d.sent("POST")) != 1 {
					t.Errorf("send after recovery: %s", out)
				}
			}
		})
	}
}

func TestWriteActionSelection(t *testing.T) {
	h := newHarness(t)
	policy := Policy{Channels: map[snowflake.ID]Rule{general: {Write: Allow}, lobby: {Write: Ask}},
		Classes: map[Class]Rule{ClassSettings: {Write: Allow}}, Actions: only("add_reaction")}
	secret := h.token(policy)
	id := rpc[[]TokenInfo](h, "tokens.list", nil)[0].ID
	cs := h.session(secret)
	check := func(want ...string) {
		t.Helper()
		names := toolNames(t, cs)
		if !slices.Contains(names, "read_messages") || !slices.Contains(names, "get_settings") {
			t.Fatalf("lost read access: %v", names)
		}
		for _, name := range h.ext.actionNames(needsWrite, needs(ClassSettings)) {
			if slices.Contains(names, name) != slices.Contains(want, name) {
				t.Fatalf("write selection %v: got %v", want, names)
			}
		}
	}
	check("add_reaction")
	for name, args := range map[string]any{
		"send_message":    sendIn{ChannelID: general.String(), Content: "not allowed"},
		"delete_message":  messageIn{ChannelID: general.String(), MessageID: "42"},
		"update_settings": map[string]any{"user_settings": map[string]any{"appearance": map[string]any{"theme": "LIGHT"}}},
	} {
		res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err == nil && !res.IsError {
			t.Fatalf("unlisted action %s succeeded", name)
		}
	}
	if len(h.d.sent("POST"))+len(h.d.sent("DELETE"))+len(h.d.sent("PATCH")) != 0 {
		t.Fatal("an unlisted action reached Discord")
	}
	react := reactionIn{ChannelID: general.String(), MessageID: "42", Emoji: "party:101"}
	if out, failed := callTool(t, cs, "add_reaction", react); failed || len(h.d.sent("PUT")) != 1 {
		t.Fatalf("selected reaction: %s", out)
	}
	react.ChannelID = betaChat.String()
	if out, failed := callTool(t, cs, "add_reaction", react); !failed || !strings.Contains(out, "no write access") {
		t.Fatalf("action selection granted access to another room: %s", out)
	}
	react.ChannelID = lobby.String()
	if out, failed := callTool(t, cs, "add_reaction", react); !failed || !strings.Contains(out, "approval") || len(h.d.sent("PUT")) != 1 {
		t.Fatalf("reaction skipped approval: %s", out)
	}
	for _, name := range []string{"@write", "send_message,delete_message", "read_messages", "everything"} {
		h.reject("tokens.update", updateArgs{ID: id, Policy: &Policy{Actions: only(name)}})
	}
	check("add_reaction")
	policy.Actions = only("delete_message", "update_settings")
	h.call("tokens.update", updateArgs{ID: id, Policy: &policy})
	check("delete_message", "update_settings")
	policy.Actions = only("update_settings")
	h.call("tokens.update", updateArgs{ID: id, Policy: &policy})
	check("update_settings")
	preview := rpc[map[string]Decision](h, "policy.preview", previewArgs{Policy: policy, Targets: []PreviewTarget{{Kind: "channel", ID: general}}})
	if d := preview["channel:111"]; !d.Read || d.Write != Deny || d.WriteFrom != LevelActions || !preview["class:settings"].Writable() {
		t.Fatalf("settings-only selection: %+v", preview)
	}
	policy.Actions = only()
	h.call("tokens.update", updateArgs{ID: id, Policy: &policy})
	check()
	h.restart()
	cs = h.session(secret)
	check()
	policy.Actions = nil
	h.call("tokens.update", updateArgs{ID: id, Policy: &policy})
	check(h.ext.actionNames(needsWrite, needs(ClassSettings))...)
	cs = h.session(h.token(Policy{Actions: only("send_message", "update_settings")}))
	check()
	cs = h.session(h.token(Policy{Classes: policy.Classes}))
	check("update_extension", "update_settings")
}

func TestWriteAllowedAndAsk(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{general: {Write: Allow}, lobby: {Write: Ask}}}))
	if !slices.Contains(toolNames(t, cs), "send_message") {
		t.Fatal("writing token lacks send_message")
	}
	if out, isErr := callTool(t, cs, "send_message", map[string]any{"channel_id": general.String(), "content": "hi"}); isErr {
		t.Fatalf("send_message(general) = %s", out)
	}
	if out, isErr := callTool(t, cs, "send_message", map[string]any{"channel_id": betaChat.String(), "content": "hi"}); !isErr || !strings.Contains(out, "no write access") {
		t.Errorf("send_message(beta) = %q; want refusal", out)
	}
	if out, isErr := callTool(t, cs, "send_message", map[string]any{"channel_id": staff.String(), "content": "hi"}); !isErr || out != "channel not found" {
		t.Errorf("send_message(staff) = %q; want not found", out)
	}
	if n := len(h.d.sent("POST")); n != 1 {
		t.Fatalf("POST requests = %d; want 1", n)
	}

	args := map[string]any{"channel_id": lobby.String(), "content": "please"}
	out, isErr := callTool(t, cs, "send_message", args)
	if !isErr || !strings.Contains(out, "approval") {
		t.Fatalf("send_message(ask) = %q; want pending", out)
	}
	pending := h.ext.broker.Pending("")
	if len(pending) != 1 || pending[0].Tool != "send_message" {
		t.Fatalf("pending = %+v", pending)
	}
	h.call("approvals.decide", map[string]any{"id": pending[0].ID, "approve": true})
	if out, isErr := callTool(t, cs, "send_message", args); isErr {
		t.Fatalf("send_message after approval = %s", out)
	}
	if n := len(h.d.sent("POST")); n != 2 {
		t.Errorf("POST requests = %d; want 2", n)
	}
}

func TestDebugToolFollowsService(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{}))
	const id snowflake.ID = 175928847299117063
	h.d.st.lookups[lookupKey(sdk.EntityMessage, general, id)] = raw(map[string]any{
		"id": id, "channel_id": general, "content": "created", "timestamp": "2020-01-01T00:00:00Z",
	})
	checkDate := func(enabled bool) {
		t.Helper()
		out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: general.String(), MessageID: id.String()})
		var got struct {
			ID    snowflake.ID      `json:"id"`
			Debug map[string]string `json:"debug"`
		}
		if failed || json.Unmarshal([]byte(out), &got) != nil || got.ID != id {
			t.Fatalf("get_message: %s", out)
		}
		if enabled && got.Debug["created"] != "2016-04-30T11:18:25.796Z" || !enabled && got.Debug != nil {
			t.Errorf("message with debug enabled=%t: %s", enabled, out)
		}
	}
	checkDate(false)
	if slices.Contains(toolNames(t, cs), "debug_inspect_resource") {
		t.Fatal("inspect_resource listed without debug")
	}
	h.startDebug()
	checkDate(true)
	if !slices.Contains(toolNames(t, cs), "debug_inspect_resource") {
		t.Fatal("inspect_resource missing with debug running")
	}
	out, isErr := callTool(t, cs, "debug_inspect_resource", map[string]any{"kind": "channel", "ids": []string{general.String()}})
	if isErr || !strings.Contains(out, `"primary"`) || !strings.Contains(out, `"timestamp"`) || !strings.Contains(out, `"general"`) {
		t.Errorf("inspect_resource(general) = %s", out)
	}
	if out, isErr := callTool(t, cs, "debug_inspect_resource", map[string]any{"kind": "channel", "ids": []string{staff.String()}}); !isErr || out != "channel not found" {
		t.Errorf("inspect_resource(staff) = %q; want not found", out)
	}
	library := inspectIn{Kind: "library", IDs: []string{id.String(), id.String(), "20"}}
	if result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "debug_inspect_resource", Arguments: library}); err == nil && !result.IsError {
		t.Fatal("MCP inspected a private Library entry")
	}
	out, _ = callTool(t, cs, "get_user", map[string]any{"user_id": human.String()})
	if !strings.Contains(out, `"debug"`) {
		t.Errorf("get_user with debug lacks the debug field: %s", out)
	}
	h.stopDebug()
	checkDate(false)
	if slices.Contains(toolNames(t, cs), "debug_inspect_resource") {
		t.Error("inspect_resource still listed after debug stopped")
	}
}

func TestDebugAccessPerToken(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	policy := Policy{Extensions: noDebug, Channels: map[snowflake.ID]Rule{general: {Write: Ask}}, Actions: only("add_reaction")}
	secret := h.token(policy)
	id := rpc[[]TokenInfo](h, "tokens.list", nil)[0].ID
	limited, other := h.session(secret), h.session(h.token(Policy{}))
	inspect := inspectIn{Kind: "channel", IDs: []string{general.String()}}
	check := func(cs *mcp.ClientSession, enabled bool) {
		t.Helper()
		names := toolNames(t, cs)
		if slices.Contains(names, "debug_inspect_resource") != enabled || !slices.Contains(names, "read_messages") {
			t.Fatalf("tools with Debug %t: %v", enabled, names)
		}
		out, failed := callTool(t, cs, "whoami", noInput{})
		var who struct {
			Debug *bool `json:"debug"`
			User  user  `json:"user"`
		}
		if failed || json.Unmarshal([]byte(out), &who) != nil || who.Debug == nil || *who.Debug != enabled || (who.User.Debug != nil) != enabled {
			t.Fatalf("whoami with Debug %t: %s", enabled, out)
		}
		res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/111/messages"})
		if err != nil || len(res.Contents) != 1 {
			t.Fatalf("readable history: %v", err)
		}
		if text := res.Contents[0].Text; !strings.Contains(text, "hello 2") || strings.Contains(text, `"debug"`) != enabled {
			t.Fatalf("message projection with Debug %t: %s", enabled, text)
		}
		result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "debug_inspect_resource", Arguments: inspect})
		if (err == nil && !result.IsError) != enabled {
			t.Fatalf("inspection with Debug %t: %v, %v", enabled, result, err)
		}
		if _, failed := callTool(t, cs, "get_channel", channelIn{ChannelID: staff.String()}); !failed {
			t.Fatal("Debug choice granted a private channel")
		}
	}
	check(limited, false)
	check(other, true)
	h.restart()
	limited = h.session(secret)
	check(limited, false)
	for _, enabled := range []bool{true, false} {
		policy.Extensions = noDebug
		if enabled {
			policy.Extensions = withDebug(Policy{}).Extensions
		}
		h.call("tokens.update", updateArgs{ID: id, Policy: &policy})
		check(limited, enabled)
		names := toolNames(t, limited)
		if !slices.Contains(names, "add_reaction") || slices.Contains(names, "send_message") {
			t.Fatal("Debug choice changed the write action selection")
		}
	}
}

func TestPreview(t *testing.T) {
	h := newHarness(t)
	p := Policy{Channels: map[snowflake.ID]Rule{catA: {Read: Allow, Write: Ask}}}
	out := rpc[map[string]Decision](h, "policy.preview", map[string]any{"policy": p, "targets": []map[string]string{
		{"kind": "channel", "id": staff.String()}, {"kind": "guild", "id": gAlpha.String()},
	}})
	if d := out["channel:112"]; !d.Read || d.Write != Ask || d.ReadFrom != LevelCategory {
		t.Errorf("preview staff = %+v", d)
	}
	if d := out["guild:100"]; !d.Read {
		t.Errorf("preview guild = %+v", d)
	}
	if _, ok := out["class:settings"]; !ok {
		t.Error("preview lacks classes")
	}
	h.d.st.unavailable = gAlpha
	p.Guilds = map[snowflake.ID]Rule{gAlpha: {Read: Allow, Write: Allow}}
	out = rpc[map[string]Decision](h, "policy.preview", map[string]any{"policy": p, "targets": []map[string]string{
		{"kind": "channel", "id": staff.String()}, {"kind": "guild", "id": gAlpha.String()}, {"kind": "guild", "id": "999"},
	}})
	for _, key := range []string{"guild:100", "channel:112", "guild:999"} {
		if d := out[key]; d.Read || d.Write != Deny || d.ReadFrom != LevelDiscord || d.WriteFrom != LevelDiscord {
			t.Errorf("preview %s while unavailable = %+v", key, d)
		}
	}
}

package mcp

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/sdktest"
	"github.com/Wailscord/app/sdk/snowflake"
)

func TestManifest(t *testing.T) {
	m := sdktest.ReadManifest(t, "../manifest.json")
	if d, ok := m.Dependency(debugID); m.ID != "mcp" || m.Supports(sdk.Android) || !ok || !d.Optional {
		t.Errorf("manifest = %+v", m)
	}
	for _, s := range m.Settings {
		if s.Key == "port" && s.Default != float64(defaultPort) {
			t.Errorf("default port = %v, want %d", s.Default, defaultPort)
		}
	}
}

func TestExtensionsNeedAGrant(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	connect := func(p Policy) *mcp.ClientSession {
		return h.session(rpc[struct{ Secret string }](h, "tokens.create", map[string]any{"name": "agent", "policy": p}).Secret)
	}
	cs := connect(Policy{})
	if names := toolNames(t, cs); slices.Contains(names, "debug_inspect_resource") || !slices.Contains(names, "read_messages") {
		t.Fatalf("tools without a grant: %v", names)
	}
	if text := cs.InitializeResult().Instructions; !strings.Contains(text, "debug") || !strings.Contains(text, grantPlace) {
		t.Errorf("instructions do not say how to allow Debug: %s", text)
	}
	if out, failed := callTool(t, cs, "get_message", messageIn{ChannelID: general.String(), MessageID: "1010000000000000000"}); !failed && strings.Contains(out, `"debug"`) {
		t.Errorf("creation time without a grant: %s", out)
	}
	for name, p := range map[string]Policy{"granted": withDebug(Policy{}), "denied": {Extensions: noDebug}} {
		if text := connect(p).InitializeResult().Instructions; strings.Contains(text, grantPlace) {
			t.Errorf("%s: instructions ask for a decision the user already made", name)
		}
	}
	caller := &session{e: h.ext, d: h.d, tok: Token{AccountID: me}}
	if out, err := inspectResource(t.Context(), caller, inspectIn{Kind: "channel", IDs: []string{general.String()}}); err == nil || out != nil || !strings.Contains(err.Error(), grantPlace) {
		t.Errorf("refusal = %v, %v", out, err)
	}
	preview := rpc[map[string]Decision](h, "policy.preview", previewArgs{})
	if d, ok := preview["extension:debug"]; !ok || d.Read || d.ReadFrom != LevelDefault {
		t.Errorf("preview = %+v", d)
	}
}

func TestParticipationStaysHidden(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	info := h.d.st.infos[general]
	info.ParticipationDenied = true
	h.d.st.infos[general] = info
	cs := h.session(h.token(Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Allow, Write: Allow}}}))
	args := channelIn{ChannelID: general.String()}
	for tool, in := range map[string]any{
		"list_channels": guildIn{GuildID: gAlpha.String()}, "get_channel": args, "list_threads": args, "start_typing": args,
		"debug_inspect_resource": inspectIn{Kind: "channel", IDs: []string{general.String()}},
	} {
		out, failed := callTool(t, cs, tool, in)
		if failed != (tool == "start_typing") || strings.Contains(strings.ToLower(out), "participation") {
			t.Errorf("%s = %s", tool, out)
		}
	}
	res, err := cs.ReadResource(t.Context(), &mcp.ReadResourceParams{URI: "discord://channel/111"})
	if err != nil || len(res.Contents) != 1 || strings.Contains(strings.ToLower(res.Contents[0].Text), "participation") {
		t.Errorf("resource = %v, %v", res, err)
	}
}

func TestAnswersKeepTheirCharacters(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	h.setDiscord(profileDiscord{fakeDiscord: h.d, response: json.RawMessage(`{"content":"<@1> & more"}`)})
	cs := h.session(h.token(Policy{Classes: map[Class]Rule{ClassAPI: {Read: Allow}}}))
	for tool, tc := range map[string]struct {
		args any
		want string
	}{
		"read_api":               {apiIn{Path: "/users/@me/notes/2"}, "<@1> & more"},
		"debug_inspect_resource": {inspectIn{Kind: "channel", IDs: []string{general.String()}}, "<#111>"},
	} {
		if out, failed := callTool(t, cs, tool, tc.args); failed || !strings.Contains(out, tc.want) {
			t.Errorf("%s = %s, want %s", tool, out, tc.want)
		}
	}
}

func TestDiscordAccessOverridesTokens(t *testing.T) {
	st := newFakeState()
	grant := Rule{Read: Allow, Write: Allow, Manage: Allow}
	granted := Policy{Guilds: map[snowflake.ID]Rule{gAlpha: grant}, Channels: map[snowflake.ID]Rule{dmBot: grant, thPub: {Write: Ask}}}
	change := func(id snowflake.ID, fn func(*sdk.ChannelInfo)) {
		info := st.infos[id]
		fn(&info)
		st.infos[id] = info
	}
	check := func(what string, p Policy, id snowflake.ID, read bool, write Mode, from Level) {
		t.Helper()
		if d, ok := p.ChannelAccess(live{st}, id); !ok || d.Read != read || d.Write != write || d.WriteFrom != from {
			t.Errorf("%s: channel %s = %+v", what, id, d)
		}
	}
	check("open", granted, general, true, Allow, LevelServer)
	check("open", granted, thPub, true, Ask, LevelThread)

	change(general, func(c *sdk.ChannelInfo) { c.ParticipationDenied = true })
	check("no participation", granted, general, true, Deny, LevelDiscord)
	check("no participation", granted, thPub, true, Deny, LevelDiscord)
	check("no participation", granted, lobby, true, Allow, LevelServer)
	check("no participation", granted, dmBot, true, Allow, LevelChannel)

	change(general, func(c *sdk.ChannelInfo) { c.ParticipationDenied, c.ViewDenied = false, true })
	for _, p := range []Policy{{}, granted} {
		check("hidden", p, general, false, Deny, LevelDiscord)
		check("hidden", p, thPub, false, Deny, LevelDiscord)
	}

	st.unavailable = gAlpha
	for _, p := range []Policy{{}, {DenyByDefault: true, Guilds: map[snowflake.ID]Rule{gAlpha: grant}}} {
		if d := p.GuildAccess(live{st}, gAlpha); d.Read || d.Writable() || d.ReadFrom != LevelDiscord {
			t.Errorf("unavailable server = %+v", d)
		}
	}
}

func TestDenyByDefaultNeedsExplicitGrants(t *testing.T) {
	st := newFakeState()
	app := st.infos[lobby]
	app.Type, app.ApplicationID = discord.ChannelGuildApp, 700
	st.infos[lobby] = app
	p := Policy{
		DenyByDefault: true,
		Guilds:        map[snowflake.ID]Rule{gAlpha: {Read: Allow, Write: Ask}},
		Channels:      map[snowflake.ID]Rule{general: {Write: Deny}, dmHuman: {Read: Allow, Write: Allow}},
	}
	for id, want := range map[snowflake.ID]struct {
		read  bool
		write Mode
	}{general: {true, Deny}, staff: {true, Ask}, lobby: {true, Ask}, dmHuman: {true, Allow}, dmBot: {false, Deny}, groupDM: {false, Deny}, betaChat: {false, Deny}} {
		if d, ok := p.ChannelAccess(live{st}, id); !ok || d.Read != want.read || d.Write != want.write {
			t.Errorf("channel %s = %+v, want %+v", id, d, want)
		}
	}
	if p.GuildAccess(live{st}, gBeta).Read || p.ClassAccess(ClassSettings).Read {
		t.Error("a new server or the settings are open without a grant")
	}
	if d, ok := (Policy{}).ChannelAccess(live{st}, lobby); !ok || !d.Read || d.Write != Deny {
		t.Errorf("app channel by default = %+v", d)
	}
}

func TestListsReadAServerOnce(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{Guilds: map[snowflake.ID]Rule{gAlpha: {Read: Allow, Write: Allow}}}))
	for tool, args := range map[string]any{
		"list_channels": guildIn{GuildID: gAlpha.String()}, "list_threads": channelIn{ChannelID: general.String()},
		"search_messages": searchIn{GuildID: gAlpha.String(), Content: "x"},
	} {
		h.d.st.guildReads = 0
		if out, failed := callTool(t, cs, tool, args); failed {
			t.Errorf("%s: %s", tool, out)
		}
		if h.d.st.guildReads > 4 {
			t.Errorf("%s read the server %d times", tool, h.d.st.guildReads)
		}
	}
}

func TestAddressChangeRestartsTheServer(t *testing.T) {
	h := newHarness(t)
	secret := h.token(Policy{})
	h.running.SetSetting("bind", "192.0.2.1")
	deadline := time.Now().Add(5 * time.Second)
	for h.ext.status().Error == "" && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s := h.ext.status(); s.Running || !strings.Contains(s.Error, "loopback") {
		t.Fatalf("status on another address = %+v", s)
	}
	h.running.SetSetting("bind", "127.0.0.1")
	for !h.ext.status().Running && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	url := h.url()
	if got := postTools(t, url, secret); got != http.StatusOK {
		t.Fatalf("status after the change: %d", got)
	}
	h.running.Stop()
	if res, err := http.Get(url); err == nil {
		_ = res.Body.Close()
		t.Fatal("the server outlived the extension")
	}
}

func TestSavedFile(t *testing.T) {
	file := jsonFile(filepath.Join(t.TempDir(), "tokens.json"))
	got := map[string]int{"kept": 1}
	if err := file.load(&got); err != nil || got["kept"] != 1 {
		t.Fatalf("missing file: %v, %v", got, err)
	}
	for i := range 2 {
		if err := file.save(map[string]int{"n": i}); err != nil {
			t.Fatal(err)
		}
	}
	if err := file.load(&got); err != nil || got["n"] != 1 {
		t.Fatalf("saved = %v, %v", got, err)
	}
	if info, err := os.Stat(string(file)); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, %v", info.Mode(), err)
	}
	if left, err := os.ReadDir(filepath.Dir(string(file))); err != nil || len(left) != 1 {
		t.Errorf("files left behind: %v, %v", left, err)
	}
}

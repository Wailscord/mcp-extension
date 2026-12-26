package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/snowflake"
)

const gGamma snowflake.ID = 300

func publicServers(h *harness, answer string) {
	h.t.Helper()
	beta := lookupKey(sdk.EntityGuild, gBeta)
	delete(h.d.st.lookups, beta)
	open := map[string]string{"/guilds/200/members/@me": beta, "/guilds/300/members/@me": lookupKey(sdk.EntityGuild, gGamma)}
	names := map[string]string{"/guilds/200/members/@me": "Beta", "/guilds/300/members/@me": "Gamma"}
	h.setDiscord(membershipDiscord{Discord: h.d, request: func(ctx context.Context, method, path string, q url.Values, body json.RawMessage) (json.RawMessage, error) {
		if _, err := h.d.Request(ctx, method, path, q, body); err != nil {
			return nil, err
		}
		id := strings.Split(path, "/")[2]
		switch {
		case method == "PUT" && open[path] != "":
			guild := map[string]any{"id": id, "properties": map[string]any{"name": names[path]}, "joined_at": nil}
			if q.Get("lurker") == "false" {
				guild["joined_at"] = "2026-12-01T00:00:00Z"
			}
			if answer == "" || q.Get("lurker") == "false" {
				h.d.st.lookups[open[path]] = raw(guild)
			}
			return json.RawMessage(strings.ReplaceAll(`{"id":"ID"`+answer+`}`, "ID", id)), nil
		case method == "DELETE":
			gid, _ := snowflake.Parse(path[strings.LastIndex(path, "/")+1:])
			delete(h.d.st.lookups, lookupKey(sdk.EntityGuild, gid))
			return nil, nil
		}
		return raw(map[string]any{}), nil
	}})
}

func (d *fakeDiscord) calls() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, r := range d.requests {
		out = append(out, strings.TrimSuffix(fmt.Sprintf("%s %s?%s %s", r.Method, r.Path, r.Query.Encode(), r.Body), " null"))
	}
	return out
}

func (h *harness) mustCall(secret, tool string, args map[string]any, want string) {
	h.t.Helper()
	if out, failed := callTool(h.t, h.session(secret), tool, args); failed || !strings.Contains(out, want) {
		h.t.Fatalf("%s = %s, want %s", tool, out, want)
	}
}

const (
	previewBeta  = "PUT /guilds/200/members/@me?lurker=true&session_id=session {}"
	previewGamma = "PUT /guilds/300/members/@me?lurker=true&session_id=session {}"
	leaveBeta    = `DELETE /users/@me/guilds/200? {"lurking":true}`
	leaveGamma   = `DELETE /users/@me/guilds/300? {"lurking":true}`
)

func TestPreviewReadsWithoutJoining(t *testing.T) {
	h := newHarness(t)
	publicServers(h, "")
	secret := h.token(Policy{})
	names := toolNames(t, h.session(secret))
	for name, want := range map[string]bool{"discover_servers": true, "list_discovery_categories": true, "preview_server": true, "stop_preview": true,
		"join_previewed_server": false, "join_server": false} {
		if slices.Contains(names, name) != want {
			t.Errorf("a new token is offered %s = %t; want %t", name, !want, want)
		}
	}
	beta := map[string]any{"guild_id": "200"}
	h.expect(secret, "list_channels", beta, "server not found")
	h.mustCall(secret, "preview_server", beta, `"preview":true`)
	h.mustCall(secret, "preview_server", beta, `"preview":true`)
	h.mustCall(secret, "list_channels", beta, `"name":"chat"`)
	h.mustCall(secret, "list_servers", nil, `"name":"Beta","preview":true`)
	h.expect(secret, "list_members", map[string]any{"guild_id": "200", "query": "a"}, "preview mode")
	h.mustCall(secret, "preview_server", map[string]any{"guild_id": "300"}, `"name":"Gamma"`)
	h.expect(secret, "list_channels", beta, "server not found")
	h.mustCall(secret, "stop_preview", nil, "ok")
	h.expect(secret, "stop_preview", nil, "no preview")
	if got, want := h.d.calls(), []string{previewBeta, previewGamma, leaveBeta, leaveGamma}; !slices.Equal(got, want) {
		t.Errorf("requests = %q; want %q", got, want)
	}
}

func TestPreviewFollowsServerRules(t *testing.T) {
	for name, policy := range map[string]Policy{
		"denied server":  {Guilds: map[snowflake.ID]Rule{gBeta: {Read: Deny}}},
		"deny default":   {DenyByDefault: true},
		"blocked action": {Actions: map[string]Mode{"preview_server": Deny}},
		"asking action":  {Actions: map[string]Mode{"preview_server": Ask}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			publicServers(h, "")
			cs := h.session(h.token(policy))
			if slices.Contains(toolNames(t, cs), "preview_server") {
				if out, failed := callTool(t, cs, "preview_server", map[string]any{"guild_id": "200"}); !failed {
					t.Errorf("preview_server = %s; want a refusal", out)
				}
			}
			if got := h.d.calls(); len(got) != 0 {
				t.Errorf("a refused preview sent %q", got)
			}
		})
	}
}

func TestPreviewEndsWithItsToken(t *testing.T) {
	h := newHarness(t)
	publicServers(h, "")
	secret := h.token(Policy{})
	h.mustCall(secret, "preview_server", map[string]any{"guild_id": "200"}, "Beta")
	h.call("tokens.revoke", map[string]any{"id": h.ext.tokens.list()[0].ID})
	for deadline := time.Now().Add(5 * time.Second); !slices.Contains(h.d.calls(), leaveBeta); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("requests = %q; want %q", h.d.calls(), leaveBeta)
		}
	}
}

func TestJoinPreviewedServer(t *testing.T) {
	h := newHarness(t)
	publicServers(h, "")
	secret := h.token(Policy{Classes: map[Class]Rule{ClassServers: {Write: Allow}}})
	beta := map[string]any{"guild_id": "200"}
	h.expect(secret, "join_previewed_server", beta, "server not found")
	h.expect(secret, "join_previewed_server", map[string]any{"guild_id": "100"}, "doesn't preview")
	h.mustCall(secret, "preview_server", beta, `"preview":true`)
	h.expect(secret, "leave_server", beta, "stop_preview")
	h.mustCall(secret, "join_previewed_server", beta, "ok")
	h.mustCall(secret, "stop_preview", nil, "ok")
	if got, want := h.d.calls(), []string{previewBeta, "PUT /guilds/200/members/@me?lurker=false {}"}; !slices.Equal(got, want) {
		t.Errorf("requests = %q; want %q, and the joined server kept", got, want)
	}
}

func TestPreviewNeedsApplication(t *testing.T) {
	h := newHarness(t)
	publicServers(h, `,"show_verification_form":true`)
	h.expect(h.token(Policy{}), "preview_server", map[string]any{"guild_id": "200"}, "has to apply")
}

func TestDiscoverServers(t *testing.T) {
	h := newHarness(t)
	h.setDiscord(membershipDiscord{Discord: h.d, request: func(ctx context.Context, method, path string, q url.Values, body json.RawMessage) (json.RawMessage, error) {
		_, err := h.d.Request(ctx, method, path, q, body)
		return json.RawMessage(`{"guilds":[{"id":"200","name":"Beta","description":null,"approximate_member_count":5,"features":["PREVIEW_ENABLED"],"emojis":[{"id":"1"}]}],"total_count":40}`), err
	}})
	secret := h.token(Policy{})
	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{}, "GET /discoverable-guilds?limit=30&offset=0"},
		{map[string]any{"category_id": 3}, "GET /discoverable-guilds?categories=3&limit=30&offset=0"},
		{map[string]any{"query": "minecraft", "category_id": 1, "language": "en-US", "offset": 12},
			"GET /discoverable-guilds/search?category_id=1&language_code=en-US&limit=12&offset=12&query=minecraft&with_counts=false"},
	} {
		h.d.requests = nil
		h.mustCall(secret, "discover_servers", tc.args, `{"servers":[{"id":"200","name":"Beta","approximate_member_count":5,"can_preview":true}],"total":40}`)
		if got := h.d.calls(); !slices.Equal(got, []string{tc.want}) {
			t.Errorf("discover_servers(%v) sent %q; want %q", tc.args, got, tc.want)
		}
	}
	h.expect(secret, "discover_servers", map[string]any{"language": "en-US"}, "needs a query")
}

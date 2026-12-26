package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	mcpframework "github.com/myoo-ai/mcp-framework"
	"github.com/myoo-ai/mcp-framework/approval"
	"github.com/myoo-ai/mcp-framework/audit"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/sdktest"
	"github.com/Wailscord/app/sdk/snowflake"
)

func alternateAccount() *fakeDiscord {
	st := newFakeState()
	st.lookups[lookupKey(sdk.EntityUser, me)] = st.lookups[lookupKey(sdk.EntityUser, other)]
	return &fakeDiscord{st: st, account: other}
}

func (h *harness) reject(method string, args any) {
	h.t.Helper()
	if err := h.running.Call(h.t.Context(), method, args, nil); err == nil {
		h.t.Errorf("%s unexpectedly succeeded", method)
	}
}

func TestAccountBoundTokens(t *testing.T) {
	h := newHarness(t)
	url := h.url()
	first := h.token(Policy{})
	id := rpc[[]TokenInfo](h, "tokens.list", nil)[0].ID
	b := alternateAccount()
	h.setDiscord(b)
	if got := postTools(t, url, first); got != http.StatusUnauthorized {
		t.Fatalf("other account: status %d; want 401", got)
	}
	if list := rpc[[]TokenInfo](h, "tokens.list", nil); len(list) != 0 || h.ext.status().Tokens != 0 {
		t.Fatalf("other account sees tokens: %+v", list)
	}
	h.reject("tokens.update", map[string]string{"id": id, "name": "changed"})
	h.reject("tokens.revoke", map[string]string{"id": id})
	second := h.token(Policy{})
	if got := postTools(t, url, second); got != http.StatusOK {
		t.Fatalf("second account's own token: status %d", got)
	}
	h.setDiscord(nil)
	if got := postTools(t, url, second); got != http.StatusUnauthorized {
		t.Fatalf("logged out: status %d; want 401", got)
	}
	h.reject("tokens.create", map[string]string{"name": "offline", "accountId": me.String()})
	h.reject("tokens.update", map[string]string{"id": id, "name": "offline"})
	h.reject("tokens.revoke", map[string]string{"id": id})
	if h.ext.status().Tokens != 0 || len(rpc[[]TokenInfo](h, "tokens.list", nil)) != 0 {
		t.Fatal("logged out token list is not empty")
	}
	h.setDiscord(h.d)
	h.restart()
	list := rpc[[]TokenInfo](h, "tokens.list", nil)
	if len(list) != 1 || list[0].ID != id || list[0].Name != "agent" || !list[0].LastUsed.IsZero() || h.ext.status().Tokens != 1 {
		t.Fatalf("original account after restart: %+v", list)
	}
	if postTools(t, h.url(), second) != http.StatusUnauthorized || postTools(t, h.url(), first) != http.StatusOK {
		t.Fatal("restart lost the account binding")
	}
}

func TestRefusalNamesItsReason(t *testing.T) {
	h := newHarness(t)
	secret := h.token(Policy{})
	refusal := func(token string) string {
		r := httptest.NewRequestWithContext(t.Context(), "POST", path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		_, _, err := h.ext.authenticate(r)
		return fmt.Sprint(err)
	}
	for name, d := range map[string]sdk.Discord{"other account": alternateAccount(), "logged out": nil} {
		h.setDiscord(d)
		if got := refusal(secret); !strings.Contains(got, "isn't signed in") {
			t.Errorf("%s: refusal = %q", name, got)
		}
	}
	h.setDiscord(h.d)
	h.call("tokens.revoke", map[string]any{"id": h.ext.tokens.list()[0].ID})
	for name, token := range map[string]string{"wrong": tokenPrefix + "wrong", "revoked": secret} {
		if got := refusal(token); !strings.Contains(got, "unknown or revoked") {
			t.Errorf("%s token: refusal = %q", name, got)
		}
	}
}

func TestLegacyTokenRemainsUnbound(t *testing.T) {
	h := newHarness(t)
	secret := mcpframework.NewToken(tokenPrefix)
	file := jsonFile(filepath.Join(h.ext.h.DataDir(), "tokens.json"))
	if err := file.save(map[string]any{"tokens": []map[string]string{{"id": "legacy", "name": "legacy", "hash": mcpframework.HashToken(secret)}}}); err != nil {
		t.Fatal(err)
	}
	h.restart()
	for _, d := range []sdk.Discord{h.d, alternateAccount(), nil} {
		h.setDiscord(d)
		if postTools(t, h.url(), secret) != http.StatusUnauthorized || h.ext.status().Tokens != 0 {
			t.Fatal("an unbound token was adopted")
		}
		h.reject("tokens.update", map[string]string{"id": "legacy", "accountId": me.String(), "name": "adopted"})
	}
}

func TestAccountEventsAndApprovals(t *testing.T) {
	h := newHarness(t)
	secret := h.token(Policy{Channels: map[snowflake.ID]Rule{general: {Write: Ask}}})
	args := sendIn{ChannelID: general.String(), Content: "private request"}
	if _, failed := callTool(t, h.session(secret), "send_message", args); !failed {
		t.Fatal("call did not wait for approval")
	}
	pending := rpc[[]approval.Request](h, "approvals.list", nil)
	if len(pending) != 1 || len(rpc[[]audit.Entry](h, "audit.recent", nil)) == 0 {
		t.Fatal("expected the current account's approval and activity")
	}
	old := pending[0]
	before := len(h.running.Emitted())
	h.setDiscord(alternateAccount())
	h.publish(sdk.TopicConnection)
	h.publish(sdk.TopicDispatch + "READY")
	var cleared int
	var refreshed bool
	for _, ev := range h.running.Emitted()[before:] {
		switch ev.Event {
		case "approval":
			var r approval.Request
			if json.Unmarshal(ev.Payload, &r) == nil && r.ID == old.ID && r.Status == approval.Expired && r.Name == "" && r.Token == "" && string(r.Arguments) == "null" {
				cleared++
			} else {
				t.Errorf("unexpected approval event after account change: %s", ev.Payload)
			}
		case "tokens":
			if string(ev.Payload) != "[]" {
				t.Errorf("foreign token event: %s", ev.Payload)
			}
			refreshed = true
		}
	}
	if cleared != 1 || !refreshed {
		t.Errorf("stale UI: approval dismissals=%d, tokens refreshed=%t", cleared, refreshed)
	}
	h.reject("approvals.decide", decideArgs{ID: old.ID, Approve: true})
	if len(rpc[[]approval.Request](h, "approvals.list", nil)) != 0 {
		t.Fatal("other account sees pending approval")
	}
	if _, err := h.ext.broker.Decide(old.ID, false, "old account"); err != nil {
		t.Fatal(err)
	}
	if entries := rpc[[]audit.Entry](h, "audit.recent", nil); len(entries) != 0 {
		t.Fatalf("other account sees audit entries: %+v", entries)
	}
	h.settle()
	if slices.ContainsFunc(h.running.Emitted()[before:], func(ev sdktest.Emitted) bool { return ev.Event == "audit" }) {
		t.Error("foreign activity event")
	}
}

type pausedDiscord struct{ sdk.Discord }

func (pausedDiscord) CurrentLogin() sdk.Login { return sdk.Login{} }

func TestDowntimeDiscardsDebugResult(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	secret := h.token(Policy{})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, h.url(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	_, caller, err := h.ext.authenticate(req)
	if err != nil || caller == nil {
		t.Fatalf("authenticate: %v", err)
	}
	out, err := caller.run(t.Context(), func(ctx context.Context, call *session) (any, error) {
		value, err := inspectResource(ctx, call, inspectIn{Kind: "channel", IDs: []string{general.String()}})
		if err != nil || value == nil {
			t.Fatalf("inspection before downtime: %v", err)
		}
		h.setDiscord(pausedDiscord{h.d})
		h.publish("discord.delegation_changed")
		if caller.tok.grant.ctx.Err() == nil {
			t.Fatal("downtime did not cancel the running grant")
		}
		return value, nil
	})
	if !errors.Is(err, errGrantChanged) || out != nil {
		t.Fatalf("inspection returned a result after downtime: %v, %v", out, err)
	}
	if got := postTools(t, h.url(), secret); got != http.StatusUnauthorized {
		t.Fatalf("suspended token got HTTP %d", got)
	}
}

func (h *harness) changeGrant(change string, policy Policy, id string, old approval.Request) {
	h.t.Helper()
	switch change {
	case "actions":
		updated := policy
		updated.Actions = only()
		h.call("tokens.update", updateArgs{ID: id, Policy: &updated})
		h.call("tokens.update", updateArgs{ID: id, Policy: &policy})
	case "debug":
		updated := policy
		updated.Extensions = noDebug
		h.call("tokens.update", updateArgs{ID: id, Policy: &updated})
	case "fallback":
		updated := policy
		updated.DenyByDefault = true
		h.call("tokens.update", updateArgs{ID: id, Policy: &updated})
	case "policy", "restore policy", "pending":
		updated := Policy{Channels: policy.Channels, Guilds: map[snowflake.ID]Rule{gBeta: {Read: Deny}}}
		h.call("tokens.update", updateArgs{ID: id, Policy: &updated})
		if change == "restore policy" {
			h.call("tokens.update", updateArgs{ID: id, Policy: &policy})
		}
		if change == "pending" {
			r := rpc[approval.Request](h, "approvals.decide", decideArgs{ID: old.ID, Approve: true})
			if r.Status != approval.Expired {
				h.t.Fatalf("stale decision = %s; want expired", r.Status)
			}
		}
	case "reauthenticate", "credential rotation", "before notification":
		h.d.rotateLogin()
		switch change {
		case "reauthenticate":
			h.publish("discord.dispatch.AUTH_SESSION_CHANGE")
		case "credential rotation":
			h.publish("discord.credential_changed")
		}
	case "downtime", "downtime pending":
		h.setDiscord(pausedDiscord{h.d})
		h.publish("discord.delegation_changed")
		h.reject("approvals.decide", decideArgs{ID: old.ID, Approve: true})
		h.setDiscord(h.d)
		h.publish("discord.delegation_changed")
	case "switch back", "logout":
		if change == "logout" {
			h.setDiscord(nil)
		} else {
			h.setDiscord(alternateAccount())
		}
		h.publish("discord.connection")
		h.setDiscord(h.d)
	}
}

func TestApprovalRetryAfterGrantChange(t *testing.T) {
	for _, change := range []string{"policy", "restore policy", "actions", "debug", "fallback", "switch back", "logout", "pending", "reauthenticate", "credential rotation", "before notification", "downtime", "downtime pending"} {
		t.Run(change, func(t *testing.T) {
			h := newHarness(t)
			policy := Policy{Channels: map[snowflake.ID]Rule{general: {Read: Allow, Write: Ask}}}
			secret := h.token(policy)
			id := rpc[[]TokenInfo](h, "tokens.list", nil)[0].ID
			args := sendIn{ChannelID: general.String(), Content: "one call"}
			ask := func() approval.Request {
				t.Helper()
				if out, failed := callTool(t, h.session(secret), "send_message", args); !failed {
					t.Fatalf("call ran without a new approval: %s", out)
				}
				pending := rpc[[]approval.Request](h, "approvals.list", nil)
				if len(pending) != 1 {
					t.Fatalf("pending approvals = %d, want one", len(pending))
				}
				return pending[0]
			}
			old := ask()
			if change != "pending" && change != "downtime pending" {
				h.call("approvals.decide", decideArgs{ID: old.ID, Approve: true})
			}
			h.changeGrant(change, policy, id, old)
			fresh := ask()
			if old.ID == fresh.ID || len(h.d.sent("POST")) != 0 {
				t.Fatal("retry reused the previous grant")
			}
			h.call("approvals.decide", decideArgs{ID: fresh.ID, Approve: true})
			h.call("tokens.update", updateArgs{ID: id, Name: new("renamed")})
			if out, failed := callTool(t, h.session(secret), "send_message", args); failed || len(h.d.sent("POST")) != 1 {
				t.Fatalf("fresh approval after rename: %s", out)
			}
		})
	}
}

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/snowflake"
)

var membershipTools = []struct {
	name, method, target string
}{
	{"join_thread", http.MethodPost, "@me"},
	{"leave_thread", http.MethodDelete, "@me"},
	{"add_thread_member", http.MethodPost, "2"},
	{"remove_thread_member", http.MethodDelete, "2"},
}

func membershipArgs(channel snowflake.ID, target string) map[string]any {
	args := map[string]any{"channel_id": channel.String()}
	if target != "@me" {
		args["user_id"] = target
	}
	return args
}

func noMembershipRequests(t *testing.T, d *fakeDiscord) {
	t.Helper()
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		if sent := d.sent(method); len(sent) != 0 {
			t.Errorf("unexpected %s requests: %+v", method, sent)
		}
	}
}

func TestThreadMembershipRoutes(t *testing.T) {
	for _, thread := range []snowflake.ID{thPub, thPriv} {
		for _, tool := range membershipTools {
			t.Run(thread.String()+"/"+tool.name, func(t *testing.T) {
				h := newHarness(t)
				cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{thread: {Read: Allow, Write: Allow}}}))
				out, failed := callTool(t, cs, tool.name, membershipArgs(thread, tool.target))
				var result map[string]bool
				if failed || json.Unmarshal([]byte(out), &result) != nil || !result["ok"] {
					t.Fatalf("%s = %q, error %v; want acknowledgement", tool.name, out, failed)
				}
				sent := h.d.sent(tool.method)
				if len(sent) != 1 || sent[0].Path != "/channels/"+thread.String()+"/thread-members/"+tool.target || sent[0].Query.Get("location") != "MCP" || len(sent[0].Body) != 0 {
					t.Fatalf("membership request = %+v", sent)
				}
				if len(h.d.sent(http.MethodPatch)) != 0 {
					t.Fatal("membership change unexpectedly reopened or edited the thread")
				}
			})
		}
	}
}

func TestThreadMembershipReadOnly(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{}))
	names := toolNames(t, cs)
	for _, tool := range membershipTools {
		if slices.Contains(names, tool.name) {
			t.Errorf("read-only token lists %s", tool.name)
		}
		result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: tool.name, Arguments: membershipArgs(thPub, tool.target)})
		if err == nil && !result.IsError {
			t.Errorf("read-only token executed %s", tool.name)
		}
	}
	noMembershipRequests(t, h.d)
}

func TestThreadMembershipBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		id     snowflake.ID
		change func(*harness, *Policy)
	}{
		{"read without write", thPub, func(_ *harness, p *Policy) { delete(p.Channels, thPub) }},
		{"explicit read denial", thPub, func(_ *harness, p *Policy) { p.Channels[thPub] = Rule{Read: Deny, Write: Allow} }},
		{"private thread outside grant", thPriv, func(_ *harness, p *Policy) { delete(p.Channels, thPriv) }},
		{"missing thread", 999, nil},
		{"human DM", dmHuman, func(_ *harness, p *Policy) { p.Channels[dmHuman] = Rule{Read: Allow, Write: Allow} }},
		{"bot DM", dmBot, func(_ *harness, p *Policy) { p.Channels[dmBot] = Rule{Read: Allow, Write: Allow} }},
		{"group DM", groupDM, func(_ *harness, p *Policy) { p.Channels[groupDM] = Rule{Read: Allow, Write: Allow} }},
		{"ordinary channel", general, func(_ *harness, p *Policy) { p.Channels[general] = Rule{Read: Allow, Write: Allow} }},
		{"category", catA, func(_ *harness, p *Policy) { p.Channels[catA] = Rule{Read: Allow, Write: Allow} }},
		{"media thread", thPub, func(h *harness, _ *Policy) {
			info := h.d.st.infos[thPub]
			info.Type = discord.ChannelMediaThread
			h.d.st.infos[thPub] = info
		}},
		{"Discord view loss", thPub, func(h *harness, _ *Policy) {
			info := h.d.st.infos[thPub]
			info.ViewDenied = true
			h.d.st.infos[thPub] = info
		}},
		{"server outage", thPub, func(h *harness, _ *Policy) { h.d.st.unavailable = gAlpha }},
	} {
		for _, tool := range membershipTools {
			t.Run(tc.name+"/"+tool.name, func(t *testing.T) {
				h := newHarness(t)
				policy := Policy{Channels: map[snowflake.ID]Rule{lobby: {Write: Allow}, thPub: {Read: Allow, Write: Allow}, thPriv: {Read: Allow, Write: Allow}}}
				if tc.change != nil {
					tc.change(h, &policy)
				}
				cs := h.session(h.token(policy))
				if out, failed := callTool(t, cs, tool.name, membershipArgs(tc.id, tool.target)); !failed {
					t.Fatalf("invalid membership target succeeded: %s", out)
				}
				noMembershipRequests(t, h.d)
			})
		}
	}
}

func TestThreadMembershipTargetIDs(t *testing.T) {
	for _, name := range []string{"add_thread_member", "remove_thread_member"} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{thPub: {Write: Allow}}}))
			for _, target := range []string{"", "0", "@me", "-1", "2/../4", "not-an-id"} {
				if out, failed := callTool(t, cs, name, map[string]any{"channel_id": thPub.String(), "user_id": target}); !failed {
					t.Errorf("invalid user_id %q succeeded: %s", target, out)
				}
			}
			noMembershipRequests(t, h.d)
			if out, failed := callTool(t, cs, name, membershipArgs(thPub, " 2 ")); failed {
				t.Fatalf("trimmed ID rejected: %s", out)
			}
			method := http.MethodPost
			if name == "remove_thread_member" {
				method = http.MethodDelete
			}
			if sent := h.d.sent(method); len(sent) != 1 || !strings.HasSuffix(sent[0].Path, "/thread-members/2") {
				t.Fatalf("normalized target request = %+v", sent)
			}
		})
	}
}

func TestThreadMembershipHistoryDenied(t *testing.T) {
	h := newHarness(t)
	info := h.d.st.infos[thPub]
	info.HistoryDenied = true
	h.d.st.infos[thPub] = info
	cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{thPub: {Write: Allow}}}))
	if out, failed := callTool(t, cs, "join_thread", membershipArgs(thPub, "@me")); failed {
		t.Fatalf("history denial blocked membership metadata operation: %s", out)
	}
	if len(h.d.sent(http.MethodPost)) != 1 || len(h.d.sent(http.MethodGet)) != 0 {
		t.Fatal("membership should change without fetching message history")
	}
}

func TestThreadMembershipApproval(t *testing.T) {
	for _, tool := range membershipTools {
		t.Run(tool.name, func(t *testing.T) {
			h := newHarness(t)
			cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{thPub: {Write: Ask}}}))
			args := membershipArgs(thPub, tool.target)
			if out, failed := callTool(t, cs, tool.name, args); !failed || !strings.Contains(out, "approval") {
				t.Fatalf("ask-mode call did not wait: %s", out)
			}
			noMembershipRequests(t, h.d)
			pending := h.ext.broker.Pending("")
			if len(pending) != 1 || pending[0].Tool != tool.name {
				t.Fatalf("pending approvals = %+v", pending)
			}
			h.call("approvals.decide", map[string]any{"id": pending[0].ID, "approve": true})
			if out, failed := callTool(t, cs, tool.name, args); failed {
				t.Fatalf("approved membership change: %s", out)
			}
			if len(h.d.sent(tool.method)) != 1 {
				t.Fatal("approved call did not run exactly once")
			}
			if out, failed := callTool(t, cs, tool.name, args); !failed || !strings.Contains(out, "approval") {
				t.Fatalf("approval was reused: %s", out)
			}
			if len(h.d.sent(tool.method)) != 1 {
				t.Fatal("unapproved retry changed membership")
			}
		})
	}
}

func TestThreadMembershipApprovalInvalidation(t *testing.T) {
	for _, reason := range []string{"Discord view loss", "policy change", "revocation", "account switch"} {
		for _, tool := range membershipTools {
			t.Run(reason+"/"+tool.name, func(t *testing.T) {
				h := newHarness(t)
				cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{thPub: {Write: Ask}}}))
				args := membershipArgs(thPub, tool.target)
				if _, failed := callTool(t, cs, tool.name, args); !failed {
					t.Fatal("ask call unexpectedly executed")
				}
				pending := h.ext.broker.Pending("")
				if len(pending) != 1 {
					t.Fatalf("pending = %+v", pending)
				}
				h.call("approvals.decide", map[string]any{"id": pending[0].ID, "approve": true})
				id := rpc[[]TokenInfo](h, "tokens.list", nil)[0].ID
				switch reason {
				case "Discord view loss":
					info := h.d.st.infos[thPub]
					info.ViewDenied = true
					h.d.st.infos[thPub] = info
				case "policy change":
					h.call("tokens.update", map[string]any{"id": id, "policy": Policy{Channels: map[snowflake.ID]Rule{lobby: {Write: Allow}}}})
				case "revocation":
					h.call("tokens.revoke", map[string]any{"id": id})
				case "account switch":
					h.setDiscord(alternateAccount())
					h.ext.tokensChanged()
				}
				result, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: tool.name, Arguments: args})
				if err == nil && !result.IsError {
					t.Fatal("stale approval allowed membership mutation")
				}
				noMembershipRequests(t, h.d)
			})
		}
	}
}

type membershipDiscord struct {
	sdk.Discord
	request func(context.Context, string, string, url.Values, json.RawMessage) (json.RawMessage, error)
}

func (d membershipDiscord) Request(ctx context.Context, method, path string, q url.Values, body json.RawMessage) (json.RawMessage, error) {
	return d.request(ctx, method, path, q, body)
}

func TestThreadMembershipRequestFailures(t *testing.T) {
	for _, tool := range membershipTools {
		t.Run(tool.name, func(t *testing.T) {
			h := newHarness(t)
			secret := h.token(Policy{Channels: map[snowflake.ID]Rule{thPub: {Write: Allow}}})
			var calls atomic.Int32
			h.setDiscord(membershipDiscord{Discord: h.d, request: func(ctx context.Context, _, _ string, _ url.Values, _ json.RawMessage) (json.RawMessage, error) {
				calls.Add(1)
				if login, _ := sdk.LoginOf(ctx); login.AccountID != me {
					t.Error("membership request lacks its account constraint")
				}
				return nil, errors.New("thread permission denied")
			}})
			if out, failed := callTool(t, h.session(secret), tool.name, membershipArgs(thPub, tool.target)); !failed || !strings.Contains(out, "thread permission denied") {
				t.Fatalf("Discord failure was replaced by success: %s", out)
			}
			if calls.Load() != 1 {
				t.Fatal("failed membership request was retried")
			}
		})
	}
}

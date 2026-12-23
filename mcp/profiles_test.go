package mcp

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/snowflake"
)

type profileDiscord struct {
	*fakeDiscord
	response json.RawMessage
	onRead   func()
}

func (d profileDiscord) Request(ctx context.Context, method, path string, q url.Values, body json.RawMessage) (json.RawMessage, error) {
	if _, err := d.fakeDiscord.Request(ctx, method, path, q, body); err != nil {
		return nil, err
	}
	if d.onRead != nil {
		d.onRead()
	}
	return d.response, nil
}

func TestProfileVisibility(t *testing.T) {
	h := newHarness(t)
	h.setDiscord(profileDiscord{fakeDiscord: h.d, response: json.RawMessage(`{
		"user":{"id":"2","username":"human","email":"private"},
		"user_profile":{"bio":"visible bio","note":"private"},"note":"private",
		"guild_member":{"guild_id":"100","nick":"server nick","roles":["123"],"extra":"private"},
		"mutual_guilds":[{"id":"100","nick":"shared"},{"id":"200","nick":"private"},{"id":"999","nick":"private"}],
		"mutual_friends":[{"id":"4","username":"mutual friend","phone":"private"}],
		"connected_accounts":[
			{"type":"github","name":"octo","id":"private","verified":true,"metadata":{"company":"private"}},
			{"type":"steam","name":"gamer","id":"2","visibility":1},
			{"type":"github","name":"private","id":"3","settings":{}},
			{"type":"github","name":"private","id":"4","visibility":0},
			{"type":"github","name":"private","id":"5","visibility":null},
			{"type":"github","name":"private","id":"6","hidden":true},
			{"type":"github","name":"private","id":"7","revoked":true},
			{"type":"contacts","name":"private","id":"8"},
			{"type":"unrecognized","name":"private","id":"9"},
			{"type":"github","name":"private\u202e","id":"10"},
			{"type":"github","name":"private","id":11},null
		]
	}`)})
	policy := Policy{Guilds: map[snowflake.ID]Rule{gBeta: {Read: Deny}}}
	cs := h.session(h.token(policy))
	in := userIn{UserID: "2", Profile: true}
	out, failed := callTool(t, cs, "get_user", in)
	if failed || strings.Contains(out, "private") || strings.Contains(out, "mutual friend") || strings.Contains(out, "guild_member") {
		t.Fatalf("unscoped profile = %s", out)
	}
	for _, want := range []string{"visible bio", "shared", "octo", "verified", "gamer"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
	in.GuildID = "200"
	if out, failed = callTool(t, cs, "get_user", in); !failed || out != "server not found" {
		t.Errorf("denied profile = %s", out)
	}
	policy.Classes = map[Class]Rule{ClassRelationships: {Read: Allow}}
	in.GuildID = "100"
	out, failed = callTool(t, h.session(h.token(policy)), "get_user", in)
	if failed || !strings.Contains(out, "mutual friend") || !strings.Contains(out, "server nick") || strings.Contains(out, "private") {
		t.Errorf("scoped profile = %s", out)
	}
	requests := h.d.sent("GET")
	if len(requests) != 2 || requests[0].Path != "/users/2/profile" || requests[0].Query.Has("guild_id") ||
		requests[0].Query.Get("with_mutual_friends") != "false" || requests[1].Query.Get("guild_id") != "100" ||
		requests[1].Query.Get("with_mutual_friends") != "true" {
		t.Errorf("profile requests = %v", requests)
	}
}

func TestMemberProjection(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	cs := h.session(h.token(Policy{}))
	key := lookupKey(sdk.EntityMember, gAlpha, human)
	in := memberIn{GuildID: "100", UserID: "2"}
	h.d.st.lookups[key] = json.RawMessage(`{"user_id":"2","nick":"cached","roles":["123"],"note":"private"}`)
	out, failed := callTool(t, cs, "get_member", in)
	if failed || !strings.Contains(out, "cached") || !strings.Contains(out, "created") || strings.Contains(out, "private") {
		t.Fatalf("cached member = %s", out)
	}
	inspect := inspectIn{Kind: "member", IDs: []string{in.GuildID, in.UserID}}
	out, failed = callTool(t, cs, "debug_inspect_resource", inspect)
	if failed || !strings.Contains(out, "user_id") || strings.Contains(out, "cached") || strings.Contains(out, "private") {
		t.Fatalf("scoped member inspection = %s", out)
	}
	for _, invalid := range []string{`{}`, `{"user_id":"4"}`, `{"user":{"id":"2"},"user_id":"4"}`, `{"guild_id":"200","user_id":"2"}`} {
		h.d.st.lookups[key] = json.RawMessage(invalid)
		if out, failed := callTool(t, cs, "debug_inspect_resource", inspect); !failed || out != "member not found" {
			t.Errorf("inspection of %s = %s", invalid, out)
		}
		if out, failed := callTool(t, cs, "get_member", in); !failed || out != "member not found" {
			t.Errorf("member from %s = %s", invalid, out)
		}
		if out, failed := callTool(t, cs, "get_user", userIn{UserID: "2"}); !failed || out != "user not found" {
			t.Errorf("invalid membership %s granted user access: %s", invalid, out)
		}
	}
	delete(h.d.st.lookups, key)
	h.setDiscord(profileDiscord{fakeDiscord: h.d, response: json.RawMessage(`{
		"user":{"id":"2","username":"human","phone":"private"},
		"guild_member":{"nick":"remote","roles":["123"],"note":"private","user":{"id":"2","email":"private"}}
	}`)})
	out, failed = callTool(t, cs, "get_member", in)
	if failed || !strings.Contains(out, "remote") || !strings.Contains(out, "human") || !strings.Contains(out, "created") || strings.Contains(out, "private") {
		t.Errorf("remote member = %s", out)
	}
	requests := h.d.sent("GET")
	if len(requests) != 1 || requests[0].Query.Get("with_mutual_guilds") != "false" || requests[0].Query.Get("with_mutual_friends") != "false" {
		t.Errorf("member requests = %v", requests)
	}
}

type memberGateway struct {
	*fakeDiscord
	h *harness
}

func (d memberGateway) GatewaySend(_ context.Context, _ int, payload any) error {
	var in struct{ Nonce string }
	if err := json.Unmarshal(raw(payload), &in); err != nil {
		return err
	}
	d.h.client.Dispatch("GUILD_MEMBERS_CHUNK", map[string]any{
		"guild_id": "100", "chunk_index": 0, "chunk_count": 1, "nonce": in.Nonce,
		"members": json.RawMessage(`[
			{"user":{"id":"2","username":"human","email":"private"},"nick":"server nick","note":"private"},
			{"user_id":"4","nick":"another member"},
			{"user_id":"3","guild_id":"200","nick":"private"},
			{"user_id":"2","user":{"id":"4","username":"private"}}
		]`),
	})
	return nil
}

func TestChannelGrantDoesNotRevealMembership(t *testing.T) {
	h := newHarness(t)
	h.setDiscord(memberGateway{h.d, h})
	cs := h.session(h.token(Policy{DenyByDefault: true, Channels: map[snowflake.ID]Rule{general: {Read: Allow}}}))
	in := listMembersIn{GuildID: "100", Query: "a"}
	for tool, args := range map[string]any{
		"list_members": in,
		"get_member":   memberIn{GuildID: "100", UserID: "2"},
		"get_user":     userIn{UserID: "2", Profile: true},
	} {
		out, failed := callTool(t, cs, tool, args)
		if !failed || !strings.Contains(out, "not found") || len(h.d.sent("GET")) != 0 {
			t.Errorf("%s with only channel access = %s", tool, out)
		}
	}
	out, failed := callTool(t, h.session(h.token(Policy{})), "list_members", in)
	if failed || !strings.Contains(out, "server nick") || !strings.Contains(out, "another member") || strings.Contains(out, "private") {
		t.Errorf("gateway members = %s", out)
	}
}

func TestProfileResponseBoundaries(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{}))
	in := userIn{UserID: "2", GuildID: "100", Profile: true}
	for _, tc := range []struct {
		response string
		fail     bool
	}{
		{`{"user":{"id":"4","username":"private"}}`, true},
		{`{"user":{"id":"2"},"guild_member":{"user_id":"4","nick":"private"}}`, false},
		{`{"user":{"id":"2"},"guild_member":{"guild_id":"200","nick":"private","roles":[]}}`, false},
		{`{"user":{"id":"2"},"private":true,"user_profile":{"bio":"private"},"premium_since":"private","connected_accounts":[{"type":"github","id":"9","name":"private"}]}`, false},
	} {
		h.setDiscord(profileDiscord{fakeDiscord: h.d, response: json.RawMessage(tc.response)})
		out, failed := callTool(t, cs, "get_user", in)
		if failed != tc.fail || strings.Contains(out, "private") {
			t.Errorf("profile from %s = %s", tc.response, out)
		}
	}
}

func TestProfileAccessChangesDuringFetch(t *testing.T) {
	for _, change := range []string{"leave server", "lose membership", "lose DM", "switch account", "reauthenticate", "revoke token"} {
		t.Run(change, func(t *testing.T) {
			h := newHarness(t)
			in := userIn{UserID: "2", Profile: true}
			policy := Policy{}
			if change == "lose DM" {
				policy = Policy{DenyByDefault: true, Channels: map[snowflake.ID]Rule{dmHuman: {Read: Allow}}}
			} else if change != "lose membership" {
				in.GuildID = "100"
			}
			cs := h.session(h.token(policy))
			id := rpc[[]TokenInfo](h, "tokens.list", nil)[0].ID
			changed := make(chan struct{})
			h.setDiscord(profileDiscord{fakeDiscord: h.d, response: json.RawMessage(`{"user":{"id":"2","username":"former user"}}`), onRead: func() {
				defer close(changed)
				switch change {
				case "leave server":
					delete(h.d.st.lookups, lookupKey(sdk.EntityGuild, gAlpha))
				case "lose membership":
					delete(h.d.st.lookups, lookupKey(sdk.EntityMember, gAlpha, human))
				case "lose DM":
					delete(h.d.st.infos, dmHuman)
				case "switch account":
					h.setDiscord(alternateAccount())
				case "reauthenticate":
					h.d.rotateLogin()
				case "revoke token":
					if err := h.running.Call(t.Context(), "tokens.revoke", map[string]string{"id": id}, nil); err != nil {
						t.Error(err)
					}
				}
			}})
			out, failed := callTool(t, cs, "get_user", in)
			<-changed
			if !failed || strings.Contains(out, "former user") || len(h.d.sent("GET")) != 1 {
				t.Errorf("profile after %s = %s; requests = %v", change, out, h.d.sent("GET"))
			}
		})
	}
}

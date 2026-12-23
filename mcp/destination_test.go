package mcp

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/myoo-ai/mcp-framework/approval"
	"github.com/myoo-ai/mcp-framework/audit"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/sdktest"
	"github.com/Wailscord/app/sdk/snowflake"
)

func TestApprovalBindsDestination(t *testing.T) {
	for _, tc := range []struct {
		name   string
		id     snowflake.ID
		change func(*sdk.ChannelInfo)
	}{
		{"group addition", groupDM, func(c *sdk.ChannelInfo) { c.Recipients = []snowflake.ID{other, human, bot} }},
		{"group departure", groupDM, func(c *sdk.ChannelInfo) { c.Recipients = []snowflake.ID{human} }},
		{"replacement", dmHuman, func(c *sdk.ChannelInfo) { c.Recipients = []snowflake.ID{other} }},
		{"bot class", dmBot, func(c *sdk.ChannelInfo) { c.BotDM = false }},
		{"app reassignment", general, func(c *sdk.ChannelInfo) { c.ApplicationID = 800 }},
		{"voice assignment", lobby, func(c *sdk.ChannelInfo) { c.ApplicationID = 700 }},
		{"voice reassignment", lobby, func(c *sdk.ChannelInfo) { c.ApplicationID = 800 }},
		{"voice removal", lobby, func(c *sdk.ChannelInfo) { c.ApplicationID = 0 }},
		{"thread move", thPub, func(c *sdk.ChannelInfo) { c.ParentID = lobby }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			before := h.d.st.infos[tc.id]
			if tc.id == general {
				before.Type, before.ApplicationID = discord.ChannelGuildApp, 700
				h.d.st.infos[tc.id] = before
			}
			if tc.id == lobby {
				before.Type = discord.ChannelGuildVoice
				if tc.name != "voice assignment" {
					before.ApplicationID = 700
				}
				h.d.st.infos[tc.id] = before
			}
			after := before
			tc.change(&after)
			cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{tc.id: {Read: Allow, Write: Ask}}}))
			args := sendIn{ChannelID: tc.id.String(), Content: "review this"}
			ask := func() approval.Request {
				t.Helper()
				out, failed := callTool(t, cs, "send_message", args)
				if !failed || !strings.Contains(out, "approval") || strings.Contains(out, "recipient_ids") || len(h.d.sent("POST")) != 0 {
					t.Fatalf("expected a private approval prompt, got %s", out)
				}
				pending := h.ext.broker.Pending("")
				if len(pending) != 1 {
					t.Fatalf("pending approvals = %d", len(pending))
				}
				return pending[0]
			}
			first := ask()
			h.d.st.infos[tc.id] = after
			h.reject("approvals.decide", decideArgs{ID: first.ID, Approve: true})
			h.call("approvals.decide", decideArgs{ID: first.ID})
			second := ask()
			h.call("approvals.decide", decideArgs{ID: second.ID, Approve: true})
			h.d.st.infos[tc.id] = before
			if _, failed := callTool(t, cs, "send_message", args); !failed || len(h.d.sent("POST")) != 0 {
				t.Fatal("an unused approval followed a changed audience")
			}
			third := ask()
			h.call("approvals.decide", decideArgs{ID: third.ID, Approve: true})
			if out, failed := callTool(t, cs, "send_message", args); failed || len(h.d.sent("POST")) != 1 {
				t.Fatalf("fresh approval failed: %s", out)
			}
		})
	}
}

func TestGroupApprovalOrderAndPrivacy(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{groupDM: {Read: Allow, Write: Ask}}}))
	args := sendIn{ChannelID: groupDM.String(), Content: "hello"}
	if _, failed := callTool(t, cs, "send_message", args); !failed {
		t.Fatal("expected approval")
	}
	req := h.ext.broker.Pending("")[0]
	var snapshot struct {
		Destination channelDestination `json:"destination"`
	}
	if json.Unmarshal(req.Arguments, &snapshot) != nil || !slices.Equal(snapshot.Destination.Recipients, []snowflake.ID{human, other}) {
		t.Fatalf("wrong recipients in prompt: %s", req.Arguments)
	}
	c := h.d.st.infos[groupDM]
	c.Recipients = []snowflake.ID{other, me, human}
	h.d.st.infos[groupDM] = c
	h.call("approvals.decide", decideArgs{ID: req.ID, Approve: true})
	if out, failed := callTool(t, cs, "send_message", args); failed {
		t.Fatalf("same audience after reordering: %s", out)
	}
	posts := h.d.sent("POST")
	if len(posts) != 1 || strings.Contains(string(posts[0].Body), "recipient_ids") || !strings.Contains(string(posts[0].Body), `"content":"hello"`) {
		t.Fatalf("unexpected Discord body: %+v", posts)
	}
	for _, entry := range h.ext.audit.Recent(20, "") {
		if entry.Kind == audit.KindApproval {
			if string(entry.Arguments) != string(approval.Canonical(raw(args))) {
				t.Errorf("unexpected audit fields: %s", entry.Arguments)
			}
			return
		}
	}
	t.Fatal("approval missing from local audit")
}

func (h *harness) approveAfter(change func()) {
	h.ext.hold = 5 * time.Second
	h.onEmit(func(ev sdktest.Emitted) {
		var r approval.Request
		if ev.Event != "approval" || json.Unmarshal(ev.Payload, &r) != nil || r.Status != approval.Pending {
			return
		}
		change()
		if _, err := h.ext.broker.Decide(r.ID, true, "reviewer"); err != nil {
			h.t.Error(err)
		}
	})
}

func TestApprovalRechecksLiveAudience(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{groupDM: {Read: Allow, Write: Ask}}}))
	h.approveAfter(func() {
		c := h.d.st.infos[groupDM]
		c.Recipients = []snowflake.ID{bot, human}
		h.d.st.infos[groupDM] = c
	})
	out, failed := callTool(t, cs, "start_typing", channelIn{ChannelID: groupDM.String()})
	if !failed || !strings.Contains(out, "destination changed") || len(h.d.sent("POST")) != 0 {
		t.Fatalf("typing after an audience change: %s", out)
	}
}

func TestAppChannelFollowsServerAndCurrentAssignment(t *testing.T) {
	for _, kind := range []int{discord.ChannelGuildApp, discord.ChannelGuildVoice} {
		t.Run(strconv.Itoa(kind), func(t *testing.T) { checkAssignedChannel(t, kind) })
	}
}

func checkAssignedChannel(t *testing.T, kind int) {
	t.Helper()
	h := newHarness(t)
	c := h.d.st.infos[general]
	c.Type, c.ApplicationID = kind, 700
	h.d.st.infos[general] = c
	cs := h.session(h.token(Policy{Classes: map[Class]Rule{ClassBotDMs: {Read: Deny}}}))
	for name, args := range map[string]any{"list_channels": guildIn{GuildID: gAlpha.String()}, "get_channel": channelIn{ChannelID: general.String()}} {
		if out, failed := callTool(t, cs, name, args); failed || !strings.Contains(out, `"application_id":"700"`) {
			t.Errorf("%s omitted assigned application: %s", name, out)
		}
	}
	c.Public = false
	h.d.st.infos[general] = c
	if out, failed := callTool(t, cs, "get_channel", channelIn{ChannelID: general.String()}); !failed || out != "channel not found" {
		t.Fatalf("private app room: %s", out)
	}
}

func TestApprovalRequiresKnownDestination(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{dmHuman: {Read: Allow, Write: Ask}, general: {Write: Ask}}}))
	for _, info := range []sdk.ChannelInfo{
		{ID: general, Type: discord.ChannelGuildApp, GuildID: gAlpha, Public: true},
		{ID: dmHuman, Type: discord.ChannelDM, DM: true, Recipients: []snowflake.ID{me}},
		{ID: dmHuman, Type: discord.ChannelDM, DM: true, Recipients: []snowflake.ID{human, other}},
	} {
		h.d.st.infos[info.ID] = info
		out, failed := callTool(t, cs, "send_message", sendIn{ChannelID: info.ID.String(), Content: "not sent"})
		if !failed || !strings.Contains(out, "cannot confirm") || len(h.ext.broker.Pending(""))+len(h.d.sent("POST")) != 0 {
			t.Fatalf("unresolved destination: %s", out)
		}
	}
}

func TestGuildParticipationRejectsNewAndHeldWrites(t *testing.T) {
	for _, channel := range []snowflake.ID{general, thPub, 900} {
		t.Run(channel.String(), func(t *testing.T) {
			h := newHarness(t)
			h.archive()
			connect := func(mode Mode) *mcp.ClientSession {
				t.Helper()
				cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{channel: {Write: mode}}}))
				if channel != 900 {
					return cs
				}
				if out, failed := callTool(t, cs, "list_threads", threadsIn{ChannelID: "111", Archived: true}); failed {
					t.Fatal(out)
				}
				return cs
			}
			cs := connect(Ask)
			args := sendIn{ChannelID: channel.String(), Content: "not sent"}
			if out, failed := callTool(t, cs, "send_message", args); !failed || len(h.ext.broker.Pending("")) != 1 {
				t.Fatalf("expected consent prompt: %s", out)
			}
			req := h.ext.broker.Pending("")[0]
			info := h.d.st.infos[general]
			info.ParticipationDenied = true
			h.d.st.infos[general] = info
			h.reject("approvals.decide", decideArgs{ID: req.ID, Approve: true})
			h.call("approvals.decide", decideArgs{ID: req.ID})
			for mode, agent := range map[Mode]*mcp.ClientSession{Ask: cs, Allow: connect(Allow)} {
				if out, failed := callTool(t, agent, "send_message", args); !failed || out != "this token has no write access to the channel" {
					t.Fatalf("%s: wrong refusal: %s", mode, out)
				}
				if out, failed := callTool(t, agent, "read_messages", readMessagesIn{ChannelID: channel.String()}); failed || !strings.Contains(out, "hello") {
					t.Fatalf("lost authorized history: %s", out)
				}
			}
			if len(h.d.sent("POST")) != 0 || len(h.ext.broker.Pending("")) != 0 {
				t.Fatal("blocked write was sent or prompted")
			}
		})
	}
}

func TestApprovalRechecksGuildParticipation(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{general: {Write: Ask}}}))
	h.approveAfter(func() {
		c := h.d.st.infos[general]
		c.ParticipationDenied = true
		h.d.st.infos[general] = c
	})
	out, failed := callTool(t, cs, "start_typing", channelIn{ChannelID: general.String()})
	if !failed || !strings.Contains(out, "channel access changed") || len(h.d.sent("POST")) != 0 {
		t.Fatalf("typing after participation was revoked: %s", out)
	}
}

func TestPendingDMRejectsNewAndHeldWrites(t *testing.T) {
	h := newHarness(t)
	args := sendIn{ChannelID: dmBot.String(), Content: "not sent"}
	ask := h.session(h.token(Policy{Channels: map[snowflake.ID]Rule{dmBot: {Write: Ask}}}))
	if _, failed := callTool(t, ask, "send_message", args); !failed || len(h.ext.broker.Pending("")) != 1 {
		t.Fatal("missing consent prompt before the channel changed")
	}
	held := h.ext.broker.Pending("")[0]
	info := h.d.st.infos[dmBot]
	info.PendingRequest = true
	h.d.st.infos[dmBot] = info
	h.reject("approvals.decide", decideArgs{ID: held.ID, Approve: true})
	h.call("approvals.decide", decideArgs{ID: held.ID})
	for _, mode := range []Mode{Allow, Ask} {
		p := Policy{Channels: map[snowflake.ID]Rule{dmBot: {Read: Allow, Write: mode}}}
		cs := h.session(h.token(p))
		if _, failed := callTool(t, cs, "send_message", args); !failed || len(h.d.sent("POST"))+len(h.ext.broker.Pending("")) != 0 {
			t.Fatalf("%s could accept or prompt for a request", mode)
		}
		if out, failed := callTool(t, cs, "read_messages", readMessagesIn{ChannelID: dmBot.String()}); failed || !strings.Contains(out, "hello") {
			t.Fatalf("unrestricted bot history: %s", out)
		}
	}
}

func TestSystemDMReadOnly(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	c := h.d.st.infos[dmHuman]
	p := Policy{Channels: map[snowflake.ID]Rule{dmHuman: {Read: Allow, Write: Ask}}}
	cs := h.session(h.token(p))
	args := sendIn{ChannelID: dmHuman.String(), Content: "not sent"}
	if _, failed := callTool(t, cs, "send_message", args); !failed || len(h.ext.broker.Pending("")) != 1 {
		t.Fatal("expected an approval before Discord identified the recipient")
	}
	pending := h.ext.broker.Pending("")[0]
	c.SystemDM = true
	h.d.st.infos[dmHuman] = c
	h.reject("approvals.decide", decideArgs{ID: pending.ID, Approve: true})
	h.call("approvals.decide", decideArgs{ID: pending.ID})
	if _, failed := callTool(t, cs, "send_message", args); !failed || len(h.d.sent("POST"))+len(h.ext.broker.Pending("")) != 0 {
		t.Fatal("a channel override allowed a write or prompt in an official DM")
	}
	defaults := h.session(h.token(Policy{}))
	for name, in := range map[string]any{
		"get_channel":            channelIn{ChannelID: dmHuman.String()},
		"read_messages":          readMessagesIn{ChannelID: dmHuman.String()},
		"debug_inspect_resource": inspectIn{Kind: "channel", IDs: []string{dmHuman.String()}},
	} {
		if out, failed := callTool(t, defaults, name, in); !failed || !strings.Contains(out, "not found") {
			t.Errorf("default %s disclosed official messages: %s", name, out)
		}
	}
	read := Policy{DenyByDefault: true, Classes: map[Class]Rule{ClassSystemDMs: {Read: Allow}}}
	reader := h.session(h.token(read))
	if out, failed := callTool(t, reader, "list_dms", noInput{}); failed || !strings.Contains(out, `"id":"300"`) || strings.Contains(out, `"id":"301"`) {
		t.Fatalf("read-only notice scope: %s", out)
	}
	read.Channels = map[snowflake.ID]Rule{dmHuman: {Read: Deny}}
	if out, failed := callTool(t, h.session(h.token(read)), "get_channel", channelIn{ChannelID: dmHuman.String()}); !failed || out != "channel not found" {
		t.Fatalf("notice-specific deny: %s", out)
	}
}

func TestPrivateChannelIgnoresServerGrants(t *testing.T) {
	h := newHarness(t)
	h.startDebug()
	c := h.d.st.infos[dmHuman]
	c.GuildID, c.ParentID = gAlpha, catA
	h.d.st.infos[dmHuman] = c
	h.d.st.lookups[lookupKey(sdk.EntityChannel, dmHuman)] = json.RawMessage(`{"id":"300","type":1,"guild_id":"100","parent_id":"110","name":"private interview"}`)
	grant := Rule{Read: Allow, Write: Allow}
	policy := Policy{Guilds: map[snowflake.ID]Rule{gAlpha: grant}, Channels: map[snowflake.ID]Rule{catA: grant}}
	cs := h.session(h.token(policy))
	inspect := inspectIn{Kind: "channel", IDs: []string{dmHuman.String()}}
	for name, args := range map[string]any{
		"get_channel": channelIn{ChannelID: dmHuman.String()}, "read_messages": readMessagesIn{ChannelID: dmHuman.String()},
		"debug_inspect_resource": inspect, "send_message": sendIn{ChannelID: dmHuman.String(), Content: "no"},
	} {
		if out, failed := callTool(t, cs, name, args); !failed || out != "channel not found" {
			t.Errorf("%s with only server access: %s", name, out)
		}
	}
	if len(h.d.sent("GET"))+len(h.d.sent("POST")) > 0 {
		t.Fatal("server grant reached the DM transport")
	}
	policy.Channels[dmHuman] = Rule{Read: Allow}
	cs = h.session(h.token(policy))
	if out, failed := callTool(t, cs, "list_channels", guildIn{GuildID: gAlpha.String()}); failed || strings.Contains(out, "private interview") {
		t.Fatalf("server list mixed in a private channel: %s", out)
	}
	for name, args := range map[string]any{"debug_inspect_resource": inspect, "get_channel": channelIn{ChannelID: dmHuman.String()}} {
		if out, failed := callTool(t, cs, name, args); failed || strings.Contains(out, "guild_id") || !strings.Contains(out, "private interview") {
			t.Errorf("%s with a direct grant: %s", name, out)
		}
	}
}

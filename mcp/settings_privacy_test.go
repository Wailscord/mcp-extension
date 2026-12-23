package mcp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/Wailscord/app/sdk/discord"
)

func TestManagedSettingsWrites(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{Classes: map[Class]Rule{ClassSettings: {Write: Allow}}}))
	edit := func(section, field string, value any, allowed bool) {
		t.Helper()
		before := len(h.d.sent("PATCH"))
		in := settingsIn{UserSettings: map[string]any{section: map[string]any{field: value}}, GuildID: "100", GuildSettings: map[string]any{"muted": true}}
		out, failed := callTool(t, cs, "update_settings", in)
		if allowed {
			if failed || len(h.d.sent("PATCH")) != before+2 {
				t.Fatalf("allowed %s.%s: %s", section, field, out)
			}
		} else if !failed || !strings.Contains(out, errRestrictedSetting.Error()) || len(h.d.sent("PATCH")) != before {
			t.Fatalf("restricted %s.%s: %s", section, field, out)
		}
	}
	for _, key := range []string{"defaultGuildsRestricted", "default_guilds_restricted_v2", "defaultMessageRequestRestricted", "dropsOptedOut", "quests_3p_data_opted_out"} {
		edit("privacy", key, false, false)
	}
	edit("privacy", "friendSourceFlags", 0, false)
	edit("privacy", "friend_source_flags", nil, false)
	edit("textAndImages", "explicitContentSettings", nil, false)
	edit("text_and_images", "gore_content_settings", map[string]any{}, false)
	edit("textAndImages", "explicit_content_filter", 0, false)
	edit("privacy", "restrictedGuildIds", []string{"100"}, true)
	edit("privacy", "message_request_restricted_guild_ids", []string{"100"}, true)
	edit("privacy", "hideFriendRequestNotes", false, true)
	edit("text_and_images", "inline_embed_media", true, true)
	h.d.st.restrictions.FamilyUnlocked = true
	edit("safetySettings", "subscriptionPurchasesAllowed", true, false)
	edit("safety_settings", "spending_limit_settings", nil, false)
	edit("privacy", "friendSourceFlags", 6, true)
	edit("privacy", "quests3pDataOptedOut", true, true)
	h.d.st.settings = json.RawMessage(`{"privacy":{"dropsOptedOut":true}}`)
	edit("privacy", "quests3pDataOptedOut", false, false)
	h.d.st.restrictions.AdsDisabled = true
	edit("privacy", "drops_opted_out", false, false)
}

func TestRegionalSettingsWrites(t *testing.T) {
	h := newHarness(t)
	cs := h.session(h.token(Policy{Classes: map[Class]Rule{ClassSettings: {Write: Allow}}}))
	h.d.st.settings = json.RawMessage(`{"privacy":{"messageRequestRestrictedGuildIds":["100"]}}`)
	edit := func(patch string, allowed bool) {
		t.Helper()
		var in settingsIn
		if err := json.Unmarshal([]byte(`{"user_settings":`+patch+`}`), &in); err != nil {
			t.Fatal(err)
		}
		before := len(h.d.sent("PATCH"))
		out, failed := callTool(t, cs, "update_settings", in)
		if allowed == failed || (len(h.d.sent("PATCH")) > before) != allowed || failed && !strings.Contains(out, errRestrictedSetting.Error()) {
			t.Fatalf("edit %s, allowed %v: %s", patch, allowed, out)
		}
	}
	h.d.st.restrictions = discord.SettingsRestrictions{FamilyUnlocked: true, VerifyRequests: true, VerifyMedia: true}
	edit(`{"privacy":{"messageRequestRestrictedGuildIds":["100","200"]}}`, false)
	edit(`{"privacy":{"messageRequestRestrictedGuildIds":[]}}`, true)
	edit(`{"privacy":{"defaultMessageRequestRestricted":true}}`, false)
	edit(`{"privacy":{"default_message_request_restricted":false}}`, true)
	edit(`{"text_and_images":{"explicit_content_settings":{"explicit_content_friend_dm":"BLOCK"}}}`, false)
	edit(`{"textAndImages":{"goreContentSettings":{"goreContentGuilds":"BLUR","goreContentFriendDm":"BLOCK","goreContentNonFriendDm":"BLUR"}}}`, true)
	const show = `{"textAndImages":{"explicitContentSettings":{"explicitContentGuilds":"BLUR","explicitContentFriendDm":"SHOW","explicitContentNonFriendDm":"BLOCK"}}}`
	edit(show, false)
	h.d.st.restrictions = discord.SettingsRestrictions{FamilyUnlocked: true, TeenMedia: true, ForceRequests: true}
	edit(show, false)
	edit(`{"privacy":{"messageRequestRestrictedGuildIds":[]}}`, false)
	h.d.st.restrictions = discord.SettingsRestrictions{FamilyUnlocked: true}
	edit(show, true)
}

func TestManagedSettingsApprovalAndQueue(t *testing.T) {
	h := newHarness(t)
	h.setDiscord(queuedSettings{h.d, func() { h.d.st.restrictions.FamilyUnlocked = false }})
	cs := h.session(h.token(Policy{Classes: map[Class]Rule{ClassSettings: {Write: Ask}}}))
	in := settingsIn{UserSettings: map[string]any{"privacy": map[string]any{"friendSourceFlags": 14}}}
	if out, failed := callTool(t, cs, "update_settings", in); !failed || len(h.ext.broker.Pending("")) != 0 {
		t.Fatalf("managed settings offered for approval: %s", out)
	}
	h.d.st.restrictions.FamilyUnlocked = true
	out, failed := callTool(t, cs, "update_settings", in)
	pending := h.ext.broker.Pending("")
	if !failed || len(pending) != 1 {
		t.Fatalf("expected an approval: %s", out)
	}
	h.call("approvals.decide", map[string]any{"id": pending[0].ID, "approve": true})
	if out, failed := callTool(t, cs, "update_settings", in); !failed || !strings.Contains(out, errRestrictedSetting.Error()) || len(h.d.sent("PATCH")) != 0 {
		t.Fatalf("approval ignored a new guardian while waiting: %s", out)
	}
}

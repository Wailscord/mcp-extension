package mcp

import (
	"errors"
	"slices"

	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/settingsproto"
)

var errRestrictedSetting = errors.New("this setting cannot be changed through MCP right now; check your privacy and Family Center settings in the client")

type protectedEdit struct {
	parentOnly, family, ads, thirdParty bool
	defaultRequests, serverRequests     bool
	legacy, explicit, gore              bool
}

func protectedFields(settings map[string]any) protectedEdit {
	var edit protectedEdit
	for section, value := range settings {
		fields, ok := value.(map[string]any)
		if !ok {
			return protectedEdit{parentOnly: true}
		}
		for key := range fields {
			switch section {
			case "safetySettings", "safety_settings":
				switch key {
				case "spendingLimitSettings", "spending_limit_settings", "subscriptionPurchasesAllowed", "subscription_purchases_allowed",
					"dmFriendsOnlyOverride", "dm_friends_only_override", "profileVisibilityOverride", "profile_visibility_override":
					edit.parentOnly = true
				}
			case "privacy":
				switch key {
				case "friendSourceFlags", "friend_source_flags", "defaultGuildsRestricted", "default_guilds_restricted", "defaultGuildsRestrictedV2", "default_guilds_restricted_v2":
					edit.family = true
				case "dropsOptedOut", "drops_opted_out":
					edit.ads = true
				case "quests3pDataOptedOut", "quests_3p_data_opted_out":
					edit.thirdParty = true
				case "defaultMessageRequestRestricted", "default_message_request_restricted":
					edit.defaultRequests = true
				case "messageRequestRestrictedGuildIds", "message_request_restricted_guild_ids":
					edit.serverRequests = true
				}
			case "textAndImages", "text_and_images":
				switch key {
				case "explicitContentFilter", "explicit_content_filter":
					edit.legacy = true
				case "explicitContentSettings", "explicit_content_settings":
					edit.explicit = true
				case "goreContentSettings", "gore_content_settings":
					edit.gore = true
				}
			}
		}
	}
	return edit
}

func (e protectedEdit) allowed(r discord.SettingsRestrictions, patch, current *settingsproto.PreloadedUserSettings) bool {
	if !r.FamilyUnlocked && (e.family || e.ads || e.thirdParty || e.defaultRequests || e.legacy || e.explicit || e.gore) {
		return false
	}
	before, next := current.GetPrivacy(), patch.GetPrivacy()
	if (e.ads || e.thirdParty) && r.AdsDisabled || e.thirdParty && (before.GetDropsOptedOut().GetValue() || next.GetDropsOptedOut().GetValue()) {
		return false
	}
	if (e.defaultRequests || e.serverRequests) && r.ForceRequests {
		return false
	}
	if r.VerifyRequests {
		if e.defaultRequests && next.GetDefaultMessageRequestRestricted().GetValue() {
			return false
		}
		for _, id := range next.GetMessageRequestRestrictedGuildIds() {
			if !slices.Contains(before.GetMessageRequestRestrictedGuildIds(), id) {
				return false
			}
		}
	}
	if !r.TeenMedia && !r.VerifyMedia {
		return true
	}
	if e.legacy {
		return false
	}
	if e.explicit {
		v := patch.GetTextAndImages().GetExplicitContentSettings()
		if !protectedMedia(v.GetExplicitContentGuilds(), v.GetExplicitContentFriendDm(), v.GetExplicitContentNonFriendDm()) {
			return false
		}
	}
	if e.gore {
		v := patch.GetTextAndImages().GetGoreContentSettings()
		if !protectedMedia(v.GetGoreContentGuilds(), v.GetGoreContentFriendDm(), v.GetGoreContentNonFriendDm()) {
			return false
		}
	}
	return true
}

func protectedMedia(servers, friends, others settingsproto.ExplicitContentRedaction) bool {
	const blur, block = settingsproto.ExplicitContentRedaction_BLUR, settingsproto.ExplicitContentRedaction_BLOCK
	return servers == blur && (friends == blur || friends == block) && (others == blur || others == block)
}

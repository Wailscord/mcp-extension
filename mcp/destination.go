package mcp

import (
	"encoding/json"
	"slices"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/snowflake"
)

type channelDestination struct {
	ID            snowflake.ID   `json:"id"`
	Type          int            `json:"type"`
	GuildID       snowflake.ID   `json:"guild_id,omitzero"`
	ParentID      snowflake.ID   `json:"parent_id,omitzero"`
	ApplicationID snowflake.ID   `json:"application_id,omitzero"`
	BotDM         bool           `json:"bot_dm,omitempty"`
	Recipients    []snowflake.ID `json:"recipient_ids,omitempty"`
}

type reviewedAction struct {
	Destination channelDestination `json:"destination"`
	Action      any                `json:"action"`
}

func destination(info sdk.ChannelInfo, account snowflake.ID) (channelDestination, bool) {
	if info.SystemDM || info.PendingRequest || info.ParticipationDenied {
		return channelDestination{}, false
	}
	switch info.Type {
	case discord.ChannelDM, discord.ChannelGroupDM:
		ids := make([]snowflake.ID, 0, len(info.Recipients))
		for _, id := range info.Recipients {
			if id != account {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 || info.DM && len(ids) != 1 {
			return channelDestination{}, false
		}
		slices.Sort(ids)
		return channelDestination{ID: info.ID, Type: info.Type, BotDM: info.BotDM, Recipients: ids}, ids[0] != 0
	}
	d := channelDestination{ID: info.ID, Type: info.Type, GuildID: info.GuildID}
	if info.Thread {
		d.ParentID = info.ParentID
	}
	d.ApplicationID = info.AppBinding().ApplicationID
	if info.Type == discord.ChannelGuildApp && d.ApplicationID == 0 {
		return channelDestination{}, false
	}
	return d, d.GuildID != 0
}

func (d channelDestination) matches(info sdk.ChannelInfo, account snowflake.ID) bool {
	now, ok := destination(info, account)
	return ok && d.ID == now.ID && d.Type == now.Type && d.ApplicationID == now.ApplicationID && d.GuildID == now.GuildID &&
		d.ParentID == now.ParentID && d.BotDM == now.BotDM && slices.Equal(d.Recipients, now.Recipients)
}

func currentDestination(st sdk.State, account snowflake.ID, args json.RawMessage) bool {
	var review struct {
		Destination *channelDestination `json:"destination"`
	}
	if json.Unmarshal(args, &review) != nil {
		return false
	}
	d := review.Destination
	if d == nil {
		return true
	}
	info, ok := st.ChannelInfo(d.ID)
	if d.ParentID != 0 {
		parent, found := st.ChannelInfo(d.ParentID)
		if !found || parent.ViewDenied || parent.ParticipationDenied || parent.GuildID != d.GuildID ||
			parent.DM || parent.GroupDM || parent.Thread || parent.Type == discord.ChannelGuildCategory {
			return false
		}
		if !ok {
			return true
		}
		if info.GuildID == 0 {
			info.GuildID = parent.GuildID
		}
	}
	return ok && !info.ViewDenied && d.matches(info, account)
}

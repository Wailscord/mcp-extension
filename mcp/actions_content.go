package mcp

import (
	"context"
	"errors"

	"github.com/Wailscord/app/sdk/snowflake"
)

var emojiKeep = []string{"id", "name", "animated", "available", "roles"}
var stickerKeep = []string{"id", "name", "description", "tags", "available"}
var soundKeep = []string{"sound_id", "name", "volume", "emoji_id", "emoji_name", "available"}

func soundFields() []param {
	volume := field("volume", "volume from 0 to 1", "number")
	return []param{volume, id("emoji_id", "custom emoji ID").orNull(), text("emoji_name", "Unicode emoji", 40).orNull()}
}

var expressionActions = []action{
	{name: "create_emoji", title: "Create emoji", about: "Adds a custom emoji to a server.", area: AreaExpressions, class: write, on: onServerManage, method: "POST",
		path: "/guilds/{guild_id}/emojis", reason: true, keep: emojiKeep,
		params: []param{text("name", "emoji name", 32).req(), image("image", "picture of at most 256 KB").req(), ids("roles", "only these roles can use it")}},
	{name: "edit_emoji", title: "Edit emoji", about: "Renames an emoji or limits who can use it.", area: AreaExpressions, class: write, on: onServerManage, method: "PATCH",
		path: "/guilds/{guild_id}/emojis/{emoji_id}", reason: true, keep: emojiKeep,
		params: []param{pathID("emoji_id", "emoji ID"), text("name", "emoji name", 32), ids("roles", "only these roles can use it, empty for everyone")}},
	{name: "delete_emoji", title: "Delete emoji", about: "Deletes a custom emoji.", area: AreaExpressions, class: destructive, on: onServerManage, method: "DELETE",
		path: "/guilds/{guild_id}/emojis/{emoji_id}", reason: true, params: []param{pathID("emoji_id", "emoji ID")}},
	{name: "edit_sticker", title: "Edit sticker", about: "Changes the name, description or related emoji of a sticker.", area: AreaExpressions, class: write, on: onServerManage, method: "PATCH",
		path: "/guilds/{guild_id}/stickers/{sticker_id}", reason: true, keep: stickerKeep,
		params: []param{pathID("sticker_id", "sticker ID"), text("name", "sticker name", 30), text("description", "description", 100), text("tags", "related emoji", 200)}},
	{name: "delete_sticker", title: "Delete sticker", about: "Deletes a sticker.", area: AreaExpressions, class: destructive, on: onServerManage, method: "DELETE",
		path: "/guilds/{guild_id}/stickers/{sticker_id}", reason: true, params: []param{pathID("sticker_id", "sticker ID")}},
	{name: "create_sound", title: "Create soundboard sound", about: "Adds a sound to a server's Soundboard.", area: AreaExpressions, class: write, on: onServerManage, method: "POST",
		path: "/guilds/{guild_id}/soundboard-sounds", reason: true, keep: soundKeep,
		params: append([]param{text("name", "sound name", 32).req(), image("sound", "MP3 or OGG of at most 5 seconds and 512 KB").req()}, soundFields()...)},
	{name: "edit_sound", title: "Edit soundboard sound", about: "Changes a sound's name, volume or emoji.", area: AreaExpressions, class: write, on: onServerManage, method: "PATCH",
		path: "/guilds/{guild_id}/soundboard-sounds/{sound_id}", reason: true, keep: soundKeep,
		params: append([]param{pathID("sound_id", "sound ID"), text("name", "sound name", 32)}, soundFields()...)},
	{name: "delete_sound", title: "Delete soundboard sound", about: "Deletes a sound.", area: AreaExpressions, class: destructive, on: onServerManage, method: "DELETE",
		path: "/guilds/{guild_id}/soundboard-sounds/{sound_id}", reason: true, params: []param{pathID("sound_id", "sound ID")}},
	{name: "play_sound", title: "Play soundboard sound", about: "Plays a sound in the voice channel the user is connected to.", area: AreaVoice, class: write, on: onChannelWrite, method: "POST",
		path: "/channels/{channel_id}/send-soundboard-sound", params: []param{id("sound_id", "sound ID").req(), id("source_guild_id", "server of the sound, if it is another one")}},
}

var eventKeep = []string{"id", "guild_id", "channel_id", "name", "description", "scheduled_start_time", "scheduled_end_time", "entity_type", "status", "entity_metadata"}

func eventFields(create bool) []param {
	name, start, kind := text("name", "event name", 100), text("scheduled_start_time", "ISO 8601 start time", 40), choice("entity_type", "1 Stage channel, 2 voice channel, 3 elsewhere", 1, 2, 3)
	if create {
		name, start, kind = name.req(), start.req(), kind.req()
	}
	return []param{name, text("description", "event description", 1000), start, text("scheduled_end_time", "ISO 8601 end time, required for an event elsewhere", 40), kind,
		id("channel_id", "Stage or voice channel, null for an event elsewhere").orNull().inServer(), text("location", "place of an event elsewhere", 100).at(aside), image("image", "cover picture").orNull()}
}

func eventLocation(_ context.Context, _ *session, c *call) error {
	if place := c.text("location"); place != "" {
		c.body["entity_metadata"] = map[string]string{"location": place}
	}
	return nil
}

var eventID = pathID("event_id", "event ID")

var eventActions = []action{
	{name: "create_event", title: "Create event", about: "Schedules a server event.", area: AreaEvents, class: write, on: onServerManage, method: "POST",
		path: "/guilds/{guild_id}/scheduled-events", reason: true, keep: eventKeep, params: eventFields(true),
		prepare: func(ctx context.Context, s *session, c *call) error {
			c.body["privacy_level"] = 2
			return eventLocation(ctx, s, c)
		}},
	{name: "edit_event", title: "Edit event", about: "Changes a server event, or starts, ends or cancels it with status.", area: AreaEvents, class: write, on: onServerManage, method: "PATCH",
		path: "/guilds/{guild_id}/scheduled-events/{event_id}", reason: true, keep: eventKeep, prepare: eventLocation,
		params: append([]param{eventID, choice("status", "2 start, 3 end, 4 cancel", 2, 3, 4)}, eventFields(false)...)},
	{name: "delete_event", title: "Delete event", about: "Deletes a server event.", area: AreaEvents, class: destructive, on: onServerManage, method: "DELETE",
		path: "/guilds/{guild_id}/scheduled-events/{event_id}", reason: true, params: []param{eventID}},
	{name: "follow_event", title: "Mark event as interesting", about: "Marks the user as interested in an event.", area: AreaEvents, class: write, on: onServerWrite, method: "PUT",
		path: "/guilds/{guild_id}/scheduled-events/{event_id}/users/@me", params: []param{eventID}},
	{name: "unfollow_event", title: "Unmark event", about: "Takes back the user's interest in an event.", area: AreaEvents, class: write, on: onServerWrite, method: "DELETE",
		path: "/guilds/{guild_id}/scheduled-events/{event_id}/users/@me", params: []param{eventID}},
	{name: "list_event_users", title: "List interested members", about: "Lists who is interested in an event.", area: AreaEvents, class: read, on: onServerRead, method: "GET",
		path: "/guilds/{guild_id}/scheduled-events/{event_id}/users", keep: []string{"user", "user_id"},
		params: []param{eventID, whole("limit", "number of users, default 100", 1, 100).at(inQuery).or("100"), id("after", "return users after this user ID").at(inQuery)}},
}

var inviteKeep = []string{"code", "guild", "channel", "inviter", "uses", "max_uses", "max_age", "temporary", "created_at", "expires_at", "approximate_member_count", "approximate_presence_count"}

var inviteActions = []action{
	{name: "list_invites", title: "List invites", about: "Lists the active invites of a server.", area: AreaInvites, class: read, on: onServerManage, method: "GET",
		path: "/guilds/{guild_id}/invites", keep: []string{"code", "channel", "inviter", "uses", "max_uses", "max_age", "temporary", "created_at", "expires_at"}},
	{name: "create_invite", title: "Create invite", about: "Creates an invite to a channel or group DM.", area: AreaInvites, class: write, on: onChannelWrite, method: "POST",
		path: "/channels/{channel_id}/invites", reason: true, keep: []string{"code", "expires_at", "max_uses"},
		params: []param{whole("max_age", "seconds until it expires, 0 for never, default 7 days", 0, 2592000), whole("max_uses", "number of uses, 0 for unlimited", 0, 100),
			flag("temporary", "guests leave when they disconnect, unless they get a role"), flag("unique", "never reuse a similar invite")}},
	{name: "delete_invite", title: "Delete invite", about: "Revokes an invite of a server.", area: AreaInvites, class: destructive, on: onServerManage, method: "DELETE",
		path: "/invites/{code}", reason: true, params: []param{code("invite code")}, prepare: ownedBy("/invites", "code", "code", "invite")},
	{name: "get_invite", title: "Look up invite", about: "Shows where an invite leads, with the member count.", area: AreaInvites, class: read, on: onAnything, method: "GET",
		path: "/invites/{code}", keep: inviteKeep, params: []param{code("invite code")},
		prepare: func(_ context.Context, _ *session, c *call) error { c.query.Set("with_counts", "true"); return nil }},
}

var webhookKeep = []string{"id", "type", "name", "channel_id", "application_id", "user", "url"}

var integrationActions = []action{
	{name: "list_webhooks", title: "List webhooks", about: "Lists the webhooks of a server. Anyone with a webhook URL can post through it.", area: AreaIntegrations, class: read,
		on: onServerManage, method: "GET", path: "/guilds/{guild_id}/webhooks", keep: webhookKeep},
	{name: "create_webhook", title: "Create webhook", about: "Creates a webhook in a channel and returns its URL. Anyone with the URL can post through it.", area: AreaIntegrations, class: write,
		on: onChannelManage, method: "POST", path: "/channels/{channel_id}/webhooks", reason: true, keep: webhookKeep, only: onlyServer,
		params: []param{text("name", "webhook name", 80).req(), image("avatar", "picture").orNull()}},
	{name: "edit_webhook", title: "Edit webhook", about: "Renames a webhook or moves it to another channel.", area: AreaIntegrations, class: write, on: onServerManage, method: "PATCH",
		path: "/webhooks/{webhook_id}", reason: true, keep: webhookKeep, prepare: ownedBy("/webhooks", "id", "webhook_id", "webhook"),
		params: []param{pathID("webhook_id", "webhook ID"), text("name", "webhook name", 80), image("avatar", "picture").orNull(), id("channel_id", "new channel").inServer()}},
	{name: "delete_webhook", title: "Delete webhook", about: "Deletes a webhook. Its URL stops working.", area: AreaIntegrations, class: destructive, on: onServerManage, method: "DELETE",
		path: "/webhooks/{webhook_id}", reason: true, prepare: ownedBy("/webhooks", "id", "webhook_id", "webhook"), params: []param{pathID("webhook_id", "webhook ID")}},
	{name: "list_integrations", title: "List integrations", about: "Lists the bots and other integrations of a server.", area: AreaIntegrations, class: read, on: onServerManage, method: "GET",
		path: "/guilds/{guild_id}/integrations", keep: []string{"id", "name", "type", "enabled", "application", "user", "scopes"}},
	{name: "remove_integration", title: "Remove integration", about: "Removes a bot or other integration from a server.", area: AreaIntegrations, class: destructive, on: onServerManage,
		method: "DELETE", path: "/guilds/{guild_id}/integrations/{integration_id}", reason: true, params: []param{pathID("integration_id", "integration ID")}},
}

var friendID = pathID("user_id", "user ID")

var friendActions = []action{
	{name: "send_friend_request", title: "Send friend request", about: "Sends a friend request to a username.", area: AreaFriends, class: write, on: onFriends, method: "POST",
		path: "/users/@me/relationships", params: []param{text("username", "exact username without @", 32).req()},
		prepare: func(_ context.Context, _ *session, c *call) error { c.body["discriminator"] = nil; return nil }},
	{name: "accept_friend_request", title: "Accept friend request", about: "Accepts a request, or sends one to a user ID.", area: AreaFriends, class: write, on: onFriends, method: "PUT",
		path: "/users/@me/relationships/{user_id}", params: []param{friendID}},
	{name: "remove_relationship", title: "Remove friend or unblock", about: "Removes a friend, declines or cancels a friend request, or unblocks a user.", area: AreaFriends, class: destructive,
		on: onFriends, method: "DELETE", path: "/users/@me/relationships/{user_id}", params: []param{friendID}},
	{name: "block_user", title: "Block user", about: "Blocks a user.", area: AreaFriends, class: destructive, on: onFriends, method: "PUT",
		path: "/users/@me/relationships/{user_id}", params: []param{friendID}, prepare: func(_ context.Context, _ *session, c *call) error { c.body["type"] = 2; return nil }},
	{name: "set_friend_nickname", title: "Set friend nickname", about: "Sets a nickname for a friend that only the user sees.", area: AreaFriends, class: write, on: onFriends, method: "PATCH",
		path: "/users/@me/relationships/{user_id}", params: []param{friendID, text("nickname", "nickname, null to remove", 32).orNull().req()}},
	{name: "set_note", title: "Set note", about: "Sets the user's private note about someone.", area: AreaFriends, class: write, on: onFriends, method: "PUT",
		path: "/users/@me/notes/{user_id}", params: []param{friendID, text("note", "note, empty to remove", 256).req()}},
	{name: "create_dm", title: "Open DM", about: "Opens a DM with one user, or a group DM with up to 9 friends. Writing in it needs access to that DM.", area: AreaFriends, class: write, on: onFriends,
		method: "POST", path: "/users/@me/channels", params: []param{ids("recipients", "user IDs").req()}, keep: []string{"id", "type", "name"}},
}

var membershipActions = []action{
	{name: "list_discovery_categories", title: "List discovery categories", about: "Lists the categories of Server Discovery for discover_servers.", area: AreaMembership, class: read,
		on: onAnything, method: "GET", path: "/discovery/categories", keep: []string{"id", "name"},
		prepare: func(_ context.Context, _ *session, c *call) error {
			c.query.Set("locale", "en-US")
			c.query.Set("primary_only", "false")
			return nil
		}},
	{name: "join_server", title: "Join server", about: "Joins a server with an invite code.", area: AreaMembership, class: write, on: onMembership, method: "POST",
		path: "/invites/{code}", params: []param{code("invite code")}, keep: []string{"code", "guild", "channel", "new_member"},
		prepare: func(_ context.Context, s *session, c *call) error { c.body["session_id"] = s.d.SessionID(); return nil }},
	{name: "leave_server", title: "Leave server", about: "Leaves a server.", area: AreaMembership, class: destructive, on: onMembership, method: "DELETE",
		path: "/users/@me/guilds/{guild_id}", params: []param{pathID("guild_id", "server ID")},
		prepare: func(_ context.Context, s *session, c *call) error {
			id, err := s.readGuild(c.text("guild_id"))
			if err != nil {
				return err
			}
			if s.st().lurking(id) {
				return errors.New("the user only previews this server. Use stop_preview")
			}
			c.body["lurking"] = false
			return nil
		}},
	{name: "create_server", title: "Create server", about: "Creates a server that the user owns.", area: AreaMembership, class: write, on: onMembership, method: "POST", path: "/guilds",
		params: []param{text("name", "server name", 100).req(), image("icon", "server icon").orNull(),
			shaped("channels", "channels to start with. Without it there is one text and one voice channel.",
				`{"type":"array","items":{"type":"object","required":["name"],"additionalProperties":false,"properties":{"id":{"type":"string"},"parent_id":{"type":"string"},"name":{"type":"string"},"type":{"type":"integer","enum":[0,2,4,5,13,15]}}}}`)},
		prepare: func(_ context.Context, _ *session, c *call) error {
			c.body["system_channel_id"] = nil
			if c.body["channels"] == nil {
				c.body["channels"] = []map[string]any{{"name": "general", "type": 0}, {"name": "General", "type": 2}}
			}
			return nil
		}, keep: []string{"id", "name", "owner_id"}},
}

var profileActions = []action{
	{name: "edit_account", title: "Edit display name or avatar", about: "Changes the user's display name or avatar everywhere.", area: AreaProfile, class: write, on: onProfile, method: "PATCH",
		path: "/users/@me", params: []param{text("global_name", "display name, null to remove", 32).orNull(), image("avatar", "avatar").orNull()}, keep: []string{"id", "username", "global_name", "avatar"}},
	{name: "edit_profile", title: "Edit profile", about: "Changes About Me, the pronouns or the color in the profile of the user.", area: AreaProfile, class: write, on: onProfile, method: "PATCH",
		path: "/users/@me/profile", params: []param{text("bio", "About Me", 190), text("pronouns", "pronouns", 40), whole("accent_color", "RGB color as a number", 0, 0xffffff).orNull()}},
	{name: "edit_server_profile", title: "Edit server profile", about: "Changes the user's own nickname or avatar in one server.", area: AreaProfile, class: write, on: onProfile, method: "PATCH",
		path: "/guilds/{guild_id}/members/@me", keep: []string{"nick", "avatar"}, prepare: ownServer,
		params: []param{pathID("guild_id", "server ID"), text("nick", "nickname, empty to remove", 32), image("avatar", "avatar in this server, needs Nitro").orNull()}},
	{name: "edit_server_about", title: "Edit server About Me", about: "Changes the user's About Me or pronouns in one server. About Me needs Nitro.", area: AreaProfile, class: write, on: onProfile, method: "PATCH",
		path: "/guilds/{guild_id}/profile/@me", prepare: ownServer,
		params: []param{pathID("guild_id", "server ID"), text("bio", "About Me", 190), text("pronouns", "pronouns", 40)}},
}

func ownServer(_ context.Context, s *session, c *call) error {
	_, err := s.readGuild(c.text("guild_id"))
	return err
}

var errNoCommand = errors.New("no app has that command here. Use list_commands")

type componentTarget struct {
	Type     int    `json:"type"`
	CustomID string `json:"custom_id"`
	Disabled bool   `json:"disabled"`

	Components []componentTarget `json:"components"`
	Accessory  *componentTarget  `json:"accessory"`
}

func findComponent(list []componentTarget, customID string) *componentTarget {
	for i := range list {
		if list[i].CustomID == customID {
			return &list[i]
		}
		if found := findComponent(list[i].Components, customID); found != nil {
			return found
		}
		if a := list[i].Accessory; a != nil && a.CustomID == customID {
			return a
		}
	}
	return nil
}

type rawMessage struct {
	ID            snowflake.ID      `json:"id"`
	ApplicationID snowflake.ID      `json:"application_id"`
	Flags         int               `json:"flags"`
	Components    []componentTarget `json:"components"`
	Author        struct {
		ID snowflake.ID `json:"id"`
	} `json:"author"`
}

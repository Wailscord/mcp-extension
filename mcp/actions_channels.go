package mcp

import (
	"context"
	"errors"
	"net/url"

	mcpframework "github.com/myoo-ai/mcp-framework"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
)

const (
	read        = mcpframework.Read
	write       = mcpframework.Write
	destructive = mcpframework.Destructive
)

func onlyDM(info sdk.ChannelInfo) error {
	if !info.DM && !info.GroupDM {
		return errors.New("channel is not a DM or group DM")
	}
	return nil
}

func onlyGroup(info sdk.ChannelInfo) error {
	if !info.GroupDM {
		return errors.New("channel is not a group DM")
	}
	return nil
}

func onlyThread(info sdk.ChannelInfo) error {
	if !info.Thread {
		return errors.New("channel is not a thread")
	}
	return nil
}

func onlyServer(info sdk.ChannelInfo) error {
	if info.GuildID.IsZero() {
		return errors.New("channel is not in a server")
	}
	return nil
}

var messageID = pathID("message_id", "message ID")

var messageActions = []action{
	{name: "pin_message", title: "Pin message", about: "Pins a message in its channel.", area: AreaMessages, class: write,
		on: onChannelWrite, method: "PUT", path: "/channels/{channel_id}/messages/pins/{message_id}", params: []param{messageID}, reason: true},
	{name: "unpin_message", title: "Unpin message", about: "Removes a pin. The message stays.", area: AreaMessages, class: write,
		on: onChannelWrite, method: "DELETE", path: "/channels/{channel_id}/messages/pins/{message_id}", params: []param{messageID}, reason: true},
	{name: "publish_message", title: "Publish announcement", about: "Sends a message of an announcement channel to the servers that follow it.",
		area: AreaMessages, class: write, on: onChannelWrite, method: "POST", path: "/channels/{channel_id}/messages/{message_id}/crosspost", params: []param{messageID}},
	{name: "mark_read", title: "Mark as read", about: "Marks a channel as read up to a message.", area: AreaMessages, class: write,
		on: onChannelWrite, method: "POST", path: "/channels/{channel_id}/messages/{message_id}/ack", params: []param{messageID},
		prepare: func(_ context.Context, _ *session, c *call) error { c.body["token"] = nil; return nil }},
	{name: "list_reactions", title: "List reactions", about: "Lists who reacted to a message with an emoji.", area: AreaMessages, class: read,
		on: onChannelHistory, method: "GET", path: "/channels/{channel_id}/messages/{message_id}/reactions/{emoji}",
		params: []param{messageID, text("emoji", "a Unicode emoji, or name:id for a custom emoji", 100).at(inPath).req(),
			whole("limit", "number of users, default 25", 1, 100).at(inQuery).or("25"), id("after", "return users after this user ID").at(inQuery)},
		keep: []string{"id", "username", "global_name", "bot"}},
	{name: "clear_reactions", title: "Clear reactions", about: "Removes everyone's reactions from a message, or only those with one emoji.", area: AreaMessages,
		class: destructive, on: onChannelManage, method: "DELETE", path: "/channels/{channel_id}/messages/{message_id}/reactions",
		params: []param{messageID, text("emoji", "a Unicode emoji, or name:id for a custom emoji", 100).at(aside)},
		prepare: func(_ context.Context, _ *session, c *call) error {
			if emoji := c.text("emoji"); emoji != "" {
				c.path += "/" + url.PathEscape(emoji)
			}
			return nil
		}},
	{name: "vote_poll", title: "Vote in poll", about: "Votes in a poll. An empty list takes the vote back.", area: AreaMessages, class: write,
		on: onChannelWrite, method: "PUT", path: "/channels/{channel_id}/polls/{message_id}/answers/@me",
		params: []param{messageID, shaped("answer_ids", "answer IDs from the poll", `{"type":"array","items":{"type":"integer"},"maxItems":10}`).req()}},
	{name: "end_poll", title: "End poll", about: "Ends a poll of the user before its time.", area: AreaMessages, class: destructive,
		on: onChannelWrite, method: "POST", path: "/channels/{channel_id}/polls/{message_id}/expire", params: []param{messageID}},
	{name: "close_dm", title: "Close DM", about: "Closes a DM, or leaves a group DM.", area: AreaMessages, class: destructive,
		on: onChannelWrite, method: "DELETE", path: "/channels/{channel_id}", only: onlyDM,
		params: []param{flag("silent", "leave a group without telling the others").at(inQuery)}},
	{name: "edit_group", title: "Edit group DM", about: "Changes a group DM's name or picture.", area: AreaMessages, class: write,
		on: onChannelWrite, method: "PATCH", path: "/channels/{channel_id}", only: onlyGroup,
		params: []param{text("name", "group name", 100), image("icon", "group picture").orNull()}},
	{name: "add_group_member", title: "Add to group DM", about: "Adds a friend to a group DM.", area: AreaMessages, class: write,
		on: onChannelWrite, method: "PUT", path: "/channels/{channel_id}/recipients/{user_id}", only: onlyDM, params: []param{pathID("user_id", "user ID")}},
	{name: "remove_group_member", title: "Remove from group DM", about: "Removes someone from a group DM the user owns.", area: AreaMessages, class: destructive,
		on: onChannelWrite, method: "DELETE", path: "/channels/{channel_id}/recipients/{user_id}", only: onlyGroup, params: []param{pathID("user_id", "user ID")}},
}

var threadActions = []action{
	{name: "edit_thread", title: "Edit thread", about: "Renames, archives, reopens or locks a thread or forum post, or changes its tags.", area: AreaThreads,
		class: write, on: onChannelWrite, method: "PATCH", path: "/channels/{channel_id}", only: onlyThread, reason: true,
		params: []param{text("name", "thread name", 100), flag("archived", "true closes the thread"), flag("locked", "only moderators can reopen it"),
			choice("auto_archive_duration", "minutes of inactivity before it closes", 60, 1440, 4320, 10080),
			whole("slowmode", "seconds between messages of one member", 0, 21600).as("rate_limit_per_user"),
			flag("invitable", "members can add others to a private thread"), ids("applied_tags", "tag IDs of a forum post")},
		keep: []string{"id", "name", "parent_id", "thread_metadata", "applied_tags"}},
	{name: "delete_thread", title: "Delete thread", about: "Deletes a thread or forum post with its messages. This cannot be undone.", area: AreaThreads,
		class: destructive, on: onChannelManage, method: "DELETE", path: "/channels/{channel_id}", only: onlyThread, reason: true},
	{name: "list_thread_members", title: "List thread members", about: "Lists who joined a thread.", area: AreaThreads, class: read,
		on: onChannelHistory, method: "GET", path: "/channels/{channel_id}/thread-members", keep: []string{"user_id", "join_timestamp"}},
}

func channelFields() []param {
	return []param{
		text("topic", "channel topic, or a forum's guidelines", 4096).orNull(), flag("nsfw", "age-restricted"),
		whole("slowmode", "seconds between messages of one member", 0, 21600).as("rate_limit_per_user"),
		id("parent_id", "category ID, or null for none").orNull().inServer(), whole("position", "sorting position", 0, 1000),
		whole("bitrate", "voice bitrate in bits per second", 8000, 384000), whole("user_limit", "voice member limit, 0 for none", 0, 10000),
		choice("default_auto_archive_duration", "default minutes before threads close", 60, 1440, 4320, 10080),
		whole("default_thread_slowmode", "slowmode of new threads in seconds", 0, 21600).as("default_thread_rate_limit_per_user"),
		choice("default_sort_order", "forum order: 0 recent activity, 1 creation date", 0, 1),
		choice("default_forum_layout", "forum view: 0 unset, 1 list, 2 gallery", 0, 1, 2),
		shaped("available_tags", "all tags of a forum. This replaces the old list, so repeat the tags to keep with their IDs.",
			`{"type":"array","maxItems":20,"items":{"type":"object","required":["name"],"additionalProperties":false,"properties":{
				"id":{"type":"string"},"name":{"type":"string","maxLength":20},"moderated":{"type":"boolean"},"emoji_id":{"type":["string","null"]},"emoji_name":{"type":["string","null"]}}}}`),
	}
}

var channelKeep = []string{"id", "type", "name", "guild_id", "parent_id", "position", "topic", "nsfw", "rate_limit_per_user", "bitrate", "user_limit", "available_tags"}

const overwriteSchema = `{"type":"array","items":{"type":"object","required":["id","type"],"additionalProperties":false,"properties":{
	"id":{"type":"string","description":"role or user ID. The server's ID stands for @everyone"},"type":{"type":"string","enum":["role","member"]},
	"allow":{"type":"array","items":{"type":"string"}},"deny":{"type":"array","items":{"type":"string"}}}}}`

func overwrites(name, about string) param {
	p := shaped(name, about+" Permissions are names such as VIEW_CHANNEL.", overwriteSchema)
	p.convert = func(v any) (any, error) {
		rows, _ := v.([]any)
		out := make([]any, len(rows))
		for i, row := range rows {
			fields, _ := row.(map[string]any)
			wire, err := overwriteBody(fields)
			if err != nil {
				return nil, err
			}
			out[i] = wire
		}
		return out, nil
	}
	return p
}

func overwriteBody(in map[string]any) (map[string]any, error) {
	allow, err := permissionBits(in["allow"])
	if err != nil {
		return nil, err
	}
	deny, err := permissionBits(in["deny"])
	if err != nil {
		return nil, err
	}
	kind := 0
	if in["type"] == "member" {
		kind = 1
	}
	return map[string]any{"id": in["id"], "type": kind, "allow": allow, "deny": deny}, nil
}

var channelActions = []action{
	{name: "create_channel", title: "Create channel", about: "Creates a channel or category in a server.", area: AreaChannels, class: write,
		on: onServerManage, method: "POST", path: "/guilds/{guild_id}/channels", reason: true, keep: channelKeep,
		params: append([]param{text("name", "channel name", 100).req(),
			choice("type", "0 text, 2 voice, 4 category, 5 announcement, 13 stage, 15 forum, 16 media. Default 0", 0, 2, 4, 5, 13, 15, 16),
			overwrites("permission_overwrites", "who may do what in the channel. Without it the category's permissions apply.")}, channelFields()...)},
	{name: "edit_channel", title: "Edit channel", about: "Changes a channel's or category's settings. Only the given fields change.", area: AreaChannels, class: write,
		on: onChannelManage, method: "PATCH", path: "/channels/{channel_id}", only: onlyServer, reason: true, keep: channelKeep,
		params: append([]param{text("name", "channel name", 100), choice("type", "converts between 0 text and 5 announcement", 0, 5)}, channelFields()...)},
	{name: "delete_channel", title: "Delete channel", about: "Deletes a channel or category with its messages. This cannot be undone.", area: AreaChannels, class: destructive,
		on: onChannelManage, method: "DELETE", path: "/channels/{channel_id}", only: onlyServer, reason: true},
	{name: "move_channels", title: "Move channels", about: "Reorders channels or moves them to another category.", area: AreaChannels, class: write,
		on: onServerManage, method: "PATCH", path: "/guilds/{guild_id}/channels", list: "channels", params: []param{roomList()}},
	{name: "set_channel_permissions", title: "Set channel permissions", about: "Sets what a role or member may do in a channel. Permissions in neither list follow the server.",
		area: AreaChannels, class: write, on: onChannelManage, method: "PUT", path: "/channels/{channel_id}/permissions/{overwrite_id}", only: onlyServer, reason: true,
		params: []param{pathID("overwrite_id", "role or user ID. The server's ID stands for @everyone"), choice("type", "what overwrite_id is", "role", "member").req().at(aside),
			permissions("allow", "permissions to allow").at(aside), permissions("deny", "permissions to deny").at(aside)},
		prepare: func(_ context.Context, _ *session, c *call) (err error) {
			c.body, err = overwriteBody(map[string]any{"id": c.in["overwrite_id"], "type": c.in["type"], "allow": c.in["allow"], "deny": c.in["deny"]})
			return err
		}},
	{name: "delete_channel_permissions", title: "Remove channel permissions", about: "Removes a role's or member's own permissions from a channel.", area: AreaChannels,
		class: destructive, on: onChannelManage, method: "DELETE", path: "/channels/{channel_id}/permissions/{overwrite_id}", only: onlyServer, reason: true,
		params: []param{pathID("overwrite_id", "role or user ID")}},
	{name: "follow_channel", title: "Follow channel", about: "Sends the published messages of an announcement channel to a channel of a server the user manages.", area: AreaChannels,
		class: write, on: onChannelManage, method: "POST", path: "/channels/{source_channel_id}/followers", only: onlyServer,
		params: []param{pathID("source_channel_id", "announcement channel to follow")},
		prepare: func(ctx context.Context, s *session, c *call) error {
			if _, _, err := s.readChannel(ctx, c.text("source_channel_id")); err != nil {
				return err
			}
			c.body["webhook_channel_id"] = c.info.ID
			return nil
		}, keep: []string{"channel_id", "webhook_id"}},
	{name: "set_voice_status", title: "Set voice channel status", about: "Sets the short text shown under a voice channel.", area: AreaVoice, class: write,
		on: onChannelWrite, method: "PUT", path: "/channels/{channel_id}/voice-status", only: onlyServer, params: []param{text("status", "status text, empty to clear", 500).req()}},
	{name: "start_stage", title: "Start Stage", about: "Opens a Stage in a Stage channel.", area: AreaVoice, class: write,
		on: onChannelManage, method: "POST", path: "/stage-instances", reason: true,
		params: []param{text("topic", "Stage topic", 120).req(), flag("send_start_notification", "notify @everyone")},
		only: func(info sdk.ChannelInfo) error {
			if info.Type != discord.ChannelGuildStageVoice {
				return errors.New("channel is not a Stage channel")
			}
			return nil
		},
		prepare: func(_ context.Context, _ *session, c *call) error {
			c.body["channel_id"], c.body["privacy_level"] = c.info.ID, 2
			return nil
		}, keep: []string{"id", "channel_id", "topic"}},
	{name: "edit_stage", title: "Edit Stage", about: "Changes the topic of a live Stage.", area: AreaVoice, class: write,
		on: onChannelManage, method: "PATCH", path: "/stage-instances/{channel_id}", reason: true, params: []param{text("topic", "Stage topic", 120).req()}},
	{name: "end_stage", title: "End Stage", about: "Ends a live Stage for everyone.", area: AreaVoice, class: destructive,
		on: onChannelManage, method: "DELETE", path: "/stage-instances/{channel_id}", reason: true},
}

func roomList() param {
	p := shaped("channels", "channels with their new place. Leave parent_id out to keep the category.",
		`{"type":"array","minItems":1,"items":{"type":"object","required":["id"],"additionalProperties":false,"properties":{"id":{"type":"string"},
			"position":{"type":"integer"},"parent_id":{"type":["string","null"]},"lock_permissions":{"type":"boolean","description":"take the permissions of the new category"}}}}`).req()
	p.rooms = []string{"id", "parent_id"}
	return p
}

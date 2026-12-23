package mcp

import (
	"context"
	"slices"
	"time"
)

var serverActions = []action{
	{name: "edit_server", title: "Edit server", about: "Changes a server's settings. Only the given fields change.", area: AreaServer, class: write,
		on: onServerManage, method: "PATCH", path: "/guilds/{guild_id}", reason: true, keep: serverSettings,
		params: []param{text("name", "server name", 100), text("description", "server description", 300).orNull(), image("icon", "server icon").orNull(),
			image("banner", "banner").orNull(), image("splash", "invite background").orNull(),
			choice("verification_level", "0 none, 1 email, 2 registered 5 minutes, 3 member 10 minutes, 4 phone", 0, 1, 2, 3, 4),
			choice("default_message_notifications", "0 all messages, 1 only mentions", 0, 1),
			choice("explicit_content_filter", "0 off, 1 members without roles, 2 everyone", 0, 1, 2),
			id("afk_channel_id", "voice channel for inactive members").orNull().inServer(), choice("afk_timeout", "seconds until a member is inactive", 60, 300, 900, 1800, 3600),
			id("system_channel_id", "channel for join and boost messages").orNull().inServer(), whole("system_channel_flags", "bits of system messages that are off", 0, 63),
			id("rules_channel_id", "rules channel of a Community server").orNull().inServer(),
			id("public_updates_channel_id", "channel for notices from Discord").orNull().inServer(),
			id("safety_alerts_channel_id", "channel for safety alerts").orNull().inServer(), text("preferred_locale", "language, for example en-US", 10),
			flag("premium_progress_bar_enabled", "show the Boost progress bar"),
			shaped("features", "all server features to have on, such as COMMUNITY or INVITES_DISABLED. This replaces the old list.", `{"type":"array","items":{"type":"string"}}`)}},
	{name: "delete_server", title: "Delete server", about: "Deletes a server the user owns, with everything in it. This cannot be undone.", area: AreaServer, class: destructive,
		on: onServerManage, method: "POST", path: "/guilds/{guild_id}/delete"},
	{name: "set_security_actions", title: "Pause invites or DMs", about: "Pauses invites or DMs between members for up to 24 hours, for example during a raid. Null resumes them.",
		area: AreaServer, class: write, on: onServerManage, method: "PUT", path: "/guilds/{guild_id}/incident-actions",
		params: []param{text("invites_disabled_until", "ISO 8601 time", 40).orNull(), text("dms_disabled_until", "ISO 8601 time", 40).orNull()}},
	{name: "edit_widget", title: "Edit widget", about: "Turns the server widget on or off and sets its invite channel.", area: AreaServer, class: write,
		on: onServerManage, method: "PATCH", path: "/guilds/{guild_id}/widget", reason: true,
		params: []param{flag("enabled", "widget on"), id("channel_id", "invite channel").orNull().inServer()}},
	{name: "set_vanity_url", title: "Set custom invite link", about: "Sets the server's custom invite code. Needs the Boost level for it.", area: AreaServer, class: write,
		on: onServerManage, method: "PATCH", path: "/guilds/{guild_id}/vanity-url", reason: true, params: []param{text("code", "invite code, empty to remove", 25).req()}},
	{name: "get_welcome_screen", title: "Get welcome screen", about: "Returns the welcome screen of a Community server.", area: AreaServer, class: read,
		on: onServerRead, method: "GET", path: "/guilds/{guild_id}/welcome-screen", keep: []string{"description", "welcome_channels", "enabled"}},
	{name: "edit_welcome_screen", title: "Edit welcome screen", about: "Changes the welcome screen of a Community server.", area: AreaServer, class: write,
		on: onServerManage, method: "PATCH", path: "/guilds/{guild_id}/welcome-screen", reason: true,
		params: []param{flag("enabled", "show the screen"), text("description", "server description on the screen", 140), welcomeChannels()}},
	{name: "get_onboarding", title: "Get onboarding", about: "Returns the questions and default channels of server onboarding.", area: AreaServer, class: read,
		on: onServerManage, method: "GET", path: "/guilds/{guild_id}/onboarding", keep: []string{"prompts", "default_channel_ids", "enabled", "mode"}},
	{name: "edit_onboarding", title: "Edit onboarding", about: "Changes server onboarding. Read it first and send complete lists, because each one replaces the old.", area: AreaServer, class: write,
		on: onServerManage, method: "PUT", path: "/guilds/{guild_id}/onboarding", reason: true,
		params: []param{flag("enabled", "onboarding on"), choice("mode", "0 default, 1 advanced", 0, 1), ids("default_channel_ids", "channels every member gets"),
			shaped("prompts", "questions as get_onboarding returns them", `{"type":"array","items":{"type":"object"}}`)}},
	{name: "get_screening", title: "Get membership screening", about: "Returns the rules or application form that new members answer.", area: AreaServer, class: read,
		on: onServerManage, method: "GET", path: "/guilds/{guild_id}/member-verification", keep: []string{"description", "form_fields", "version"}},
	{name: "edit_screening", title: "Edit membership screening", about: "Changes the rules or application form that new members answer.", area: AreaServer, class: write,
		on: onServerManage, method: "PATCH", path: "/guilds/{guild_id}/member-verification",
		params: []param{flag("enabled", "screening on"), text("description", "server description on the form", 300).orNull(),
			shaped("form_fields", "all questions as get_screening returns them", `{"type":"array","items":{"type":"object"}}`)}},
	{name: "list_templates", title: "List server templates", about: "Lists the templates made from a server.", area: AreaServer, class: read,
		on: onServerManage, method: "GET", path: "/guilds/{guild_id}/templates", keep: templateKeep},
	{name: "create_template", title: "Create server template", about: "Makes a template of a server's channels and roles.", area: AreaServer, class: write,
		on: onServerManage, method: "POST", path: "/guilds/{guild_id}/templates", keep: templateKeep,
		params: []param{text("name", "template name", 100).req(), text("description", "template description", 120)}},
	{name: "sync_template", title: "Sync server template", about: "Updates a template to the server's current state.", area: AreaServer, class: write,
		on: onServerManage, method: "PUT", path: "/guilds/{guild_id}/templates/{code}", params: []param{code("template code")}, keep: templateKeep},
	{name: "delete_template", title: "Delete server template", about: "Deletes a server template.", area: AreaServer, class: destructive,
		on: onServerManage, method: "DELETE", path: "/guilds/{guild_id}/templates/{code}", params: []param{code("template code")}},
}

var serverSettings = []string{"id", "name", "description", "owner_id", "icon", "banner", "splash", "verification_level", "default_message_notifications", "explicit_content_filter",
	"afk_channel_id", "afk_timeout", "system_channel_id", "system_channel_flags", "rules_channel_id", "public_updates_channel_id", "safety_alerts_channel_id",
	"preferred_locale", "premium_progress_bar_enabled", "premium_tier", "premium_subscription_count", "vanity_url_code", "mfa_level", "nsfw_level", "features", "incidents_data"}

var templateKeep = []string{"code", "name", "description", "usage_count", "created_at", "updated_at", "is_dirty"}

func code(about string) param {
	p := text("code", about, 100).at(inPath).req()
	p.schema.Pattern = "^[A-Za-z0-9-]+$"
	return p
}

func welcomeChannels() param {
	p := shaped("welcome_channels", "up to 5 channels to suggest", `{"type":"array","maxItems":5,"items":{"type":"object","required":["channel_id","description"],"additionalProperties":false,
		"properties":{"channel_id":{"type":"string"},"description":{"type":"string","maxLength":50},"emoji_id":{"type":["string","null"]},"emoji_name":{"type":["string","null"]}}}}`)
	p.rooms = []string{"channel_id"}
	return p
}

func roleFields() []param {
	return []param{permissions("permissions", "all permissions of the role. This replaces the old list."), whole("color", "RGB color as a number, 0 for none", 0, 0xffffff),
		flag("hoist", "show its members separately"), flag("mentionable", "anyone can mention it"), image("icon", "role icon").orNull(),
		text("unicode_emoji", "emoji as role icon", 20).orNull()}
}

var roleKeep = []string{"id", "name", "permissions", "color", "hoist", "mentionable", "position", "managed"}

var roleActions = []action{
	{name: "create_role", title: "Create role", about: "Creates a role.", area: AreaRoles, class: write, on: onServerManage, method: "POST",
		path: "/guilds/{guild_id}/roles", reason: true, keep: roleKeep, params: append([]param{text("name", "role name", 100).req()}, roleFields()...)},
	{name: "edit_role", title: "Edit role", about: "Changes a role. Only the given fields change.", area: AreaRoles, class: write, on: onServerManage, method: "PATCH",
		path: "/guilds/{guild_id}/roles/{role_id}", reason: true, keep: roleKeep, params: append([]param{pathID("role_id", "role ID"), text("name", "role name", 100)}, roleFields()...)},
	{name: "delete_role", title: "Delete role", about: "Deletes a role and takes it from every member. This cannot be undone.", area: AreaRoles, class: destructive,
		on: onServerManage, method: "DELETE", path: "/guilds/{guild_id}/roles/{role_id}", reason: true, params: []param{pathID("role_id", "role ID")}},
	{name: "move_roles", title: "Reorder roles", about: "Changes the order of roles. A higher position ranks higher.", area: AreaRoles, class: write,
		on: onServerManage, method: "PATCH", path: "/guilds/{guild_id}/roles", reason: true, list: "roles",
		params: []param{shaped("roles", "roles with their new position",
			`{"type":"array","minItems":1,"items":{"type":"object","required":["id","position"],"additionalProperties":false,"properties":{"id":{"type":"string"},"position":{"type":"integer"}}}}`).req()}},
	{name: "add_member_role", title: "Give role", about: "Gives a role to a member.", area: AreaRoles, class: write, on: onServerManage, method: "PUT",
		path: "/guilds/{guild_id}/members/{user_id}/roles/{role_id}", reason: true, params: []param{pathID("user_id", "member's user ID"), pathID("role_id", "role ID")}},
	{name: "remove_member_role", title: "Take role", about: "Takes a role from a member.", area: AreaRoles, class: write, on: onServerManage, method: "DELETE",
		path: "/guilds/{guild_id}/members/{user_id}/roles/{role_id}", reason: true, params: []param{pathID("user_id", "member's user ID"), pathID("role_id", "role ID")}},
	{name: "list_role_members", title: "List role members", about: "Lists the user IDs of up to 100 members with a role.", area: AreaRoles, class: read,
		on: onServerRead, method: "GET", path: "/guilds/{guild_id}/roles/{role_id}/member-ids", params: []param{pathID("role_id", "role ID")}, keep: []string{}},
}

var userID = pathID("user_id", "member's user ID")

func deleteSeconds() param {
	return whole("delete_message_seconds", "also delete the messages of the last seconds, up to 7 days. Default 0", 0, 604800)
}

func memberActions() []action {
	return []action{
		{name: "kick_member", title: "Kick member", about: "Removes a member from a server. They can join again.", area: AreaModeration, class: destructive,
			on: onServerManage, method: "DELETE", path: "/guilds/{guild_id}/members/{user_id}", reason: true, params: []param{userID},
			prepare: func(_ context.Context, _ *session, c *call) error {
				if reason := c.text("reason"); reason != "" {
					c.query.Set("reason", reason)
				}
				return nil
			}},
		{name: "ban_member", title: "Ban member", about: "Bans a user from a server, even if they are not a member.", area: AreaModeration, class: destructive,
			on: onServerManage, method: "PUT", path: "/guilds/{guild_id}/bans/{user_id}", reason: true, params: []param{userID, deleteSeconds()}},
		{name: "ban_members", title: "Ban several members", about: "Bans up to 200 users at once.", area: AreaModeration, class: destructive,
			on: onServerManage, method: "POST", path: "/guilds/{guild_id}/bulk-ban/v2", reason: true, params: []param{ids("user_ids", "user IDs").req(), deleteSeconds()},
			keep: []string{"banned_users", "failed_users"}},
		{name: "unban_member", title: "Unban user", about: "Lifts a ban.", area: AreaModeration, class: write, on: onServerManage, method: "DELETE",
			path: "/guilds/{guild_id}/bans/{user_id}", reason: true, params: []param{userID}},
		{name: "timeout_member", title: "Time out member", about: "Stops a member from writing, reacting and speaking for a while. 0 minutes ends a timeout.", area: AreaModeration,
			class: write, on: onServerManage, method: "PATCH", path: "/guilds/{guild_id}/members/{user_id}", reason: true,
			params: []param{userID, whole("minutes", "length in minutes, at most 28 days", 0, 40320).req().at(aside)},
			prepare: func(_ context.Context, _ *session, c *call) error {
				c.body["communication_disabled_until"] = nil
				if minutes, _ := c.in["minutes"].(float64); minutes > 0 {
					c.body["communication_disabled_until"] = time.Now().Add(time.Duration(minutes) * time.Minute).UTC().Format(time.RFC3339)
				}
				return nil
			}, keep: []string{"user", "communication_disabled_until"}},
		{name: "edit_member", title: "Edit member", about: "Changes a member's nickname or roles. In voice, it can mute, deafen or move them. Null as channel_id disconnects them.",
			area: AreaModeration, class: write, on: onServerManage, method: "PATCH", path: "/guilds/{guild_id}/members/{user_id}", reason: true,
			params: []param{userID, text("nick", "nickname, empty to remove", 32), ids("roles", "all role IDs of the member. This replaces the old list."),
				flag("mute", "muted in voice"), flag("deaf", "deafened in voice"), id("channel_id", "voice channel to move them to").orNull().inServer()},
			keep: []string{"user", "nick", "roles", "mute", "deaf"}},
	}
}

var moderationActions = append(memberActions(), []action{
	{name: "list_bans", title: "List bans", about: "Lists bans in the order of user IDs.", area: AreaModeration, class: read, on: onServerManage, method: "GET",
		path: "/guilds/{guild_id}/bans", params: []param{whole("limit", "number of bans, default 100", 1, 1000).at(inQuery).or("100"), id("after", "return bans after this user ID").at(inQuery)},
		keep: []string{"user", "reason"}},
	{name: "search_members", title: "Search members by filter", about: "Finds members by roles, join date, safety signals and more, with Discord's member search query.", area: AreaModeration, class: read,
		on: onServerManage, method: "POST", path: "/guilds/{guild_id}/members-search",
		params: []param{shaped("and_query", `filters that all apply, for example {"role_ids":{"and_query":["1"]},"guild_joined_at":{"range":{"gte":1700000000000}}}`, `{"type":"object"}`),
			shaped("or_query", "filters of which one applies", `{"type":"object"}`), whole("limit", "number of members, default 25", 1, 1000),
			choice("sort", "1 newest joined, 2 oldest joined, 3 newest account, 4 oldest account", 1, 2, 3, 4)},
		prepare: func(_ context.Context, _ *session, c *call) error {
			for _, key := range []string{"and_query", "or_query"} {
				if c.body[key] == nil {
					c.body[key] = map[string]any{}
				}
			}
			return nil
		}, keep: []string{"members", "total_result_count"}},
	{name: "get_audit_log", title: "Get audit log", about: "Lists who changed what in a server, newest first.", area: AreaModeration, class: read, on: onServerManage, method: "GET",
		path: "/guilds/{guild_id}/audit-logs", params: []param{id("user_id", "only changes by this user").at(inQuery), id("target_id", "only changes of this object").at(inQuery),
			whole("action_type", "only this action, for example 20 kick, 22 ban, 24 member update", 1, 500).at(inQuery),
			whole("limit", "number of entries, default 50", 1, 100).at(inQuery).or("50"), id("before", "return entries before this entry ID").at(inQuery)},
		keep: []string{"audit_log_entries"}},
	{name: "count_inactive_members", title: "Count inactive members", about: "Counts the members that prune_members would remove.", area: AreaModeration, class: read,
		on: onServerManage, method: "GET", path: "/guilds/{guild_id}/prune", params: []param{choice("days", "days without activity", 1, 7, 14, 30).at(inQuery).req()}, keep: []string{"pruned"}},
	{name: "prune_members", title: "Prune members", about: "Kicks every member without a role who was inactive for some days.", area: AreaModeration, class: destructive,
		on: onServerManage, method: "POST", path: "/guilds/{guild_id}/prune", reason: true,
		params: []param{choice("days", "days without activity", 1, 7, 14, 30).req(), ids("include_roles", "also kick members with only these roles")}, keep: []string{"pruned"}},
	{name: "list_automod_rules", title: "List AutoMod rules", about: "Lists the AutoMod rules of a server.", area: AreaModeration, class: read, on: onServerManage, method: "GET",
		path: "/guilds/{guild_id}/auto-moderation/rules", keep: automodKeep},
	{name: "create_automod_rule", title: "Create AutoMod rule", about: "Creates an AutoMod rule.", area: AreaModeration, class: write, on: onServerManage, method: "POST",
		path: "/guilds/{guild_id}/auto-moderation/rules", reason: true, keep: automodKeep, params: automodFields(true)},
	{name: "edit_automod_rule", title: "Edit AutoMod rule", about: "Changes an AutoMod rule. Only the given fields change.", area: AreaModeration, class: write, on: onServerManage, method: "PATCH",
		path: "/guilds/{guild_id}/auto-moderation/rules/{rule_id}", reason: true, keep: automodKeep, params: append([]param{pathID("rule_id", "rule ID")}, automodFields(false)...)},
	{name: "delete_automod_rule", title: "Delete AutoMod rule", about: "Deletes an AutoMod rule.", area: AreaModeration, class: destructive, on: onServerManage, method: "DELETE",
		path: "/guilds/{guild_id}/auto-moderation/rules/{rule_id}", reason: true, params: []param{pathID("rule_id", "rule ID")}},
}...)

var automodKeep = []string{"id", "name", "enabled", "event_type", "trigger_type", "trigger_metadata", "actions", "exempt_roles", "exempt_channels"}

func automodFields(create bool) []param {
	name, trigger, actions := text("name", "rule name", 100), choice("trigger_type", "1 keywords, 3 spam, 4 word lists of Discord, 5 mention spam, 6 member profile", 1, 3, 4, 5, 6),
		shaped("actions", "what happens: type 1 blocks the message, 2 alerts metadata.channel_id, 3 times out for metadata.duration_seconds",
			`{"type":"array","items":{"type":"object","required":["type"],"additionalProperties":false,"properties":{"type":{"type":"integer","enum":[1,2,3,4]},"metadata":{"type":"object"}}}}`)
	event := choice("event_type", "1 when a message is sent, 2 when a member joins or changes their profile", 1, 2)
	if create {
		name, trigger, actions, event = name.req(), trigger.req(), actions.req(), event.req()
	}
	return []param{name, event, trigger, actions, flag("enabled", "rule on"),
		shaped("trigger_metadata", "keyword_filter, regex_patterns, presets, allow_list, mention_total_limit or mention_raid_protection_enabled", `{"type":"object"}`),
		ids("exempt_roles", "roles the rule skips"), ids("exempt_channels", "channels the rule skips")}
}

func ownedBy(list, key, argument, kind string) func(context.Context, *session, *call) error {
	return func(ctx context.Context, s *session, c *call) error {
		var rows []map[string]any
		if err := s.get(ctx, "/guilds/"+c.guild.String()+list, nil, &rows); err != nil {
			return explain(err)
		}
		if !slices.ContainsFunc(rows, func(row map[string]any) bool { return row[key] == c.in[argument] }) {
			return notFound(kind)
		}
		return nil
	}
}

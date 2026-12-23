package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	mcpframework "github.com/myoo-ai/mcp-framework"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/jsonrpc"
	"github.com/Wailscord/app/sdk/settingsproto"
	"github.com/Wailscord/app/sdk/snowflake"
)

func writeTools(srv toolServer) {
	write := func(name, title, desc string) mcpframework.Tool {
		return mcpframework.Tool{Name: name, Title: title, Description: desc, Class: mcpframework.Write}
	}
	srv.Tool(mcpframework.Tool{Name: "send_message", Title: "Send message", Class: mcpframework.Write, Exposes: exposes,
		Description: "Sends a message to a channel, thread, DM or group DM. It needs content, files, stickers or a poll. Set reply_to to reply to a message.",
		Properties: map[string]func(*jsonschema.Schema){
			"content": func(s *jsonschema.Schema) { s.MaxLength = new(4000) },
		}}, AreaMessages, needsWrite, sendMessage)
	srv.Tool(write("edit_message", "Edit message", "Replaces the content of a message the user sent."), AreaMessages, needsWrite, editMessage)
	srv.Tool(mcpframework.Tool{Name: "delete_message", Title: "Delete message", Class: mcpframework.Destructive,
		Description: "Deletes a message."}, AreaMessages, needsWrite, deleteMessage)
	srv.Tool(write("add_reaction", "Add reaction", "Reacts to a message with a Unicode emoji or a custom emoji written as name:id."), AreaMessages, needsWrite, addReaction)
	srv.Tool(write("remove_reaction", "Remove reaction", "Removes the user's reaction from a message."), AreaMessages, needsWrite, removeReaction)
	srv.Tool(write("start_typing", "Start typing", "Shows the user as typing in a channel for about ten seconds."), AreaMessages, needsWrite, startTyping)
	srv.Tool(mcpframework.Tool{Name: "create_thread", Title: "Create thread", Class: mcpframework.Write,
		Description: "Creates a thread in a channel, from a message when message_id is set. In a forum it creates a post with content.",
		Properties: map[string]func(*jsonschema.Schema){
			"auto_archive_duration": func(s *jsonschema.Schema) { s.Enum = []any{60, 1440, 4320, 10080} },
		}}, AreaThreads, needsWrite, createThread)
	srv.Tool(write("join_thread", "Join thread", "Adds the signed-in user to an active guild thread."), AreaThreads, needsWrite, joinThread)
	srv.Tool(mcpframework.Tool{Name: "leave_thread", Title: "Leave thread", Class: mcpframework.Destructive,
		Description: "Removes the signed-in user from an active guild thread. Leaving a private thread can remove access to it."}, AreaThreads, needsWrite, leaveThread)
	srv.Tool(write("add_thread_member", "Add thread member", "Adds a guild member to an active thread. Discord enforces invitation permissions."), AreaThreads, needsWrite, addThreadMember)
	srv.Tool(mcpframework.Tool{Name: "remove_thread_member", Title: "Remove thread member", Class: mcpframework.Destructive,
		Description: "Removes a guild member from an active thread. Requires Manage Threads or ownership of a private thread."}, AreaThreads, needsWrite, removeThreadMember)
	srv.Tool(write("update_settings", "Update settings",
		"Changes user settings with a partial PreloadedUserSettings protobuf in JSON form, or notification settings with guild_id and guild_settings. For partially visible servers, only channel_overrides keyed by readable channel ID can change."), AreaSettings, needs(ClassSettings), updateSettings)
	srv.Tool(write("update_extension", "Update extension",
		"Turns an installed Wailscord extension on or off, or changes its settings. It can't install extensions or change the MCP server itself."), AreaSettings, needs(ClassSettings), updateExtension)
}

type allowedMentions struct {
	Parse       []string `json:"parse,omitempty" jsonschema:"mention kinds that notify: users, roles, everyone"`
	Users       []string `json:"users,omitempty" jsonschema:"user IDs that may be notified"`
	Roles       []string `json:"roles,omitempty" jsonschema:"role IDs that may be notified"`
	RepliedUser *bool    `json:"replied_user,omitempty" jsonschema:"whether a reply notifies the author of the replied message"`
}

type sendIn struct {
	ChannelID       string           `json:"channel_id" jsonschema:"channel, thread, DM or group DM ID"`
	Content         string           `json:"content,omitempty" jsonschema:"message text in Discord markdown"`
	ReplyTo         string           `json:"reply_to,omitempty" jsonschema:"message ID to reply to, in the same channel"`
	AllowedMentions *allowedMentions `json:"allowed_mentions,omitempty" jsonschema:"which mentions notify"`
	Files           []fileIn         `json:"files,omitempty" jsonschema:"up to 10 files"`
	StickerIDs      []string         `json:"sticker_ids,omitempty" jsonschema:"up to 3 sticker IDs"`
	Poll            *pollIn          `json:"poll,omitempty" jsonschema:"poll to attach"`
	Silent          bool             `json:"silent,omitempty" jsonschema:"send without a notification"`
}

type sendBody struct {
	MobileNetworkType string           `json:"mobile_network_type"`
	Content           string           `json:"content"`
	Nonce             string           `json:"nonce"`
	TTS               bool             `json:"tts"`
	MessageReference  *reference       `json:"message_reference,omitempty"`
	AllowedMentions   *allowedMentions `json:"allowed_mentions,omitempty"`
	Attachments       []attachmentBody `json:"attachments,omitempty"`
	StickerIDs        []string         `json:"sticker_ids,omitempty"`
	Poll              map[string]any   `json:"poll,omitempty"`
	Flags             int              `json:"flags"`
}

func sendMessage(ctx context.Context, s *session, in sendIn) (any, error) {
	if strings.TrimSpace(in.Content) == "" && len(in.Files) == 0 && len(in.StickerIDs) == 0 && in.Poll == nil {
		return nil, errors.New("the message is empty")
	}
	info, held, err := s.writeChannel(ctx, in.ChannelID, "send_message", in)
	if held != nil || err != nil {
		return held, err
	}
	body := sendBody{MobileNetworkType: "unknown", Content: in.Content, Nonce: snowflake.FromTime(time.Now()).String(),
		AllowedMentions: in.AllowedMentions, StickerIDs: in.StickerIDs}
	if in.Silent {
		body.Flags = silentMessage
	}
	if in.Poll != nil {
		if body.Poll, err = in.Poll.body(); err != nil {
			return nil, err
		}
	}
	if in.ReplyTo != "" {
		mid, err := parseID("reply_to", in.ReplyTo)
		if err != nil {
			return nil, err
		}
		body.MessageReference = &reference{MessageID: mid.String(), ChannelID: info.ID.String()}
		if !info.GuildID.IsZero() {
			body.MessageReference.GuildID = info.GuildID.String()
		}
	}
	if body.Attachments, err = s.uploadFiles(ctx, info.ID, in.Files); err != nil {
		return nil, err
	}
	return s.send(ctx, "POST", "/channels/"+info.ID.String()+"/messages", nil, body)
}

func (s *session) send(ctx context.Context, method, path string, q url.Values, body any) (any, error) {
	var raw json.RawMessage
	if body != nil {
		b, err := jsonrpc.Marshal(body)
		if err != nil {
			return nil, err
		}
		raw = b
	}
	res, err := s.request(ctx, method, path, q, raw)
	if err != nil {
		return nil, explain(err)
	}
	if m, ok := decodeMessage(res); ok {
		if info, readable := s.historyChannel(m.ChannelID); readable {
			s.trimMessage(&m, info.DownloadsHidden)
			return m, nil
		}
	}
	return map[string]bool{"ok": true}, nil
}

type editIn struct {
	ChannelID  string `json:"channel_id" jsonschema:"channel, thread, DM or group DM ID"`
	MessageID  string `json:"message_id" jsonschema:"message ID"`
	Content    string `json:"content" jsonschema:"new message text"`
	HideEmbeds bool   `json:"hide_embeds,omitempty" jsonschema:"also remove link previews"`
}

func editMessage(ctx context.Context, s *session, in editIn) (any, error) {
	info, mid, held, err := s.writeMessage(ctx, in.ChannelID, in.MessageID, "edit_message", in)
	if held != nil || err != nil {
		return held, err
	}
	body := map[string]any{"content": in.Content}
	if in.HideEmbeds {
		body["flags"] = hideEmbeds
	}
	return s.send(ctx, "PATCH", "/channels/"+info+"/messages/"+mid, nil, body)
}

func (s *session) writeMessage(ctx context.Context, channelID, messageID, tool string, args any) (string, string, *mcp.CallToolResult, error) {
	mid, err := parseID("message_id", messageID)
	if err != nil {
		return "", "", nil, err
	}
	info, held, err := s.writeChannel(ctx, channelID, tool, args)
	if held != nil || err != nil {
		return "", "", held, err
	}
	return info.ID.String(), mid.String(), nil, nil
}

func deleteMessage(ctx context.Context, s *session, in messageIn) (any, error) {
	ch, mid, held, err := s.writeMessage(ctx, in.ChannelID, in.MessageID, "delete_message", in)
	if held != nil || err != nil {
		return held, err
	}
	return s.send(ctx, "DELETE", "/channels/"+ch+"/messages/"+mid, nil, nil)
}

type reactionIn struct {
	ChannelID string `json:"channel_id" jsonschema:"channel, thread, DM or group DM ID"`
	MessageID string `json:"message_id" jsonschema:"message ID"`
	Emoji     string `json:"emoji" jsonschema:"a Unicode emoji, or name:id for a custom emoji"`
}

func addReaction(ctx context.Context, s *session, in reactionIn) (any, error) {
	return s.react(ctx, in, "add_reaction", "PUT", url.Values{"location": {"Message"}, "type": {"0"}})
}

func removeReaction(ctx context.Context, s *session, in reactionIn) (any, error) {
	return s.react(ctx, in, "remove_reaction", "DELETE", url.Values{"location": {"Message"}, "burst": {"false"}})
}

func (s *session) react(ctx context.Context, in reactionIn, tool, method string, q url.Values) (any, error) {
	if in.Emoji == "" {
		return nil, errors.New("emoji is required")
	}
	ch, mid, held, err := s.writeMessage(ctx, in.ChannelID, in.MessageID, tool, in)
	if held != nil || err != nil {
		return held, err
	}
	return s.send(ctx, method, "/channels/"+ch+"/messages/"+mid+"/reactions/"+url.PathEscape(in.Emoji)+"/@me", q, nil)
}

func startTyping(ctx context.Context, s *session, in channelIn) (any, error) {
	info, held, err := s.writeChannel(ctx, in.ChannelID, "start_typing", in)
	if held != nil || err != nil {
		return held, err
	}
	return s.send(ctx, "POST", "/channels/"+info.ID.String()+"/typing", nil, nil)
}

type threadIn struct {
	ChannelID           string   `json:"channel_id" jsonschema:"parent channel ID"`
	Name                string   `json:"name" jsonschema:"thread name"`
	MessageID           string   `json:"message_id,omitempty" jsonschema:"message to start the thread from"`
	AutoArchiveDuration int      `json:"auto_archive_duration,omitempty" jsonschema:"minutes of inactivity before the thread archives, default 4320"`
	Private             bool     `json:"private,omitempty" jsonschema:"create a private thread, ignored with message_id"`
	Content             string   `json:"content,omitempty" jsonschema:"first message of a forum post"`
	AppliedTags         []string `json:"applied_tags,omitempty" jsonschema:"tag IDs of a forum post"`
}

func createThread(ctx context.Context, s *session, in threadIn) (any, error) {
	info, held, err := s.writeChannel(ctx, in.ChannelID, "create_thread", in)
	if held != nil || err != nil {
		return held, err
	}
	if info.GuildID.IsZero() {
		return nil, errors.New("DMs cannot have threads")
	}
	body := map[string]any{"name": in.Name, "auto_archive_duration": cmp.Or(in.AutoArchiveDuration, 4320)}
	path := "/channels/" + info.ID.String() + "/threads"
	var query url.Values
	if forumChannel(info.Type) {
		if body, err = forumPost(in, cmp.Or(in.AutoArchiveDuration, 4320)); err != nil {
			return nil, err
		}
		query = url.Values{"use_nested_fields": {"true"}}
	} else if in.MessageID != "" {
		mid, err := parseID("message_id", in.MessageID)
		if err != nil {
			return nil, err
		}
		path = "/channels/" + info.ID.String() + "/messages/" + mid.String() + "/threads"
		body["location"] = "Message"
	} else {
		body["type"] = discord.ChannelPublicThread
		if in.Private {
			body["type"] = discord.ChannelPrivateThread
		}
		body["location"] = "Thread Browser Toolbar"
	}
	raw, err := jsonrpc.Marshal(body)
	if err != nil {
		return nil, err
	}
	res, err := s.request(ctx, "POST", path, query, raw)
	if err != nil {
		return nil, err
	}
	var c channel
	if err := json.Unmarshal(res, &c.channelData); err != nil {
		return nil, err
	}
	view := s.overlay([]json.RawMessage{res})
	child, d, ok := s.policy().lookupChannel(view, c.ID)
	if !ok || !d.Read || child.GuildID != info.GuildID || view.extra[c.ID].ParentID != info.ID {
		return map[string]bool{"ok": true}, nil
	}
	s.projectChannel(&c, &child, d)
	return c, nil
}

type settingsIn struct {
	UserSettings  map[string]any `json:"user_settings,omitempty" jsonschema:"partial PreloadedUserSettings in protobuf JSON form, as get_settings returns it"`
	GuildID       string         `json:"guild_id,omitempty" jsonschema:"server whose notification settings to change"`
	GuildSettings map[string]any `json:"guild_settings,omitempty" jsonschema:"fields of the server's notification settings to change, for example muted or message_notifications"`
}

func updateSettings(ctx context.Context, s *session, in settingsIn) (any, error) {
	if len(in.UserSettings) == 0 && in.GuildID == "" {
		return nil, errors.New("set user_settings, or guild_id with guild_settings")
	}
	if in.GuildID == "" && len(in.GuildSettings) != 0 {
		return nil, errors.New("guild_id is required with guild_settings")
	}
	var gid snowflake.ID
	if in.GuildID != "" {
		id, err := parseID("guild_id", in.GuildID)
		if err != nil {
			return nil, err
		}
		if err := s.checkGuildSettings(id, in.GuildSettings); err != nil {
			return nil, err
		}
		gid = id
	}
	access := s.policy().ClassAccess(ClassSettings)
	var patch json.RawMessage
	var check func() (*int, error)
	if len(in.UserSettings) > 0 {
		raw, settings, err := parseSettingsPatch(in.UserSettings)
		if err != nil {
			return nil, err
		}
		patch = raw
		fields := protectedFields(in.UserSettings)
		check = func() (*int, error) { return s.checkUserSettings(settings, fields) }
		if s.actionMode(access.Write, "update_settings") == Ask {
			if _, err := check(); err != nil {
				return nil, err
			}
		}
	}
	mode := s.actionMode(access.Write, "update_settings")
	held, err := s.authorize(ctx, mode, "write access to settings", "update_settings", in)
	if held != nil || err != nil {
		return held, err
	}
	if !gid.IsZero() && mode == Ask {
		if err := s.checkGuildSettings(gid, in.GuildSettings); err != nil {
			return nil, err
		}
	}
	out := map[string]any{}
	if patch != nil {
		if err := s.d.UpdateUserSettings(sdk.WithSettingsGuard(ctx, check), patch); err != nil {
			return nil, err
		}
		out["user_settings"] = map[string]bool{"saved": true}
		if !gid.IsZero() {
			if err := s.checkGuildSettings(gid, in.GuildSettings); err != nil {
				return nil, err
			}
		}
	}
	if !gid.IsZero() {
		body, err := jsonrpc.Marshal(in.GuildSettings)
		if err != nil {
			return nil, err
		}
		if _, err = s.request(ctx, "PATCH", "/users/@me/guilds/"+gid.String()+"/settings", nil, body); err != nil {
			return nil, err
		}
		out["guild_settings"] = map[string]bool{"saved": true}
	}
	return out, nil
}

func (s *session) checkGuildSettings(guildID snowflake.ID, gs map[string]any) error {
	s = s.cached()
	if !s.guildReadable(guildID) {
		overrides, _ := gs["channel_overrides"].(map[string]any)
		if len(gs) != 1 || len(overrides) == 0 {
			return notFound("server")
		}
	}
	if len(gs) == 0 {
		return errors.New("guild_settings is required with guild_id")
	}
	if id, present := gs["guild_id"]; present && id != guildID.String() {
		return errors.New("guild_settings ID does not match guild_id")
	}
	value, present := gs["channel_overrides"]
	if !present {
		return nil
	}
	overrides, ok := value.(map[string]any)
	if !ok {
		return errors.New("channel_overrides must be keyed by channel ID")
	}
	for key, value := range overrides {
		id, err := snowflake.Parse(key)
		if err != nil || id.IsZero() || key != id.String() || !s.settingsChannel(guildID, id) {
			return notFound("channel")
		}
		fields, ok := value.(map[string]any)
		if !ok {
			return errors.New("each channel override must be an object")
		}
		if id, present := fields["channel_id"]; present && id != key {
			return errors.New("channel override ID does not match its key")
		}
	}
	return nil
}

func parseSettingsPatch(settings map[string]any) (json.RawMessage, *settingsproto.PreloadedUserSettings, error) {
	for section, fields := range settings {
		if fields == nil {
			return nil, nil, fmt.Errorf("settings section %q must be an object", section)
		}
	}
	raw, err := jsonrpc.Marshal(settings)
	if err != nil {
		return nil, nil, err
	}
	var m settingsproto.PreloadedUserSettings
	if err := protojson.Unmarshal(raw, &m); err != nil {
		return nil, nil, err
	}
	if m.Versions != nil {
		return nil, nil, errors.New("settings versions are read-only")
	}
	return raw, &m, nil
}

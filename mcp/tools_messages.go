package mcp

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	mcpframework "github.com/myoo-ai/mcp-framework"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/jsonrpc"
	"github.com/Wailscord/app/sdk/snowflake"
)

const (
	maxFiles      = 10
	silentMessage = 1 << 12
	hideEmbeds    = 1 << 2
)

type fileIn struct {
	Name   string `json:"name" jsonschema:"file name with extension"`
	Text   string `json:"text,omitempty" jsonschema:"content of a text file"`
	Base64 string `json:"base64,omitempty" jsonschema:"content of any other file"`
}

type pollIn struct {
	Question    string   `json:"question" jsonschema:"question, at most 300 characters"`
	Answers     []string `json:"answers" jsonschema:"1 to 10 answers, at most 55 characters each"`
	Hours       int      `json:"hours,omitempty" jsonschema:"length in hours, default 24, at most 768"`
	Multiselect bool     `json:"multiselect,omitempty" jsonschema:"allow several answers"`
}

func (p *pollIn) body() (map[string]any, error) {
	if len(p.Answers) == 0 || len(p.Answers) > 10 || strings.TrimSpace(p.Question) == "" {
		return nil, errors.New("a poll needs a question and 1 to 10 answers")
	}
	answers := make([]map[string]any, len(p.Answers))
	for i, answer := range p.Answers {
		answers[i] = map[string]any{"poll_media": map[string]string{"text": answer}}
	}
	return map[string]any{"question": map[string]string{"text": p.Question}, "answers": answers,
		"duration": min(cmp.Or(p.Hours, 24), 768), "allow_multiselect": p.Multiselect, "layout_type": 1}, nil
}

type attachmentBody struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	Uploaded string `json:"uploaded_filename"`
}

func (s *session) uploadFiles(ctx context.Context, channel snowflake.ID, files []fileIn) ([]attachmentBody, error) {
	if len(files) > maxFiles {
		return nil, fmt.Errorf("a message holds at most %d files", maxFiles)
	}
	out := make([]attachmentBody, 0, len(files))
	for i, f := range files {
		data := []byte(f.Text)
		if f.Base64 != "" {
			var err error
			if data, err = base64.StdEncoding.DecodeString(f.Base64); err != nil {
				return nil, fmt.Errorf("file %q: invalid base64", f.Name)
			}
		}
		if f.Name == "" || strings.ContainsAny(f.Name, `/\`) || len(data) == 0 {
			return nil, errors.New("each file needs a plain name and content")
		}
		uploaded, err := s.d.Upload(ctx, channel, f.Name, data)
		if err != nil {
			return nil, explain(err)
		}
		out = append(out, attachmentBody{ID: strconv.Itoa(i), Filename: f.Name, Uploaded: uploaded})
	}
	return out, nil
}

type forwardIn struct {
	ChannelID       string `json:"channel_id" jsonschema:"channel, thread, DM or group DM to forward to"`
	SourceChannelID string `json:"source_channel_id" jsonschema:"channel of the message"`
	MessageID       string `json:"message_id" jsonschema:"message to forward"`
}

func forwardMessage(ctx context.Context, s *session, in forwardIn) (any, error) {
	mid, err := parseID("message_id", in.MessageID)
	if err != nil {
		return nil, err
	}
	if _, err := s.readHistory(ctx, in.SourceChannelID); err != nil {
		return nil, err
	}
	info, held, err := s.writeChannel(ctx, in.ChannelID, "forward_message", in)
	if held != nil || err != nil {
		return held, err
	}
	source, err := s.readHistory(ctx, in.SourceChannelID)
	if err != nil {
		return nil, err
	}
	ref := map[string]any{"type": 1, "message_id": mid, "channel_id": source.ID}
	if !source.GuildID.IsZero() {
		ref["guild_id"] = source.GuildID
	}
	return s.send(ctx, "POST", "/channels/"+info.ID.String()+"/messages", nil, map[string]any{
		"mobile_network_type": "unknown", "content": "", "nonce": snowflake.FromTime(time.Now()).String(), "tts": false, "message_reference": ref, "flags": 0})
}

type pressIn struct {
	ChannelID string   `json:"channel_id" jsonschema:"channel, thread, DM or group DM ID"`
	MessageID string   `json:"message_id" jsonschema:"message with the button or menu"`
	CustomID  string   `json:"custom_id" jsonschema:"custom_id of the button or menu, from list_components"`
	Values    []string `json:"values,omitempty" jsonschema:"chosen values of a menu"`
}

func (s *session) componentMessage(ctx context.Context, channel, message string) (rawMessage, sdk.ChannelInfo, error) {
	var m rawMessage
	info, err := s.readHistory(ctx, channel)
	if err != nil {
		return m, info, err
	}
	mid, err := parseID("message_id", message)
	if err != nil {
		return m, info, err
	}
	raw, ok := s.st().Lookup(sdk.EntityMessage, info.ID, mid)
	if !ok {
		var rows []json.RawMessage
		if err := s.get(ctx, "/channels/"+info.ID.String()+"/messages", url.Values{"limit": {"1"}, "around": {mid.String()}}, &rows); err != nil {
			return m, info, err
		}
		if len(rows) == 1 {
			raw = rows[0]
		}
	}
	if json.Unmarshal(raw, &m) != nil || m.ID != mid {
		return m, info, notFound("message")
	}
	return m, info, nil
}

func listComponents(ctx context.Context, s *session, in messageIn) (any, error) {
	m, _, err := s.componentMessage(ctx, in.ChannelID, in.MessageID)
	if err != nil {
		return nil, err
	}
	rows := []componentTarget{}
	var walk func([]componentTarget)
	walk = func(list []componentTarget) {
		for _, c := range list {
			if c.Accessory != nil {
				walk([]componentTarget{*c.Accessory})
			}
			walk(c.Components)
			if c.CustomID != "" {
				c.Components, c.Accessory = nil, nil
				rows = append(rows, c)
			}
		}
	}
	walk(m.Components)
	return map[string]any{"components": rows, "types": "2 button, 3 text menu, 5 user menu, 6 role menu, 7 user and role menu, 8 channel menu"}, nil
}

func pressButton(ctx context.Context, s *session, in pressIn) (any, error) {
	info, held, err := s.writeChannel(ctx, in.ChannelID, "press_button", in)
	if held != nil || err != nil {
		return held, err
	}
	m, _, err := s.componentMessage(ctx, in.ChannelID, in.MessageID)
	if err != nil {
		return nil, err
	}
	target := findComponent(m.Components, in.CustomID)
	if target == nil || target.Disabled {
		return nil, notFound("button")
	}
	data := map[string]any{"component_type": target.Type, "custom_id": target.CustomID}
	if target.Type != 2 {
		data["type"], data["values"] = target.Type, in.Values
	}
	app := m.ApplicationID
	if app == 0 {
		app = m.Author.ID
	}
	return s.interact(ctx, info, 3, app, data, map[string]any{"message_id": m.ID, "message_flags": m.Flags})
}

func (s *session) interact(ctx context.Context, info sdk.ChannelInfo, kind int, app snowflake.ID, data any, extra map[string]any) (any, error) {
	body := map[string]any{"type": kind, "application_id": app, "channel_id": info.ID, "guild_id": nil, "session_id": s.d.SessionID(),
		"data": data, "nonce": snowflake.FromTime(time.Now()).String()}
	if !info.GuildID.IsZero() {
		body["guild_id"] = info.GuildID
	}
	for key, value := range extra {
		body[key] = value
	}
	raw, err := jsonrpc.Marshal(body)
	if err != nil {
		return nil, err
	}
	if _, err := s.request(ctx, "POST", "/interactions", nil, raw); err != nil {
		return nil, explain(err)
	}
	return map[string]any{"ok": true, "note": "The app answers in the channel. Read its messages to see the result."}, nil
}

type commandOption struct {
	Type        int             `json:"type"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Required    bool            `json:"required,omitempty"`
	Choices     json.RawMessage `json:"choices,omitempty"`
	Options     []commandOption `json:"options,omitempty"`
}

type command struct {
	ID            snowflake.ID    `json:"id"`
	ApplicationID snowflake.ID    `json:"application_id"`
	Version       snowflake.ID    `json:"version"`
	GuildID       snowflake.ID    `json:"guild_id,omitzero"`
	Type          int             `json:"type"`
	Name          string          `json:"name"`
	Description   string          `json:"description"`
	Options       []commandOption `json:"options,omitempty"`

	raw json.RawMessage
}

func (s *session) commands(ctx context.Context, info sdk.ChannelInfo) ([]command, map[snowflake.ID]string, error) {
	route := "/channels/" + info.ID.String() + "/application-command-index"
	if !info.GuildID.IsZero() {
		route = "/guilds/" + info.GuildID.String() + "/application-command-index"
	}
	var index struct {
		Applications []struct {
			ID   snowflake.ID `json:"id"`
			Name string       `json:"name"`
		} `json:"applications"`
		Commands []json.RawMessage `json:"application_commands"`
	}
	if err := s.get(ctx, route, nil, &index); err != nil {
		return nil, nil, explain(err)
	}
	apps := map[snowflake.ID]string{}
	for _, a := range index.Applications {
		apps[a.ID] = a.Name
	}
	var list []command
	for _, raw := range index.Commands {
		c := command{raw: raw}
		if json.Unmarshal(raw, &c) == nil && c.ID != 0 && cmp.Or(c.Type, 1) == 1 {
			list = append(list, c)
		}
	}
	return list, apps, nil
}

type commandsIn struct {
	ChannelID string `json:"channel_id" jsonschema:"channel, thread, DM or group DM ID"`
	Query     string `json:"query,omitempty" jsonschema:"part of the command's or app's name"`
}

func listCommands(ctx context.Context, s *session, in commandsIn) (any, error) {
	info, _, err := s.readChannel(ctx, in.ChannelID)
	if err != nil {
		return nil, err
	}
	list, apps, err := s.commands(ctx, info)
	if err != nil {
		return nil, err
	}
	type row struct {
		App string `json:"app"`
		command
	}
	query := strings.ToLower(in.Query)
	rows := []row{}
	for _, c := range list {
		if strings.Contains(strings.ToLower(c.Name), query) || strings.Contains(strings.ToLower(apps[c.ApplicationID]), query) {
			rows = append(rows, row{apps[c.ApplicationID], c})
		}
	}
	return map[string]any{"commands": rows, "types": "option types: 1 subcommand, 2 subcommand group, 3 text, 4 whole number, 5 true or false, 6 user, 7 channel, 8 role, 9 mentionable, 10 number"}, nil
}

type runIn struct {
	ChannelID     string         `json:"channel_id" jsonschema:"channel, thread, DM or group DM ID"`
	ApplicationID string         `json:"application_id" jsonschema:"app ID from list_commands"`
	Command       string         `json:"command" jsonschema:"command name, with its subcommand after a space"`
	Options       map[string]any `json:"options,omitempty" jsonschema:"option values by name"`
}

func runCommand(ctx context.Context, s *session, in runIn) (any, error) {
	app, err := parseID("application_id", in.ApplicationID)
	if err != nil {
		return nil, err
	}
	names := strings.Fields(strings.TrimPrefix(in.Command, "/"))
	if len(names) == 0 {
		return nil, errNoCommand
	}
	info, held, err := s.writeChannel(ctx, in.ChannelID, "run_command", in)
	if held != nil || err != nil {
		return held, err
	}
	list, _, err := s.commands(ctx, info)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(c command) bool { return c.ApplicationID == app && c.Name == names[0] })
	if i < 0 {
		return nil, errNoCommand
	}
	c := list[i]
	options, err := commandOptions(c.Options, names[1:], in.Options)
	if err != nil {
		return nil, err
	}
	data := map[string]any{"version": c.Version, "id": c.ID, "name": c.Name, "type": 1, "options": options, "application_command": c.raw, "attachments": []any{}}
	if c.GuildID != 0 {
		data["guild_id"] = c.GuildID
	}
	return s.interact(ctx, info, 2, app, data, nil)
}

func commandOptions(defs []commandOption, sub []string, values map[string]any) ([]map[string]any, error) {
	if len(sub) > 0 {
		i := slices.IndexFunc(defs, func(o commandOption) bool { return o.Name == sub[0] && o.Type <= 2 })
		if i < 0 {
			return nil, errNoCommand
		}
		inner, err := commandOptions(defs[i].Options, sub[1:], values)
		return []map[string]any{{"type": defs[i].Type, "name": defs[i].Name, "options": inner}}, err
	}
	out := []map[string]any{}
	for _, o := range defs {
		if o.Type <= 2 {
			return nil, fmt.Errorf("choose a subcommand such as %q", o.Name)
		}
		value, present := values[o.Name]
		if !present {
			if o.Required {
				return nil, fmt.Errorf("option %q is required", o.Name)
			}
			continue
		}
		out = append(out, map[string]any{"type": o.Type, "name": o.Name, "value": value})
	}
	for name := range values {
		if !slices.ContainsFunc(defs, func(o commandOption) bool { return o.Name == name }) {
			return nil, fmt.Errorf("the command has no option %q", name)
		}
	}
	return out, nil
}

type statusIn struct {
	Status  string  `json:"status,omitempty" jsonschema:"online status"`
	Text    *string `json:"text,omitempty" jsonschema:"custom status text, empty to clear"`
	Emoji   string  `json:"emoji,omitempty" jsonschema:"Unicode emoji of the custom status"`
	Minutes int     `json:"minutes,omitempty" jsonschema:"minutes until the custom status ends, 0 for never"`
}

func setStatus(ctx context.Context, s *session, in statusIn) (any, error) {
	status := map[string]any{}
	if in.Status != "" {
		status["status"] = in.Status
	}
	if in.Text != nil {
		custom := map[string]any{}
		if *in.Text != "" || in.Emoji != "" {
			custom["text"], custom["emojiName"] = *in.Text, in.Emoji
			if in.Minutes > 0 {
				custom["expiresAtMs"] = strconv.FormatInt(time.Now().Add(time.Duration(in.Minutes)*time.Minute).UnixMilli(), 10)
			}
		}
		status["customStatus"] = custom
	}
	if len(status) == 0 {
		return nil, errors.New("set status or text")
	}
	held, err := s.useClass(ctx, ClassProfile, "set_status", in)
	if held != nil || err != nil {
		return held, err
	}
	patch, err := jsonrpc.Marshal(map[string]any{"status": status})
	if err != nil {
		return nil, err
	}
	if err := s.d.UpdateUserSettings(ctx, patch); err != nil {
		return nil, explain(err)
	}
	return map[string]bool{"ok": true}, nil
}

func messageTools(srv toolServer) {
	write := func(name, title, desc string) mcpframework.Tool {
		return mcpframework.Tool{Name: name, Title: title, Description: desc, Class: mcpframework.Write}
	}
	readOnly := func(name, title, desc string) mcpframework.Tool {
		return mcpframework.Tool{Name: name, Title: title, Description: desc, Class: mcpframework.Read, Exposes: exposes}
	}
	srv.Tool(write("forward_message", "Forward message", "Forwards a message to another channel or DM."), AreaMessages, needsWrite, forwardMessage)
	srv.Tool(readOnly("list_components", "List buttons and menus", "Lists the buttons and menus of an app's message."), AreaMessages, "", listComponents)
	srv.Tool(write("press_button", "Press button", "Presses a button of an app's message, or chooses from its menu."), AreaMessages, needsWrite, pressButton)
	srv.Tool(readOnly("list_commands", "List app commands", "Lists the slash commands that apps offer in a channel, with their options."), AreaMessages, "", listCommands)
	srv.Tool(write("run_command", "Run app command", "Runs a slash command of an app."), AreaMessages, needsWrite, runCommand)
	srv.Tool(write("create_sticker", "Create sticker", "Adds a sticker to a server."), AreaExpressions, needsManage, createSticker)
	srv.Tool(mcpframework.Tool{Name: "set_status", Title: "Set status", Class: mcpframework.Write,
		Description: "Changes the user's online status or custom status.",
		Properties:  map[string]func(*jsonschema.Schema){"status": mcpframework.Enum("online", "idle", "dnd", "invisible")}}, AreaProfile, needs(ClassProfile), setStatus)
}

type stickerIn struct {
	GuildID     string `json:"guild_id" jsonschema:"server ID"`
	Name        string `json:"name" jsonschema:"sticker name, 2 to 30 characters"`
	Tags        string `json:"tags" jsonschema:"related emoji"`
	Description string `json:"description,omitempty" jsonschema:"description, 2 to 100 characters"`
	Image       string `json:"image" jsonschema:"320 by 320 PNG, APNG or GIF of at most 512 KB, as a data URI"`
}

func createSticker(ctx context.Context, s *session, in stickerIn) (any, error) {
	kind, encoded, ok := strings.Cut(strings.TrimPrefix(in.Image, "data:"), ";base64,")
	data, err := base64.StdEncoding.DecodeString(encoded)
	suffix, known := map[string]string{"image/png": ".png", "image/apng": ".png", "image/gif": ".gif"}[kind]
	if !ok || err != nil || !known {
		return nil, errors.New("image must be a base64 data URI of a PNG, APNG or GIF")
	}
	guild, held, err := s.useGuild(ctx, in.GuildID, "create_sticker", in, needsManage)
	if held != nil || err != nil {
		return held, err
	}
	res, err := s.d.CreateSticker(ctx, guild, sdk.Sticker{Name: in.Name, Description: in.Description, Tags: in.Tags,
		Filename: "sticker" + suffix, ContentType: kind, Data: data})
	if err != nil {
		return nil, explain(err)
	}
	return (&action{keep: stickerKeep}).answer(s, res)
}

func forumPost(in threadIn, archive int) (map[string]any, error) {
	if in.Content == "" {
		return nil, errors.New("a forum post needs content")
	}
	body := map[string]any{"name": in.Name, "auto_archive_duration": archive, "message": map[string]string{"content": in.Content}}
	if len(in.AppliedTags) > 0 {
		body["applied_tags"] = in.AppliedTags
	}
	return body, nil
}

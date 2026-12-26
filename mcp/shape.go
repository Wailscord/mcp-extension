package mcp

import (
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"slices"
	"strings"
	"time"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/snowflake"
)

type debugInfo struct {
	Created             time.Time  `json:"created"`
	GameInviteExpiresAt *time.Time `json:"game_invite_expires_at,omitempty"`
}

func (s *session) debugOf(id snowflake.ID) *debugInfo {
	if id.IsZero() || !s.debugEnabled() {
		return nil
	}
	return &debugInfo{Created: id.Timestamp()}
}

type user struct {
	ID            snowflake.ID `json:"id"`
	Username      string       `json:"username"`
	GlobalName    string       `json:"global_name,omitempty"`
	Discriminator string       `json:"discriminator,omitempty"`
	Bot           bool         `json:"bot,omitempty"`
	System        bool         `json:"system,omitempty"`
	Debug         *debugInfo   `json:"debug,omitempty"`
}

func (u *user) trim(s *session) {
	if u.Discriminator == "0" {
		u.Discriminator = ""
	}
	u.Debug = s.debugOf(u.ID)
}

type attachmentData struct {
	ID           snowflake.ID    `json:"id"`
	Filename     string          `json:"filename"`
	URL          string          `json:"url,omitempty"`
	ContentType  string          `json:"content_type,omitempty"`
	Size         discord.FlexInt `json:"size,omitempty"`
	Description  string          `json:"description,omitempty"`
	Width        int             `json:"width,omitempty"`
	Height       int             `json:"height,omitempty"`
	DurationSecs float64         `json:"duration_secs,omitempty"`
}

type attachment struct {
	attachmentData
	Debug *debugInfo `json:"debug,omitempty"`
	shown bool
}

func (a *attachment) UnmarshalJSON(data []byte) error {
	const thumbnail = 1 << 1
	var file struct {
		attachmentData
		Flags     discord.FlexInt `json:"flags"`
		Spoiler   bool            `json:"is_spoiler"`
		Ephemeral bool            `json:"ephemeral"`
	}
	*a = attachment{}
	if jsonv2.Unmarshal(data, &file) != nil || file.Size < 0 || file.Width < 0 || file.Height < 0 || file.DurationSecs < 0 ||
		file.Flags&(thumbnail|concealedMedia) != 0 || file.Spoiler || file.Ephemeral || strings.HasPrefix(file.Filename, "SPOILER_") {
		return nil
	}
	a.attachmentData = file.attachmentData
	return nil
}

func (s *session) trimAttachments(files []attachment, flags discord.FlexInt, hidden bool) []attachment {
	if len(files) == 0 {
		return nil
	}
	files = slices.DeleteFunc(files, func(f attachment) bool { return f.ID == 0 || flags&componentsV2 != 0 && !f.shown })
	for i := range files {
		if hidden {
			files[i].URL = ""
		}
		files[i].Debug = s.debugOf(files[i].ID)
	}
	return files
}

type pollMedia struct {
	Text  string `json:"text,omitempty"`
	Emoji *struct {
		ID       string `json:"id,omitempty"`
		Name     string `json:"name,omitempty"`
		Animated bool   `json:"animated,omitempty"`
	} `json:"emoji,omitempty"`
}

type poll struct {
	Question pollMedia `json:"question"`
	Answers  []struct {
		AnswerID  int       `json:"answer_id"`
		PollMedia pollMedia `json:"poll_media"`
	} `json:"answers"`
	Expiry           *time.Time `json:"expiry,omitempty"`
	AllowMultiselect bool       `json:"allow_multiselect"`
	LayoutType       int        `json:"layout_type"`
	Results          *struct {
		IsFinalized  bool `json:"is_finalized"`
		AnswerCounts []struct {
			ID    int `json:"id"`
			Count int `json:"count"`
		} `json:"answer_counts"`
	} `json:"results,omitempty"`
}

type themeField struct{ *discord.SharedTheme }

func (f *themeField) UnmarshalJSON(data []byte) error {
	var wire struct {
		Colors        []string `json:"colors"`
		GradientAngle int      `json:"gradient_angle"`
		BaseMix       *int     `json:"base_mix"`
		BaseTheme     *int     `json:"base_theme"`
	}
	f.SharedTheme = nil
	if jsonv2.Unmarshal(data, &wire) != nil || wire.BaseTheme == nil || wire.BaseMix == nil {
		return nil
	}
	theme := discord.SharedTheme{Colors: wire.Colors, GradientAngle: wire.GradientAngle, BaseMix: *wire.BaseMix, BaseTheme: *wire.BaseTheme}
	if theme.Valid() {
		f.SharedTheme = &theme
	}
	return nil
}

type pollField struct{ *poll }

func (p *pollField) UnmarshalJSON(data []byte) error {
	var decoded poll
	if err := jsonv2.Unmarshal(data, &decoded); err != nil || len(decoded.Answers) == 0 {
		p.poll = nil
		return nil
	}
	p.poll = &decoded
	return nil
}

type reaction struct {
	Emoji struct {
		ID   string `json:"id,omitempty"`
		Name string `json:"name"`
	} `json:"emoji"`
	Count int  `json:"count"`
	Me    bool `json:"me,omitempty"`
}

type reference struct {
	Type      int    `json:"type,omitempty"`
	MessageID string `json:"message_id,omitempty"`
	ChannelID string `json:"channel_id,omitempty"`
	GuildID   string `json:"guild_id,omitempty"`
}

type componentFields struct {
	Components    json.RawMessage `json:"components,omitempty"`
	ComponentText string          `json:"component_text,omitempty"`
}

func (c *componentFields) trimComponents(flags discord.FlexInt, files []attachment) {
	raw := c.Components
	*c = componentFields{}
	if flags&componentsV2 != 0 {
		c.ComponentText = componentText(raw, files)
	}
}

func componentText(raw []byte, files []attachment) string {
	var blocks []jsontext.Value
	if len(raw) == 0 || jsonv2.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var text strings.Builder
	appendComponentText(&text, blocks, files)
	return text.String()
}

func showComponentFile(raw jsontext.Value, files []attachment) {
	var media struct {
		URL   string          `json:"url"`
		Flags discord.FlexInt `json:"flags"`
	}
	if len(files) == 0 || len(raw) == 0 || jsonv2.Unmarshal(raw, &media) != nil || media.URL == "" || media.Flags&concealedMedia != 0 {
		return
	}
	ref, local := strings.CutPrefix(media.URL, "attachment://")
	for i := range files {
		file := &files[i]
		if local && ref != "" && (file.Filename == ref || file.ID.String() == ref) || !local && file.URL == media.URL {
			file.shown = true
			return
		}
	}
}

func showSectionThumbnail(raw jsontext.Value, files []attachment) {
	var side struct {
		Type    int            `json:"type"`
		Spoiler bool           `json:"spoiler"`
		Media   jsontext.Value `json:"media"`
	}
	if len(files) > 0 && len(raw) > 0 && jsonv2.Unmarshal(raw, &side) == nil && side.Type == 11 && !side.Spoiler {
		showComponentFile(side.Media, files)
	}
}

func appendComponentText(text *strings.Builder, blocks []jsontext.Value, files []attachment) {
	const (
		section      = 9
		textDisplay  = 10
		thumbnail    = 11
		mediaGallery = 12
		file         = 13
		container    = 17
		collapsible  = 24
		sectionV2    = 29
	)
	for _, raw := range blocks {
		var block struct {
			Type       int              `json:"type"`
			Spoiler    bool             `json:"spoiler"`
			Content    string           `json:"content"`
			Components []jsontext.Value `json:"components"`
			Items      []jsontext.Value `json:"items"`
			Media      jsontext.Value   `json:"media"`
			File       jsontext.Value   `json:"file"`
			Accessory  jsontext.Value   `json:"accessory"`
			Leading    jsontext.Value   `json:"leading_accessory"`
			Trailing   jsontext.Value   `json:"trailing_accessory"`
		}
		if jsonv2.Unmarshal(raw, &block) != nil || block.Spoiler {
			continue
		}
		switch block.Type {
		case section, sectionV2, container:
			appendComponentText(text, block.Components, files)
			if block.Type == section {
				showSectionThumbnail(block.Accessory, files)
			} else if block.Type == sectionV2 {
				showSectionThumbnail(block.Leading, files)
				showSectionThumbnail(block.Trailing, files)
			}
		case thumbnail:
			showComponentFile(block.Media, files)
		case file:
			showComponentFile(block.File, files)
		case mediaGallery, collapsible:
			if block.Type == mediaGallery && len(files) == 0 {
				continue
			}
			for _, item := range block.Items {
				var row struct {
					Spoiler    bool             `json:"spoiler"`
					Components []jsontext.Value `json:"components"`
					Media      jsontext.Value   `json:"media"`
				}
				if jsonv2.Unmarshal(item, &row) != nil || row.Spoiler {
					continue
				}
				if block.Type == mediaGallery {
					showComponentFile(row.Media, files)
				} else {
					appendComponentText(text, row.Components, files)
				}
			}
		case textDisplay:
			if block.Content == "" {
				continue
			}
			if text.Len() != 0 {
				text.WriteByte('\n')
			}
			text.WriteString(block.Content)
		}
	}
}

type snapshot struct {
	Message struct {
		componentFields
		stickerFields
		Content     string          `json:"content,omitempty"`
		Timestamp   string          `json:"timestamp,omitempty"`
		Attachments []attachment    `json:"attachments,omitempty"`
		Embeds      embeds          `json:"embeds,omitempty"`
		Flags       discord.FlexInt `json:"flags,omitempty"`
	} `json:"message"`
}

type stickerFields struct {
	StickerItems []discord.StickerItem `json:"sticker_items,omitempty"`
	Stickers     []discord.StickerItem `json:"stickers,omitempty"`
}

func (f *stickerFields) trimStickers() {
	if len(f.StickerItems) == 0 {
		f.StickerItems = f.Stickers
	}
	f.Stickers = nil
}

type gameFields struct {
	Activity         *json.RawMessage `json:"activity,omitempty"`
	Application      *json.RawMessage `json:"application,omitempty"`
	ApplicationID    *json.RawMessage `json:"application_id,omitempty"`
	ActivityInstance *json.RawMessage `json:"activity_instance,omitempty"`
	Invite           *gameInvite      `json:"game_invite,omitempty"`
}

type gameInvite struct {
	Kind        string       `json:"kind"`
	Application snowflake.ID `json:"application_id"`
	Name        string       `json:"name,omitempty"`
}

func (g *gameFields) trimGame(flags discord.FlexInt) {
	action, application, applicationID, instance := g.Activity, g.Application, g.ApplicationID, g.ActivityInstance
	*g = gameFields{}
	if action == nil || application == nil || instance != nil || flags&embedsHidden != 0 {
		return
	}
	var activity struct {
		Type int `json:"type"`
	}
	var app struct {
		ID   snowflake.ID `json:"id"`
		Name string       `json:"name"`
	}
	var id snowflake.ID
	if jsonv2.Unmarshal(*action, &activity) != nil || activity.Type != 1 && activity.Type != 5 ||
		jsonv2.Unmarshal(*application, &app) != nil || app.ID == 0 ||
		applicationID != nil && (jsonv2.Unmarshal(*applicationID, &id) != nil || id != app.ID) {
		return
	}
	kind := "invite"
	if activity.Type == 5 {
		kind = "join_request"
	}
	g.Invite = &gameInvite{Kind: kind, Application: app.ID, Name: app.Name}
}

type message struct {
	componentFields
	stickerFields
	gameFields
	ID                snowflake.ID    `json:"id"`
	ChannelID         snowflake.ID    `json:"channel_id"`
	Type              int             `json:"type"`
	Author            *user           `json:"author,omitempty"`
	Content           string          `json:"content"`
	Timestamp         string          `json:"timestamp,omitempty"`
	EditedTimestamp   string          `json:"edited_timestamp,omitempty"`
	Pinned            bool            `json:"pinned,omitempty"`
	MentionEveryone   bool            `json:"mention_everyone,omitempty"`
	Mentions          []user          `json:"mentions,omitempty"`
	MentionRoles      []string        `json:"mention_roles,omitempty"`
	Attachments       []attachment    `json:"attachments,omitempty"`
	Embeds            embeds          `json:"embeds,omitempty"`
	Reactions         []reaction      `json:"reactions,omitempty"`
	MessageReference  *reference      `json:"message_reference,omitempty"`
	ReferencedMessage *message        `json:"referenced_message,omitempty"`
	MessageSnapshots  []snapshot      `json:"message_snapshots,omitempty"`
	Poll              pollField       `json:"poll,omitzero"`
	Theme             themeField      `json:"shared_client_theme,omitzero"`
	Flags             discord.FlexInt `json:"flags,omitempty"`
	Debug             *debugInfo      `json:"debug,omitempty"`
}

func decodeMessage(raw json.RawMessage) (message, bool) {
	var m message
	if json.Unmarshal(raw, &m) != nil || m.ID.IsZero() || m.Flags&discord.MessageFlagsLocalOnly != 0 {
		return message{}, false
	}
	return m, true
}

func (s *session) message(raw json.RawMessage, info sdk.ChannelInfo) (message, bool) {
	m, ok := decodeMessage(raw)
	if !ok || m.ChannelID != info.ID {
		return message{}, false
	}
	s.trimMessage(&m, info.DownloadsHidden)
	return m, true
}

func (s *session) trimBody(m *message) {
	if len(m.MessageSnapshots) > 0 || m.MessageReference != nil && m.MessageReference.Type == 1 {
		m.Theme = themeField{}
	}
	m.trimComponents(m.Flags, m.Attachments)
	m.trimStickers()
	if m.Author != nil {
		m.Author.trim(s)
	}
	for i := range m.Mentions {
		m.Mentions[i].trim(s)
	}
	m.trimGame(m.Flags)
	m.Debug = s.debugOf(m.ID)
	if m.Invite != nil && m.Debug != nil {
		expires := discord.GameInviteExpiry(m.ID)
		m.Debug.GameInviteExpiresAt = &expires
	}
}

func (s *session) trimMessage(m *message, downloadsHidden bool) {
	s.trimBody(m)
	m.Embeds = m.Embeds.visible(m.Flags, downloadsHidden)
	if m.Poll.poll != nil {
		m.Attachments = nil
	} else {
		m.Attachments = s.trimAttachments(m.Attachments, m.Flags, downloadsHidden)
	}
	if m.MessageReference == nil && m.ReferencedMessage == nil && len(m.MessageSnapshots) == 0 {
		return
	}
	source, ok := s.readableReference(m)
	if !ok {
		m.MessageReference, m.ReferencedMessage, m.MessageSnapshots = nil, nil, nil
		return
	}
	for i := range m.MessageSnapshots {
		snap := &m.MessageSnapshots[i].Message
		snap.trimComponents(snap.Flags, snap.Attachments)
		snap.trimStickers()
		hidden := downloadsHidden || source.DownloadsHidden
		snap.Embeds = snap.Embeds.visible(snap.Flags|m.Flags, hidden)
		snap.Attachments = s.trimAttachments(snap.Attachments, snap.Flags, hidden)
	}
	if r := m.ReferencedMessage; r != nil {
		r.Embeds, r.Attachments, r.Reactions, r.Mentions = nil, nil, nil, nil
		s.trimBody(r)
		r.MessageReference, r.ReferencedMessage, r.MessageSnapshots = nil, nil, nil
	}
}

func (s *session) readableReference(m *message) (source sdk.ChannelInfo, ok bool) {
	ref := m.MessageReference
	if ref != nil && ref.ChannelID != "" && ref.ChannelID != m.ChannelID.String() {
		id, err := snowflake.Parse(ref.ChannelID)
		if err != nil {
			return source, false
		}
		if source, ok = s.historyChannel(id); !ok {
			return source, false
		}
	}
	if len(m.MessageSnapshots) > 0 && (ref == nil || ref.ChannelID == "") {
		return source, false
	}
	for i := range m.MessageSnapshots {
		if m.MessageSnapshots[i].Message.Flags&discord.MessageFlagsLocalOnly != 0 {
			return source, false
		}
	}
	if r := m.ReferencedMessage; r != nil {
		if r.Flags&discord.MessageFlagsLocalOnly != 0 {
			return source, false
		}
		if r.ChannelID != m.ChannelID {
			return source, !r.ChannelID.IsZero() && (r.ChannelID == source.ID || s.historyReadable(r.ChannelID))
		}
	}
	return source, true
}

func (s *session) messages(info sdk.ChannelInfo, raws []json.RawMessage) []message {
	s = s.cached()
	out := make([]message, 0, len(raws))
	for _, raw := range raws {
		if m, ok := s.message(raw, info); ok {
			out = append(out, m)
		}
	}
	return out
}

type forumData struct {
	AvailableTags      []discord.ForumTag `json:"available_tags,omitempty"`
	DefaultForumLayout *int               `json:"default_forum_layout,omitempty"`
	DefaultSortOrder   *int               `json:"default_sort_order,omitempty"`
	DefaultTagSetting  string             `json:"default_tag_setting,omitempty"`
}

type channelData struct {
	forumData
	AppliedTags   []snowflake.ID `json:"applied_tags,omitempty"`
	ID            snowflake.ID   `json:"id"`
	Type          int            `json:"type"`
	GuildID       string         `json:"guild_id,omitempty"`
	Name          string         `json:"name,omitempty"`
	Topic         string         `json:"topic,omitempty"`
	ParentID      string         `json:"parent_id,omitempty"`
	Position      int            `json:"position,omitempty"`
	NSFW          bool           `json:"nsfw,omitempty"`
	LastMessageID string         `json:"last_message_id,omitempty"`
	OwnerID       string         `json:"owner_id,omitempty"`
	MessageCount  int            `json:"message_count,omitempty"`
	Metadata      *struct {
		Archived bool `json:"archived"`
		Locked   bool `json:"locked,omitempty"`
	} `json:"thread_metadata,omitempty"`
}

type channel struct {
	channelData
	Recipients    []user       `json:"recipients,omitempty"`
	Access        *access      `json:"access,omitempty"`
	Debug         *debugInfo   `json:"debug,omitempty"`
	StageID       snowflake.ID `json:"stage_instance_id,omitzero"`
	ApplicationID snowflake.ID `json:"application_id,omitzero"`
}

type access struct {
	Read          bool `json:"read"`
	Write         Mode `json:"write"`
	Manage        Mode `json:"manage,omitempty"`
	HistoryDenied bool `json:"historyDenied,omitempty"`
}

func accessOf(d Decision) *access {
	a := &access{Read: d.Read, Write: d.Write, HistoryDenied: d.HistoryDenied}
	if d.Manage.writable() {
		a.Manage = d.Manage
	}
	return a
}

type guildProps struct {
	Name        string `json:"name"`
	Icon        string `json:"icon,omitempty"`
	Description string `json:"description,omitempty"`
	OwnerID     string `json:"owner_id,omitempty"`
}

type roleColors struct {
	Primary   uint32 `json:"primary_color"`
	Secondary uint32 `json:"secondary_color"`
	Tertiary  uint32 `json:"tertiary_color,omitempty"`
}

type roleData struct {
	ID          snowflake.ID `json:"id"`
	Name        string       `json:"name"`
	Color       int          `json:"color,omitempty"`
	Colors      *roleColors  `json:"colors,omitempty"`
	Position    int          `json:"position"`
	Permissions string       `json:"permissions,omitempty"`
	Hoist       bool         `json:"hoist,omitempty"`
	Mentionable bool         `json:"mentionable,omitempty"`
	Managed     bool         `json:"managed,omitempty"`
}

type role struct {
	roleData
	Debug   *debugInfo `json:"debug,omitempty"`
	guildID snowflake.ID
}

func (r *role) UnmarshalJSON(data []byte) error {
	var wire struct {
		roleData
		GuildID *snowflake.ID `json:"guild_id"`
	}
	*r = role{}
	if jsonv2.Unmarshal(data, &wire) != nil || wire.ID == 0 || wire.GuildID != nil && *wire.GuildID == 0 {
		return nil
	}
	if c := wire.Colors; c != nil {
		if c.Primary == 0 || c.Secondary == 0 || c.Primary > 0xffffff || c.Secondary > 0xffffff || c.Tertiary > 0xffffff {
			wire.Colors = nil
		} else {
			wire.Color = int(c.Primary)
		}
	}
	r.roleData = wire.roleData
	if wire.GuildID != nil {
		r.guildID = *wire.GuildID
	}
	return nil
}

type guild struct {
	ID snowflake.ID `json:"id"`
	guildProps
	Properties  *guildProps `json:"properties,omitempty"`
	MemberCount int         `json:"member_count,omitempty"`
	Features    []string    `json:"features,omitempty"`
	Preview     bool        `json:"preview,omitempty"`
	Roles       []role      `json:"roles,omitempty"`
	Access      *access     `json:"access,omitempty"`
	Debug       *debugInfo  `json:"debug,omitempty"`
}

func decodeGuild(raw json.RawMessage) (guild, bool) {
	var g guild
	if json.Unmarshal(raw, &g) != nil || g.ID.IsZero() {
		return g, false
	}
	if g.Properties != nil {
		g.guildProps, g.Properties = *g.Properties, nil
	}
	return g, true
}

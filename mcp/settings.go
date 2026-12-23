package mcp

import (
	"errors"
	"slices"
	"strconv"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/Wailscord/app/sdk/settingsproto"
	"github.com/Wailscord/app/sdk/snowflake"
)

type deviceSettings struct {
	Zoom                          int     `json:"zoom"`
	FontSize                      int     `json:"fontSize"`
	MessageGroupSpacing           *int    `json:"messageGroupSpacing"`
	Saturation                    float64 `json:"saturation"`
	HighContrastMode              bool    `json:"highContrastMode"`
	SyncForcedColors              bool    `json:"syncForcedColors"`
	SwitchIconsEnabled            bool    `json:"switchIconsEnabled"`
	DesaturateUserColors          bool    `json:"desaturateUserColors"`
	RoleStyle                     string  `json:"roleStyle"`
	DisplayNameStylesEnabled      bool    `json:"displayNameStylesEnabled"`
	OfficialMessageStyle          string  `json:"officialMessageStyle"`
	ReducedMotion                 bool    `json:"reducedMotion"`
	SyncReducedMotion             bool    `json:"syncReducedMotion"`
	AlwaysShowLinkDecorations     bool    `json:"alwaysShowLinkDecorations"`
	MinToastSeconds               int     `json:"minToastSeconds"`
	Theme                         *string `json:"theme"`
	DarkSidebar                   *bool   `json:"darkSidebar"`
	UseSystemTheme                bool    `json:"useSystemTheme"`
	SyncProfileThemeWithUserTheme bool    `json:"syncProfileThemeWithUserTheme"`
	SubmitButtonEnabled           bool    `json:"submitButtonEnabled"`
	AppsButtonEnabled             bool    `json:"appsButtonEnabled"`
	ExpressionPickerFormat        string  `json:"expressionPickerFormat"`
	CondensePickerWhenNarrow      bool    `json:"condensePickerWhenNarrow"`
	EmojiButtonEnabled            bool    `json:"emojiButtonEnabled"`
	GIFButtonEnabled              bool    `json:"gifButtonEnabled"`
	StickerButtonEnabled          bool    `json:"stickerButtonEnabled"`
	Spellcheck                    bool    `json:"spellcheck"`
}

func (s *session) filterUserSettings(us, mask *settingsproto.PreloadedUserSettings) bool {
	filtered := false
	s = s.cached()
	hiddenGuild := func(id uint64) bool {
		hidden := !s.guildReadable(snowflake.ID(id))
		filtered = filtered || hidden
		return hidden
	}
	if folders := us.GuildFolders; folders != nil && mask.GuildFolders != nil {
		folders.GuildPositions = slices.DeleteFunc(folders.GuildPositions, hiddenGuild)
		folders.Folders = slices.DeleteFunc(folders.Folders, func(f *settingsproto.GuildFolder) bool {
			n := len(f.GuildIds)
			f.GuildIds = slices.DeleteFunc(f.GuildIds, hiddenGuild)
			return n > 0 && len(f.GuildIds) == 0
		})
	}
	if p := us.Privacy; p != nil && mask.Privacy != nil {
		p.RestrictedGuildIds = slices.DeleteFunc(p.RestrictedGuildIds, hiddenGuild)
		p.ActivityRestrictedGuildIds = slices.DeleteFunc(p.ActivityRestrictedGuildIds, hiddenGuild)
		p.ActivityJoiningRestrictedGuildIds = slices.DeleteFunc(p.ActivityJoiningRestrictedGuildIds, hiddenGuild)
		p.MessageRequestRestrictedGuildIds = slices.DeleteFunc(p.MessageRequestRestrictedGuildIds, hiddenGuild)
	}
	if t := us.TextAndImages; t != nil && mask.TextAndImages != nil {
		hiddenSection := func(section string) bool {
			id, err := strconv.ParseUint(section, 10, 64)
			return err == nil && hiddenGuild(id)
		}
		t.EmojiPickerCollapsedSections = slices.DeleteFunc(t.EmojiPickerCollapsedSections, hiddenSection)
		t.StickerPickerCollapsedSections = slices.DeleteFunc(t.StickerPickerCollapsedSections, hiddenSection)
		t.SoundboardPickerCollapsedSections = slices.DeleteFunc(t.SoundboardPickerCollapsedSections, hiddenSection)
	}
	if mask.Guilds != nil {
		guilds := us.GetGuilds().GetGuilds()
		for id, guild := range guilds {
			if hiddenGuild(id) {
				delete(guilds, id)
				continue
			}
			if sound := guild.JoinSound; sound != nil && hiddenGuild(sound.GuildId) {
				guild.JoinSound = nil
			}
			for channel := range guild.Channels {
				if !s.settingsChannel(snowflake.ID(id), snowflake.ID(channel)) {
					delete(guild.Channels, channel)
					filtered = true
				}
			}
		}
	}
	if mask.Favorites != nil && s.filterFavorites(us.GetFavorites().GetFavoriteChannels()) {
		filtered = true
	}
	if b := us.Broadcast; b != nil && mask.Broadcast != nil {
		b.AllowedGuildIds = slices.DeleteFunc(b.AllowedGuildIds, hiddenGuild)
	}
	return s.filterUserReferences(us, mask) || filtered
}

func (s *session) settingsChannel(guildID, channelID snowflake.ID) bool {
	info, d, ok := s.policy().lookupChannel(s.st(), channelID)
	return ok && d.Read && info.GuildID == guildID
}

func (s *session) filterFavorites(favorites map[uint64]*settingsproto.FavoriteChannel) bool {
	filtered := false
	for id, favorite := range favorites {
		if favorite.Type != settingsproto.FavoriteChannelType_CATEGORY && !s.channelReadable(snowflake.ID(id)) {
			delete(favorites, id)
			filtered = true
			continue
		}
		if parent := favorite.ParentId; parent != 0 && favorites[parent].GetType() != settingsproto.FavoriteChannelType_CATEGORY {
			favorite.ParentId = 0
			filtered = true
		}
	}
	return filtered
}

func (s *session) filterUserReferences(us, mask *settingsproto.PreloadedUserSettings) bool {
	filtered := false
	visible := s.visibleUsers()
	hidden := func(id uint64) bool {
		if visible(snowflake.ID(id)) {
			return false
		}
		filtered = true
		return true
	}
	if b := us.Broadcast; b != nil && mask.Broadcast != nil {
		b.AllowedUserIds = slices.DeleteFunc(b.AllowedUserIds, hidden)
	}
	if audio := us.AudioContextSettings; audio != nil && mask.AudioContextSettings != nil {
		for _, entries := range []map[uint64]*settingsproto.AudioContextSetting{audio.User, audio.Stream} {
			for id := range entries {
				if hidden(id) {
					delete(entries, id)
				}
			}
		}
	}
	return filtered
}

func (s *session) checkUserSettings(patch *settingsproto.PreloadedUserSettings, fields protectedEdit) (*int, error) {
	if !s.active() {
		return nil, errGrantChanged
	}
	if fields.parentOnly {
		return nil, errRestrictedSetting
	}
	if patch.GuildFolders != nil || patch.Guilds != nil {
		guilds, pass := s.st().Guilds(), s.cached()
		for _, raw := range guilds {
			if g, ok := decodeGuild(raw); !ok || !pass.guildReadable(g.ID) {
				return nil, errors.New("server folders and per-server settings require access to every server")
			}
		}
	} else if patch.Favorites == nil && patch.Privacy == nil && patch.Broadcast == nil && patch.AudioContextSettings == nil && patch.TextAndImages == nil {
		return nil, nil
	}
	raw, ok := s.st().Settings()
	if !ok {
		return nil, errors.New("current settings are unavailable")
	}
	var current settingsproto.PreloadedUserSettings
	if err := protojson.Unmarshal(raw, &current); err != nil {
		return nil, err
	}
	pass := s.cached()
	if pass.filterUserSettings(patch, patch) || pass.filterUserSettings(&current, patch) {
		return nil, errors.New("settings section contains entries outside this token's access")
	}
	if fields != (protectedEdit{}) && !fields.allowed(s.st().SettingsRestrictions(), patch, &current) {
		return nil, errRestrictedSetting
	}
	if current.Versions == nil {
		return nil, nil
	}
	return new(int(current.Versions.DataVersion)), nil
}

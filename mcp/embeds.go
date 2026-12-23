package mcp

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"net/url"
	"strings"

	"github.com/Wailscord/app/sdk/discord"
)

const (
	componentsV2     = 1 << 15
	embedsHidden     = 1<<2 | componentsV2
	warningContent   = 1<<4 | 1<<6 | 1<<7
	concealedMedia   = warningContent | 1<<3
	contentInventory = 1 << 5
)

type embedByline struct {
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

type embed struct {
	Type          string               `json:"type,omitempty"`
	Title         string               `json:"title,omitempty"`
	Description   string               `json:"description,omitempty"`
	URL           string               `json:"url,omitempty"`
	Timestamp     string               `json:"timestamp,omitempty"`
	Author        *embedByline         `json:"author,omitempty"`
	Provider      *embedByline         `json:"provider,omitempty"`
	Fields        []discord.EmbedField `json:"fields,omitempty"`
	ComponentText string               `json:"component_text,omitempty"`
	Footer        *struct {
		Text string `json:"text"`
	} `json:"footer,omitempty"`
	Image *struct {
		URL         string          `json:"url,omitempty"`
		Description string          `json:"description,omitempty"`
		Flags       discord.FlexInt `json:"flags,omitempty"`
	} `json:"image,omitempty"`
}

type mediaWarning struct {
	Flags discord.FlexInt `json:"flags"`
}

type embeds []embed

func (list *embeds) UnmarshalJSON(data []byte) error {
	*list = nil
	var entries []jsontext.Value
	if jsonv2.Unmarshal(data, &entries) != nil {
		return nil
	}
	for _, raw := range entries {
		var card struct {
			embed
			Flags      discord.FlexInt `json:"flags"`
			Components jsontext.Value  `json:"components"`
			Thumbnail  mediaWarning    `json:"thumbnail"`
			Video      mediaWarning    `json:"video"`
			Audio      mediaWarning    `json:"audio"`
		}
		if jsonv2.Unmarshal(raw, &card) != nil || card.Flags&(warningContent|contentInventory) != 0 ||
			(card.Thumbnail.Flags|card.Video.Flags|card.Audio.Flags)&concealedMedia != 0 {
			continue
		}
		e := card.embed
		e.ComponentText = ""
		switch e.Type {
		case "components":
			text := componentText(card.Components, nil)
			if text != "" {
				*list = append(*list, embed{Type: e.Type, ComponentText: text})
			}
			continue
		case "rich", "":
		case "link", "article", "image", "video", "gifv", "tweet", "audio", "text":
			e.Fields = nil
			if e.Type == "image" || e.Type == "video" || e.Type == "gifv" {
				e.Description = ""
			}
		default:
			continue
		}
		if e.Provider != nil && e.Provider.Name == "" {
			e.Provider = nil
		}
		if e.Author != nil && e.Author.Name == "" {
			e.Author = nil
		}
		if e.Image != nil {
			if e.Image.Flags&concealedMedia != 0 {
				continue
			}
			e.Image.Flags = 0
		}
		if e.URL != "" && reservedPreview(e.Type, e.URL) {
			continue
		}
		*list = append(*list, e)
	}
	return nil
}

func reservedPreview(kind, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return true
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	switch host {
	case "conjure.town", "conjure.city", "discord.gift":
		return true
	case "discord.com", "discordapp.com", "canary.discord.com", "ptb.discord.com", "canary.discordapp.com", "ptb.discordapp.com":
		return strings.HasPrefix(u.Path, "/gifts/") || kind == "article" && (strings.HasPrefix(u.Path, "/shop") ||
			strings.HasPrefix(u.Path, "/games/") || strings.HasPrefix(u.Path, "/users/") || strings.HasPrefix(u.Path, "/game-shop/") ||
			strings.HasPrefix(u.Path, "/channels/") && (strings.Contains(u.Path, "/shop") || strings.Contains(u.Path, "/game-shop/")))
	}
	return false
}

func (list embeds) visible(flags discord.FlexInt, hideDownloads bool) embeds {
	if flags&embedsHidden != 0 {
		return nil
	}
	out := list[:0]
	for i := range list {
		e := &list[i]
		if hideDownloads {
			e.URL = ""
			if e.Image != nil {
				e.Image.URL = ""
			}
			if e.Author != nil {
				e.Author.URL = ""
			}
			if e.Provider != nil {
				e.Provider.URL = ""
			}
		}
		if e.Image != nil && e.Image.URL == "" && e.Image.Description == "" {
			e.Image = nil
		}
		if e.Title != "" || e.Description != "" || e.URL != "" || e.Image != nil || e.Author != nil || e.Provider != nil ||
			e.Footer != nil || len(e.Fields) != 0 || e.ComponentText != "" || e.Timestamp != "" {
			out = append(out, *e)
		}
	}
	return out
}

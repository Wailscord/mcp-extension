package mcp

import (
	mcpframework "github.com/myoo-ai/mcp-framework"

	"github.com/Wailscord/app/sdk"
)

type Area string

const (
	AreaMessages     Area = "messages"
	AreaThreads      Area = "threads"
	AreaVoice        Area = "voice"
	AreaChannels     Area = "channels"
	AreaServer       Area = "server"
	AreaRoles        Area = "roles"
	AreaModeration   Area = "moderation"
	AreaExpressions  Area = "expressions"
	AreaEvents       Area = "events"
	AreaInvites      Area = "invites"
	AreaIntegrations Area = "integrations"
	AreaFriends      Area = "friends"
	AreaProfile      Area = "profile"
	AreaMembership   Area = "membership"
	AreaSettings     Area = "settings"
	AreaAPI          Area = "api"
	AreaExtensions   Area = "extensions"
)

type needs string

const (
	needsWrite     needs = "write"
	needsManage    needs = "manage"
	needsExtension needs = "extension"
)

type toolMeta struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Class       string `json:"class"`
	Area        Area   `json:"area"`
	Needs       needs  `json:"needs,omitempty"`
	Extension   string `json:"extension,omitempty"`
}

type toolset struct {
	*mcpframework.Server[*session]
	tools      []toolMeta
	index      map[string]toolMeta
	extensions []sdk.ToolProvider
}

func (t *toolset) meta(tool mcpframework.Tool, area Area, need needs) toolMeta {
	m := toolMeta{Name: tool.Name, Title: tool.Title, Description: tool.Description, Class: tool.Class.String(), Area: area, Needs: need}
	t.tools = append(t.tools, m)
	t.index[tool.Name] = m
	return m
}

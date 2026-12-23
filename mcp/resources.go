package mcp

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	mcpframework "github.com/myoo-ai/mcp-framework"
)

const resourceScheme = "discord"

func resources(srv *mcpframework.Server[*session]) {
	srv.Resources(resourceScheme, func(ctx context.Context, s *session, uri string) (*mcp.ReadResourceResult, error) {
		return s.run(ctx, func(ctx context.Context, call *session) (*mcp.ReadResourceResult, error) {
			return readResource(ctx, call, uri)
		})
	},
		mcpframework.Resource{URI: "discord://guild/{id}", Name: "guild", Title: "Server",
			Description: "A server's details and roles.", MIMEType: "application/json", Exposes: mcpframework.PrivateData},
		mcpframework.Resource{URI: "discord://channel/{id}", Name: "channel", Title: "Channel",
			Description: "A channel, thread, DM or group DM.", MIMEType: "application/json", Exposes: exposes},
		mcpframework.Resource{URI: "discord://channel/{id}/messages", Name: "messages", Title: "Messages",
			Description: "The latest 50 messages of a channel, newest first.", MIMEType: "application/json", Exposes: exposes},
	)
}

func listResources(_ context.Context, s *session) ([]mcpframework.Resource, error) {
	var out []mcpframework.Resource
	if s.policy().ClassAccess(ClassSettings).Read {
		out = append(out, mcpframework.Resource{URI: "discord://settings", Name: "settings", Title: "Settings",
			Description: "Account and notification settings, plus read-only device preferences.", MIMEType: "application/json", Exposes: mcpframework.PrivateData})
	}
	guilds, pass := s.st().Guilds(), s.cached()
	for _, raw := range guilds {
		g, ok := decodeGuild(raw)
		if !ok {
			continue
		}
		if _, visible := pass.visibleGuild(g.ID); !visible {
			continue
		}
		out = append(out, mcpframework.Resource{URI: "discord://guild/" + g.ID.String(), Name: "guild-" + g.ID.String(),
			Title: g.Name, MIMEType: "application/json", Exposes: mcpframework.PrivateData})
	}
	if !s.active() {
		return nil, errGrantChanged
	}
	return out, nil
}

func readResource(ctx context.Context, s *session, uri string) (*mcp.ReadResourceResult, error) {
	rest, _ := strings.CutPrefix(uri, resourceScheme+"://")
	parts := strings.Split(rest, "/")
	var v any
	var err error
	switch {
	case len(parts) == 1 && parts[0] == "settings":
		v, err = getSettings(ctx, s, noInput{})
	case len(parts) == 2 && parts[0] == "guild":
		v, err = getServer(ctx, s, guildIn{GuildID: parts[1]})
	case len(parts) == 2 && parts[0] == "channel":
		v, err = getChannel(ctx, s, channelIn{ChannelID: parts[1]})
	case len(parts) == 3 && parts[0] == "channel" && parts[2] == "messages":
		v, err = readMessages(ctx, s, readMessagesIn{ChannelID: parts[1]})
	default:
		return nil, mcp.ResourceNotFoundError(uri)
	}
	if errors.Is(err, errNotFound) {
		return nil, mcp.ResourceNotFoundError(uri)
	}
	if err != nil {
		return nil, err
	}
	b, err := mcpframework.Marshal(v)
	if err != nil {
		return nil, err
	}
	return &mcp.ReadResourceResult{Contents: []*mcp.ResourceContents{{URI: uri, MIMEType: "application/json", Text: string(b)}}}, nil
}

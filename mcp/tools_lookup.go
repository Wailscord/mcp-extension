package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/snowflake"
)

func (srv toolServer) lookupTools() {
	tool := func(name, title, about string) action {
		return action{name: name, title: title, about: about, class: read}
	}
	for _, t := range []struct {
		action
		area Area
		need needs
		run  func(context.Context, *session, map[string]any) (any, error)
	}{
		{tool("list_roles", "List roles", "Lists a server's roles from the highest to the lowest, with permission names."), AreaRoles, "", listRoles},
		{tool("get_server_settings", "Get server settings", "Returns the settings that edit_server changes."), AreaServer, needsManage, getServerSettings},
	} {
		t.on = onServerRead
		srv.Tool(t.definition(), t.area, t.need, t.run)
	}
	overwrites := tool("get_channel_permissions", "Get channel permissions", "Lists what roles and members may do in a channel beyond the server's permissions.")
	overwrites.on = onChannelManage
	srv.Tool(overwrites.definition(), AreaChannels, needsManage, getChannelPermissions)
}

func listRoles(_ context.Context, s *session, in map[string]any) (any, error) {
	id, err := s.readGuild(in["guild_id"].(string))
	if err != nil {
		return nil, err
	}
	raw, ok := s.st().Lookup(sdk.EntityGuild, id)
	g, valid := decodeGuild(raw)
	if !ok || !valid {
		return nil, notFound("server")
	}
	type row struct {
		ID          snowflake.ID `json:"id"`
		Name        string       `json:"name"`
		Position    int          `json:"position"`
		Color       int          `json:"color,omitempty"`
		Hoist       bool         `json:"hoist,omitempty"`
		Mentionable bool         `json:"mentionable,omitempty"`
		Managed     bool         `json:"managed,omitempty"`
		Permissions []string     `json:"permissions"`
	}
	rows := []row{}
	for _, r := range g.Roles {
		var bits discord.Permissions
		if r.ID.IsZero() || json.Unmarshal([]byte(`"`+cmp.Or(r.Permissions, "0")+`"`), &bits) != nil {
			continue
		}
		rows = append(rows, row{r.ID, r.Name, r.Position, r.Color, r.Hoist, r.Mentionable, r.Managed, namesOf(bits)})
	}
	slices.SortFunc(rows, func(a, b row) int { return cmp.Or(b.Position-a.Position, cmp.Compare(a.ID, b.ID)) })
	return map[string]any{"roles": rows}, nil
}

func getServerSettings(_ context.Context, s *session, in map[string]any) (any, error) {
	id, err := s.readGuild(in["guild_id"].(string))
	if err != nil {
		return nil, err
	}
	raw, ok := s.st().Lookup(sdk.EntityGuild, id)
	if !ok || !s.policy().GuildAccess(s.st(), id).Manage.writable() {
		return nil, notFound("server")
	}
	var g struct {
		Properties map[string]any `json:"properties"`
	}
	var all map[string]any
	if json.Unmarshal(raw, &g) != nil || json.Unmarshal(raw, &all) != nil {
		return nil, notFound("server")
	}
	for key, value := range g.Properties {
		all[key] = value
	}
	return s.trimAnswer(all, serverSettings), nil
}

func getChannelPermissions(ctx context.Context, s *session, in map[string]any) (any, error) {
	info, d, err := s.readChannel(ctx, in["channel_id"].(string))
	if err != nil {
		return nil, err
	}
	raw, ok := s.st().Lookup(sdk.EntityChannel, info.ID)
	if !ok || !d.Manage.writable() || info.GuildID.IsZero() {
		return nil, notFound("channel")
	}
	var c struct {
		Overwrites []struct {
			ID    snowflake.ID        `json:"id"`
			Type  json.RawMessage     `json:"type"`
			Allow discord.Permissions `json:"allow"`
			Deny  discord.Permissions `json:"deny"`
		} `json:"permission_overwrites"`
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, err
	}
	rows := []map[string]any{}
	for _, o := range c.Overwrites {
		kind := "role"
		if text := string(o.Type); text == "1" || text == `"1"` || text == `"member"` {
			kind = "member"
		}
		rows = append(rows, map[string]any{"id": o.ID, "type": kind, "allow": namesOf(o.Allow), "deny": namesOf(o.Deny)})
	}
	return map[string]any{"channel_id": info.ID, "overwrites": rows}, nil
}

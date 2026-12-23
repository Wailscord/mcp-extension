package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	mcpframework "github.com/myoo-ai/mcp-framework"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/jsonrpc"
	"github.com/Wailscord/app/sdk/snowflake"
)

const maxToolName = 64

func extensionTools(srv toolServer, log *slog.Logger) {
	for _, p := range srv.extensions {
		for _, t := range p.Tools {
			def, err := extensionTool(p, t)
			if err == nil && srv.index[def.Name].Name != "" {
				err = fmt.Errorf("another tool is already named %q", def.Name)
			}
			if err != nil {
				log.Warn("skip a tool of an extension", "extension", p.ID, "tool", t.Name, "err", err)
				continue
			}
			srv.Tool(def, AreaExtensions, needsExtension, func(ctx context.Context, s *session, in map[string]any) (any, error) {
				return s.callExtension(ctx, p, t, def.Name, in)
			})
			m := srv.index[def.Name]
			m.Extension = p.ID
			srv.index[def.Name], srv.tools[len(srv.tools)-1] = m, m
		}
	}
}

func extensionTool(p sdk.ToolProvider, t sdk.Tool) (mcpframework.Tool, error) {
	name := strings.ReplaceAll(p.ID, ".", "_") + "_" + t.Name
	if len(name) > maxToolName {
		return mcpframework.Tool{Name: name}, fmt.Errorf("tool name %q has more than %d characters", name, maxToolName)
	}
	schema := &jsonschema.Schema{Type: "object"}
	if len(t.Input) > 0 {
		if err := json.Unmarshal(t.Input, schema); err != nil {
			return mcpframework.Tool{Name: name}, err
		}
	}
	class := map[sdk.ToolClass]mcpframework.Class{sdk.ToolRead: mcpframework.Read, sdk.ToolWrite: mcpframework.Write,
		sdk.ToolDestructive: mcpframework.Destructive}[t.Class]
	return mcpframework.Tool{Name: name, Title: t.Title, Description: t.Description, Class: class, Exposes: exposes, InputSchema: schema}, nil
}

func (s *session) callExtension(ctx context.Context, p sdk.ToolProvider, t sdk.Tool, name string, in map[string]any) (any, error) {
	d := s.policy().ExtensionAccess(p.ID)
	if !d.Read {
		return nil, fmt.Errorf("this token may not use the extension %s. The user can allow it in Wailscord under %s", p.ID, grantPlace)
	}
	targets, limit, err := s.toolTargets(ctx, t, in)
	if err != nil {
		return nil, err
	}
	if t.Class != sdk.ToolRead {
		held, err := s.authorize(ctx, stricter(limit, s.actionMode(d.Write, name)), "write access to the extension", name, in)
		if held != nil || err != nil {
			return held, err
		}
		if targets, err = s.approvedTargets(ctx, t, in, targets); err != nil {
			return nil, err
		}
	}
	args, err := jsonrpc.Marshal(in)
	if err != nil {
		return nil, err
	}
	call := sdk.ToolCall{Name: t.Name, Arguments: args}
	for _, target := range targets {
		call.Targets = append(call.Targets, target.ToolTarget)
	}
	out, err := s.e.h.CallTool(ctx, p.ID, call)
	for _, before := range targets {
		if now, denied := s.toolTarget(ctx, before.Kind, before.IDs); denied != nil {
			return nil, denied
		} else if now.differs(before) {
			return nil, notFound(string(before.Kind))
		}
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

type checkedTarget struct {
	sdk.ToolTarget
	app sdk.ChannelAppBinding
}

func (t checkedTarget) differs(before checkedTarget) bool {
	return t.HistoryDenied && !before.HistoryDenied || t.app != before.app || t.ChannelID != before.ChannelID || t.GuildID != before.GuildID
}

func (s *session) approvedTargets(ctx context.Context, t sdk.Tool, in map[string]any, before []checkedTarget) ([]checkedTarget, error) {
	targets, limit, err := s.toolTargets(ctx, t, in)
	if err != nil {
		return nil, err
	}
	if limit == Deny {
		return nil, errors.New("this token has no write access to the target any more")
	}
	for i, target := range targets {
		if target.differs(before[i]) {
			return nil, notFound(string(target.Kind))
		}
	}
	return targets, nil
}

func (s *session) toolTargets(ctx context.Context, t sdk.Tool, in map[string]any) ([]checkedTarget, Mode, error) {
	var targets []checkedTarget
	limit := Allow
	for _, ref := range t.References {
		value, present := in[ref.Argument]
		if !present {
			continue
		}
		kind := ref.Kind
		if ref.KindFrom != "" {
			name, _ := in[ref.KindFrom].(string)
			kind = sdk.Entity(name)
		}
		ids, err := referenceIDs(kind, ref.Argument, value)
		if err != nil {
			return nil, Deny, err
		}
		target, err := s.toolTarget(ctx, kind, ids)
		if err != nil {
			return nil, Deny, err
		}
		if ref.Access == sdk.AccessWrite || ref.Access == sdk.AccessManage {
			mode, err := s.targetMode(kind, ids, ref.Access)
			if err != nil {
				return nil, Deny, err
			}
			limit = stricter(limit, mode)
		}
		targets = append(targets, target)
	}
	return targets, limit, nil
}

func referenceIDs(kind sdk.Entity, argument string, value any) ([]snowflake.ID, error) {
	list, ok := value.([]any)
	if !ok {
		list = []any{value}
	}
	want := 1
	switch kind {
	case sdk.EntityMessage, sdk.EntityMember, sdk.EntityRole, sdk.EntityEvent, sdk.EntityStage, sdk.EntitySound, sdk.EntityApplication:
		want = 2
	case sdk.EntityAttachment:
		want = 3
	}
	if len(list) != want {
		return nil, fmt.Errorf("%s takes %d IDs", kind, want)
	}
	ids := make([]snowflake.ID, len(list))
	for i, item := range list {
		text, _ := item.(string)
		id, err := parseID(argument, text)
		if err != nil {
			return nil, err
		}
		ids[i] = id
	}
	return ids, nil
}

func (s *session) targetMode(kind sdk.Entity, ids []snowflake.ID, access sdk.ToolAccess) (Mode, error) {
	var d Decision
	switch kind {
	case sdk.EntityChannel, sdk.EntityMessage, sdk.EntityAttachment, sdk.EntityStage:
		var ok bool
		if _, d, ok = s.policy().lookupChannel(s.st(), ids[0]); !ok {
			return Deny, notFound("channel")
		}
	case sdk.EntityGuild, sdk.EntityMember, sdk.EntityRole, sdk.EntityEvent, sdk.EntitySound:
		d = s.policy().GuildAccess(s.st(), ids[0])
	default:
		return Deny, errors.New("this kind of object cannot be changed by a tool")
	}
	if access == sdk.AccessManage {
		return d.Manage, nil
	}
	return d.Write, nil
}

func (s *session) toolTarget(ctx context.Context, kind sdk.Entity, ids []snowflake.ID) (checkedTarget, error) {
	target := checkedTarget{ToolTarget: sdk.ToolTarget{Kind: kind, IDs: ids}}
	switch kind {
	case sdk.EntityChannel:
		info, d, err := s.readChannel(ctx, ids[0].String())
		if err != nil {
			return target, err
		}
		target.DM, target.HistoryDenied = info.DM || info.GroupDM, d.HistoryDenied
		target.app = info.AppBinding()
		target.ApplicationID = target.app.ApplicationID
	case sdk.EntityApplication:
		target.app = s.applicationBinding(ids[0], ids[1])
		if target.ApplicationID = target.app.ApplicationID; target.ApplicationID == 0 {
			return target, notFound("application")
		}
	case sdk.EntityStage:
		if !s.stageReadable(ids[0], ids[1]) {
			return target, notFound("stage")
		}
	case sdk.EntityEvent:
		room, ok := s.eventRoom(ids[0], ids[1])
		if !ok {
			return target, notFound("event")
		}
		target.ChannelID = room
	case sdk.EntityEmoji, sdk.EntitySticker:
		if target.GuildID = s.expressionGuild(kind, ids[0]); target.GuildID == 0 {
			return target, notFound(string(kind))
		}
	default:
		return target, s.objectReadable(ctx, kind, ids)
	}
	return target, nil
}

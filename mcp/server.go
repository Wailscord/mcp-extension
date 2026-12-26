package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	mcpframework "github.com/myoo-ai/mcp-framework"
	"github.com/myoo-ai/mcp-framework/approval"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/jsonrpc"
	"github.com/Wailscord/app/sdk/snowflake"
)

type session struct {
	e      *instance
	tok    Token
	d      sdk.Discord
	opened *openedThread
	frozen *cachedView
}

func (s *session) policy() Policy { return s.tok.Policy }

func (s *session) debugEnabled() bool {
	i := slices.IndexFunc(s.e.tools.Load().extensions, func(p sdk.ToolProvider) bool { return p.ID == debugID })
	return i >= 0 && s.policy().ExtensionAccess(debugID).Read
}

var errNotFound = errors.New("not found")

func notFound(kind string) error { return fmt.Errorf("%s %w", kind, errNotFound) }

var errGrantChanged = errors.New("token access or Discord account changed")

func (s *session) active() bool {
	return s.e.tokens.account() == s.tok.AccountID && s.tok.grant.ctx.Err() == nil
}

func (s *session) run[T any](ctx context.Context, fn func(context.Context, *session) (T, error)) (T, error) {
	var zero T
	if !s.active() {
		return zero, errGrantChanged
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(s.tok.grant.ctx, cancel)
	defer stop()
	call := *s
	out, err := fn(sdk.WithLogin(ctx, s.tok.grant.login), &call)
	if !s.active() {
		return zero, errGrantChanged
	}
	return out, err
}

func (s *session) request(ctx context.Context, method, path string, q url.Values, body json.RawMessage) (json.RawMessage, error) {
	if !s.active() {
		return nil, errGrantChanged
	}
	return s.d.Request(ctx, method, path, q, body)
}

type toolServer struct{ *toolset }

func (srv toolServer) Tool[In any](t mcpframework.Tool, area Area, need needs, fn func(context.Context, *session, In) (any, error)) {
	srv.meta(t, area, need)
	srv.Server.Tool(t, func(ctx context.Context, s *session, in In) (any, error) {
		return s.run(ctx, func(ctx context.Context, call *session) (any, error) { return fn(ctx, call, in) })
	})
}

func (e *instance) newServer(extensions []sdk.ToolProvider) *toolset {
	srv := mcpframework.New(mcpframework.Options[*session]{
		Name:         serverName,
		Title:        "Wailscord",
		Version:      e.h.Manifest().Version,
		Authenticate: e.authenticate,
		Instructions: func(_ context.Context, s *session) string { return instructions(s) },
		Resources:    listResources,
		Approvals:    e.broker,
		Audit:        e.audit,
		Logger:       e.log,
		Unauthorized: "send a Wailscord MCP token as Authorization: Bearer <token>",
	})
	set := &toolset{Server: srv, index: map[string]toolMeta{}, extensions: extensions}
	readTools(toolServer{set})
	writeTools(toolServer{set})
	messageTools(toolServer{set})
	actionTools(toolServer{set})
	clientTools(toolServer{set})
	discoveryTools(toolServer{set})
	apiTools(toolServer{set})
	extensionTools(toolServer{set}, e.log)
	resources(srv)
	return set
}

func (e *instance) authenticate(r *http.Request) (*mcpframework.Identity, *session, error) {
	secret, ok := mcpframework.BearerToken(r)
	if !ok {
		return nil, nil, nil
	}
	hash := mcpframework.HashToken(secret)
	t, ok, saved, err := e.tokens.lookup(hash, time.Now())
	if err != nil {
		e.log.Warn("mcp record token use", "err", err)
	}
	if !ok && e.tokens.known(hash) {
		return nil, nil, mcpframework.Unauthorized("this token belongs to a Discord account that isn't signed in to Wailscord right now")
	}
	if !ok {
		return nil, nil, mcpframework.Unauthorized("unknown or revoked token")
	}
	if saved {
		e.h.Emit("tokens", e.tokens.list())
	}
	s := &session{e: e, tok: t, d: e.h.Discord()}
	scope, err := mcpframework.ParseScope(s.scope())
	if err != nil {
		return nil, nil, err
	}
	if !s.active() {
		return nil, nil, mcpframework.Unauthorized("unknown or revoked token")
	}
	id := &mcpframework.Identity{Subject: t.grant.subject, Name: t.Name, Token: t.Prefix, Scope: scope}
	return id, s, nil
}

func (s *session) scope() string {
	parts := []string{"discord://*"}
	for _, t := range s.e.tools.Load().tools {
		if s.policy().Offers(t) {
			parts = append(parts, t.Name)
		}
	}
	return strings.Join(parts, " ")
}

func instructions(s *session) string {
	var b strings.Builder
	b.WriteString("Wailscord is a Discord client. This server gives you the access of the token \"" + s.tok.Name + "\" to the user's Discord account.\n\n")
	b.WriteString("Access is decided per resource. Servers, channels, threads, DMs and group DMs you may not read are hidden and answer \"not found\". ")
	b.WriteString("Only listed tools are available. Each also needs access to its target: write for what a member does in a channel, manage for changing channels, servers and members. ")
	b.WriteString("Where access is set to ask, a call waits until the user approves it in Wailscord. If it is still pending, call the tool again with the same arguments later.\n\n")
	b.WriteString("Overrides resolve from the most specific level: thread, channel, category, server, class, default.\n\nAccess by class for this token:\n")
	p := s.policy()
	for _, c := range Classes {
		d := p.ClassAccess(c)
		fmt.Fprintf(&b, "- %s: read %s, write %s\n", c, yesNo(d.Read), d.Write)
	}
	b.WriteString(ungranted(s))
	b.WriteString("\nIDs are Discord snowflakes passed as strings. Messages are returned newest first.\n")
	return b.String()
}

const grantPlace = "Settings > MCP Server > the token > Extensions"

func ungranted(s *session) string {
	var ids []string
	for _, p := range s.e.tools.Load().extensions {
		if s.policy().Extensions[p.ID].Read == Inherit {
			ids = append(ids, p.ID)
		}
	}
	if len(ids) == 0 {
		return ""
	}
	return "\nThe user has not allowed this token to use the tools of these extensions: " + strings.Join(ids, ", ") +
		". They can allow it in Wailscord under " + grantPlace + ".\n"
}

func yesNo(v bool) string {
	if v {
		return "allowed"
	}
	return "denied"
}

func parseID(field, s string) (snowflake.ID, error) {
	id, err := snowflake.Parse(strings.TrimSpace(s))
	if err != nil || id.IsZero() {
		return 0, fmt.Errorf("%s must be a snowflake ID", field)
	}
	return id, nil
}

func (s *session) readChannel(ctx context.Context, raw string) (sdk.ChannelInfo, Decision, error) {
	id, err := parseID("channel_id", raw)
	if err != nil {
		return sdk.ChannelInfo{}, Decision{}, err
	}
	info, d, ok := s.policy().lookupChannel(s.st(), id)
	if !ok {
		if err := s.openThread(ctx, id); err != nil {
			return sdk.ChannelInfo{}, Decision{}, err
		}
		info, d, ok = s.policy().lookupChannel(s.st(), id)
	}
	if !ok || !d.Read {
		return sdk.ChannelInfo{}, Decision{}, notFound("channel")
	}
	return info, d, nil
}

func (s *session) readHistory(ctx context.Context, raw string) (sdk.ChannelInfo, error) {
	info, d, err := s.readChannel(ctx, raw)
	if err != nil {
		return sdk.ChannelInfo{}, err
	}
	if d.HistoryDenied {
		return sdk.ChannelInfo{}, notFound("channel")
	}
	return info, nil
}

func (s *session) historyChannel(id snowflake.ID) (sdk.ChannelInfo, bool) {
	info, d, ok := s.policy().lookupChannel(s.st(), id)
	return info, ok && d.Read && !d.HistoryDenied
}

func (s *session) historyReadable(id snowflake.ID) bool {
	_, ok := s.historyChannel(id)
	return ok
}

func (s *session) writeChannel(ctx context.Context, raw, tool string, args any) (sdk.ChannelInfo, *mcp.CallToolResult, error) {
	return s.useChannel(ctx, raw, tool, args, needsWrite)
}

func (s *session) manageChannel(ctx context.Context, raw, tool string, args any) (sdk.ChannelInfo, *mcp.CallToolResult, error) {
	return s.useChannel(ctx, raw, tool, args, needsManage)
}

func (s *session) useChannel(ctx context.Context, raw, tool string, args any, need needs) (sdk.ChannelInfo, *mcp.CallToolResult, error) {
	info, d, err := s.readChannel(ctx, raw)
	if err != nil {
		return info, nil, err
	}
	mode := s.actionMode(d.mode(need), tool)
	var target channelDestination
	if mode == Ask {
		var ok bool
		target, ok = destination(info, s.tok.AccountID)
		if !ok {
			return info, nil, errors.New("cannot confirm the channel destination")
		}
		args = reviewedAction{Destination: target, Action: args}
	}
	res, err := s.authorize(ctx, mode, string(need)+" access to the channel", tool, args)
	if err != nil || res != nil || mode != Ask {
		return info, res, err
	}
	s.opened = nil
	info, now, err := s.readChannel(ctx, raw)
	if err != nil {
		return info, nil, err
	}
	if !now.mode(need).writable() {
		return info, nil, errors.New("channel access changed during approval")
	}
	if !target.matches(info, s.tok.AccountID) {
		return info, nil, errors.New("channel destination changed during approval")
	}
	return info, nil, nil
}

func (s *session) useGuild(ctx context.Context, raw, tool string, args any, need needs) (snowflake.ID, *mcp.CallToolResult, error) {
	id, err := s.readGuild(raw)
	if err != nil {
		return 0, nil, err
	}
	mode := s.actionMode(s.policy().GuildAccess(s.st(), id).mode(need), tool)
	res, err := s.authorize(ctx, mode, string(need)+" access to the server", tool, args)
	if err != nil || res != nil || mode != Ask {
		return id, res, err
	}
	if !s.policy().GuildAccess(s.st(), id).mode(need).writable() {
		return id, nil, errors.New("server access changed during approval")
	}
	return id, nil, nil
}

func (s *session) useClass(ctx context.Context, c Class, tool string, args any) (*mcp.CallToolResult, error) {
	d := s.policy().ClassAccess(c)
	if !d.Read {
		return nil, notFound(string(c))
	}
	return s.authorize(ctx, s.actionMode(d.Write, tool), "write access to "+string(c), tool, args)
}

func (s *session) actionMode(rule Mode, tool string) Mode {
	t, ok := s.e.tools.Load().index[tool]
	if !ok {
		return Deny
	}
	if t.Class == "read" {
		if rule.writable() {
			return Allow
		}
		return Deny
	}
	return stricter(rule, s.policy().actionMode(t))
}

func (s *session) authorize(ctx context.Context, mode Mode, what, tool string, args any) (*mcp.CallToolResult, error) {
	if t := s.e.tools.Load().index[tool]; t.Class != "read" && s.policy().actionMode(t) == Deny {
		return nil, errors.New("this token does not allow that action")
	}
	switch mode {
	case Allow:
		return nil, nil
	case Ask:
		return s.hold(ctx, tool, args)
	}
	return nil, fmt.Errorf("this token has no %s", what)
}

func (s *session) hold(ctx context.Context, tool string, args any) (*mcp.CallToolResult, error) {
	raw, err := jsonrpc.Marshal(args)
	if err != nil {
		return nil, err
	}
	if !s.active() {
		return nil, errGrantChanged
	}
	if s.autoApproved(ctx, tool, raw) {
		return nil, nil
	}
	stop := mcpframework.KeepAlive(ctx, "waiting for approval in Wailscord")
	req, err := s.e.broker.Await(ctx, approval.Request{Server: serverName, Subject: s.tok.grant.subject, Name: s.tok.Name,
		Token: s.tok.Prefix, Tool: tool, Arguments: approval.Canonical(raw)}, s.e.hold)
	stop()
	if !s.active() {
		return nil, errGrantChanged
	}
	if err == nil && req.Status == approval.Used {
		return nil, nil
	}
	var msg string
	switch {
	case err != nil:
		msg = "The call was canceled while it waited for approval."
	case req.Status == approval.Denied:
		msg = cmp.Or(req.By, "The user") + " denied this call. Don't retry it unless they ask."
	case req.Status == approval.Expired:
		msg = "Nobody approved this call in time. Call the tool again to ask again."
	default:
		msg = "This call waits for the user's approval in Wailscord until " + req.Expires.UTC().Format("15:04 UTC") +
			". Call the tool again with the same arguments to wait for the decision."
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
		IsError: true,
		Meta:    mcp.Meta{"approval": map[string]any{"id": req.ID, "status": req.Status, "expires": req.Expires.UTC().Format(time.RFC3339)}},
	}, nil
}

func (s *session) visibleGuild(id snowflake.ID) (Decision, bool) {
	p, st := s.policy(), newCachedView(s.st())
	d := p.GuildAccess(st, id)
	if d.Read || d.ReadFrom == LevelDiscord {
		return d, d.Read
	}
	if p.Guilds[id].Read == Deny || !p.ClassAccess(ClassPublic).Read && !p.ClassAccess(ClassPrivate).Read {
		for cid, rule := range p.Channels {
			if rule.Read != Allow {
				continue
			}
			if info, grant, ok := p.lookupChannel(st, cid); ok && grant.Read && info.GuildID == id {
				return d, true
			}
		}
		return d, false
	}
	for _, raw := range st.Channels(id) {
		var c struct {
			ID snowflake.ID `json:"id"`
		}
		if json.Unmarshal(raw, &c) != nil {
			continue
		}
		if info, grant, ok := p.lookupChannel(st, c.ID); ok && grant.Read && info.GuildID == id {
			return d, true
		}
	}
	return d, false
}

func (s *session) guildReadable(id snowflake.ID) bool {
	return s.policy().GuildAccess(s.st(), id).Read
}

func (s *session) readGuild(raw string) (snowflake.ID, error) {
	id, err := parseID("guild_id", raw)
	if err != nil {
		return 0, err
	}
	if !s.guildReadable(id) {
		return 0, notFound("server")
	}
	return id, nil
}

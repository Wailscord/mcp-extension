package mcp

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	mcpframework "github.com/myoo-ai/mcp-framework"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/snowflake"
)

const (
	previewTime  = 30 * time.Minute
	previewWait  = 10 * time.Second
	previewCheck = 100 * time.Millisecond
	leaveTimeout = 10 * time.Second
)

var (
	errNoPreview   = errors.New("no preview of this token is open")
	errNotPreview  = errors.New("the user doesn't preview this server. Open it with preview_server first")
	errPreviewDeny = errors.New("this token has no read access to that server")
	errPreviewForm = errors.New("this server has no preview. The user has to apply for it in Wailscord")
	errPreviewLate = errors.New("Discord did not open the preview. The server may be restricted for the user's age or region")
)

func discoveryTools(srv toolServer) {
	srv.Tool(mcpframework.Tool{Name: "discover_servers", Title: "Discover servers", Class: mcpframework.Read, Exposes: mcpframework.UntrustedContent,
		Description: "Finds public servers in Discord's Server Discovery. A query returns 12 servers per page. Without one, it lists verified and partnered servers, 30 per page. " +
			"preview_server can read those with can_preview.",
		Properties: map[string]func(*jsonschema.Schema){
			"query":  func(s *jsonschema.Schema) { s.MaxLength = new(100) },
			"offset": mcpframework.Between(0, 2999),
		}}, AreaMembership, "", discoverServers)
	srv.Tool(mcpframework.Tool{Name: "preview_server", Title: "Preview server", Class: mcpframework.Write, Exposes: mcpframework.UntrustedContent,
		Description: "Opens a public server in preview mode without joining it. Tools that read, such as list_channels, read_messages and search_messages, then work there. " +
			"A new preview closes the last one. It also closes after 30 minutes, or when the user opens the server in Wailscord and leaves it. Call stop_preview when you are done."},
		AreaMembership, "", previewServer)
	srv.Tool(mcpframework.Tool{Name: "stop_preview", Title: "Stop preview", Class: mcpframework.Write,
		Description: "Closes the server that preview_server opened."}, AreaMembership, "", stopPreview)
	srv.Tool(mcpframework.Tool{Name: "join_previewed_server", Title: "Join previewed server", Class: mcpframework.Write,
		Description: "Makes the user a member of a server that is open in preview mode."}, AreaMembership, needs(ClassServers), joinPreviewedServer)
}

type discoverIn struct {
	Query      string `json:"query,omitempty" jsonschema:"words to search for"`
	CategoryID int    `json:"category_id,omitempty" jsonschema:"only this category of list_discovery_categories"`
	Language   string `json:"language,omitempty" jsonschema:"only servers in this language, for example en-US. Works only with query"`
	Offset     int    `json:"offset,omitempty" jsonschema:"number of servers to skip"`
}

type discoveredServer struct {
	ID          snowflake.ID `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description,omitempty"`
	Members     int          `json:"approximate_member_count,omitempty"`
	Online      int          `json:"approximate_presence_count,omitempty"`
	Language    string       `json:"preferred_locale,omitempty"`
	InviteCode  string       `json:"vanity_url_code,omitempty"`
	CanPreview  bool         `json:"can_preview"`
}

func discoveryRequest(in discoverIn) (string, url.Values, error) {
	q := url.Values{"offset": {strconv.Itoa(in.Offset)}}
	query := strings.TrimSpace(in.Query)
	if query == "" {
		if in.Language != "" {
			return "", nil, errors.New("language needs a query")
		}
		q.Set("limit", "30")
		if in.CategoryID != 0 {
			q.Set("categories", strconv.Itoa(in.CategoryID))
		}
		return "/discoverable-guilds", q, nil
	}
	q.Set("query", query)
	q.Set("limit", "12")
	q.Set("with_counts", "false")
	if in.CategoryID != 0 {
		q.Set("category_id", strconv.Itoa(in.CategoryID))
	}
	if in.Language != "" {
		q.Set("language_code", in.Language)
	}
	return "/discoverable-guilds/search", q, nil
}

func discoverServers(ctx context.Context, s *session, in discoverIn) (any, error) {
	path, q, err := discoveryRequest(in)
	if err != nil {
		return nil, err
	}
	var page struct {
		Guilds []struct {
			discoveredServer
			Features []string `json:"features"`
		} `json:"guilds"`
		Total      int `json:"total"`
		TotalCount int `json:"total_count"`
	}
	if err := s.get(ctx, path, q, &page); err != nil {
		return nil, explain(err)
	}
	servers := make([]discoveredServer, len(page.Guilds))
	for i, g := range page.Guilds {
		servers[i] = g.discoveredServer
		servers[i].CanPreview = slices.Contains(g.Features, "PREVIEW_ENABLED")
	}
	return map[string]any{"servers": servers, "total": cmp.Or(page.TotalCount, page.Total)}, nil
}

type preview struct {
	guild snowflake.ID
	login sdk.Login
	end   func()
}

func previewServer(ctx context.Context, s *session, in guildIn) (any, error) {
	id, err := parseID("guild_id", in.GuildID)
	if err != nil {
		return nil, err
	}
	if !s.policy().serverRule(id).Read {
		return nil, errPreviewDeny
	}
	if !s.st().CanViewGuild(id) {
		if _, known := s.st().Lookup(sdk.EntityGuild, id); known {
			return nil, notFound("server")
		}
		held, err := s.authorize(ctx, s.actionMode(Allow, "preview_server"), "access to previews", "preview_server", in)
		if held != nil || err != nil {
			return held, err
		}
		if err := s.openPreview(ctx, id); err != nil {
			return nil, err
		}
	}
	raw, _ := s.st().Lookup(sdk.EntityGuild, id)
	g, ok := decodeGuild(raw)
	if !ok || !s.guildReadable(id) {
		return nil, notFound("server")
	}
	return serverSummary{ID: g.ID, Name: g.Name, Description: g.Description, MemberCount: g.MemberCount, Preview: isLurking(s.st(), id, raw)}, nil
}

func (s *session) enterServer(ctx context.Context, id snowflake.ID, q url.Values) (form bool, err error) {
	res, err := s.request(ctx, http.MethodPut, "/guilds/"+id.String()+"/members/@me", q, json.RawMessage("{}"))
	if err != nil {
		return false, explain(err)
	}
	if len(res) == 0 {
		return false, nil
	}
	var answer struct {
		Form bool `json:"show_verification_form"`
	}
	if err := json.Unmarshal(res, &answer); err != nil {
		return false, err
	}
	return answer.Form, nil
}

func (s *session) openPreview(ctx context.Context, id snowflake.ID) error {
	form, err := s.enterServer(ctx, id, url.Values{"lurker": {"true"}, "session_id": {s.d.SessionID()}})
	if err != nil {
		return err
	}
	s.e.keepPreview(s.tok, id)
	if form {
		return errPreviewForm
	}
	ctx, cancel := context.WithTimeoutCause(ctx, previewWait, errPreviewLate)
	defer cancel()
	tick := time.NewTicker(previewCheck)
	defer tick.Stop()
	for !s.st().CanViewGuild(id) {
		select {
		case <-tick.C:
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
	return nil
}

func (e *instance) keepPreview(t Token, guild snowflake.ID) {
	ctx, cancel := context.WithTimeout(t.grant.ctx, previewTime)
	p := &preview{guild: guild, login: t.grant.login}
	stop := context.AfterFunc(ctx, func() {
		cancel()
		e.previews.CompareAndDelete(t.ID, p)
		e.dropPreview(p)
	})
	p.end = func() {
		stop()
		cancel()
	}
	last, replaced := e.previews.Swap(t.ID, p)
	if !replaced {
		return
	}
	old := last.(*preview)
	old.end()
	if old.guild != guild {
		e.dropPreview(old)
	}
}

func (e *instance) dropPreview(p *preview) {
	if err := e.leavePreview(p); err != nil {
		e.log.Warn("close preview", "err", err)
	}
}

func (e *instance) leavePreview(p *preview) error {
	ctx, cancel := context.WithTimeout(sdk.WithLogin(e.h.Context(), p.login), leaveTimeout)
	defer cancel()
	d := e.h.Discord()
	if ctx.Err() != nil || d.CurrentLogin() != p.login || !guildIsLurking(d.State(), p.guild) {
		return nil
	}
	_, err := d.Request(ctx, http.MethodDelete, "/users/@me/guilds/"+p.guild.String(), nil, json.RawMessage(`{"lurking":true}`))
	return err
}

func stopPreview(ctx context.Context, s *session, in noInput) (any, error) {
	held, err := s.authorize(ctx, s.actionMode(Allow, "stop_preview"), "access to previews", "stop_preview", in)
	if held != nil || err != nil {
		return held, err
	}
	open, ok := s.e.previews.Load(s.tok.ID)
	if !ok {
		return nil, errNoPreview
	}
	p := open.(*preview)
	if err := s.e.leavePreview(p); err != nil {
		return nil, explain(err)
	}
	s.e.previews.CompareAndDelete(s.tok.ID, p)
	p.end()
	return map[string]bool{"ok": true}, nil
}

func joinPreviewedServer(ctx context.Context, s *session, in guildIn) (any, error) {
	id, err := s.readGuild(in.GuildID)
	if err != nil {
		return nil, err
	}
	if !s.st().lurking(id) {
		return nil, errNotPreview
	}
	held, err := s.useClass(ctx, ClassServers, "join_previewed_server", in)
	if held != nil || err != nil {
		return held, err
	}
	form, err := s.enterServer(ctx, id, url.Values{"lurker": {"false"}})
	if err != nil {
		return nil, err
	}
	out := map[string]any{"ok": true}
	if form {
		out["note"] = "The user has to finish the server's membership form in Wailscord."
	}
	return out, nil
}

package mcp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	mcpframework "github.com/myoo-ai/mcp-framework"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/discord"
	"github.com/Wailscord/app/sdk/jsonrpc"
	"github.com/Wailscord/app/sdk/snowflake"
)

type action struct {
	name, title, about string
	area               Area
	class              mcpframework.Class
	on                 target
	method             string
	path               string
	params             []param
	reason             bool
	list               string
	only               func(sdk.ChannelInfo) error
	prepare            func(ctx context.Context, s *session, c *call) error
	keep               []string
}

type target int

const (
	onChannelHistory target = iota
	onChannelWrite
	onChannelManage
	onServerRead
	onServerWrite
	onServerManage
	onFriends
	onProfile
	onMembership
	onAnything
)

func (t target) needs() needs {
	switch t {
	case onChannelWrite, onServerWrite:
		return needsWrite
	case onChannelManage, onServerManage:
		return needsManage
	case onFriends:
		return needs(ClassRelationships)
	case onProfile:
		return needs(ClassProfile)
	case onMembership:
		return needs(ClassServers)
	}
	return ""
}

func (t target) channel() bool {
	return t == onChannelHistory || t == onChannelWrite || t == onChannelManage
}

func (t target) server() bool { return t == onServerRead || t == onServerWrite || t == onServerManage }

type call struct {
	in     map[string]any
	info   sdk.ChannelInfo
	guild  snowflake.ID
	method string
	path   string
	query  url.Values
	body   map[string]any
}

func (c *call) text(name string) string {
	v, _ := c.in[name].(string)
	return v
}

type place int

const (
	inBody place = iota
	inQuery
	inPath
	aside
)

type param struct {
	name, key string
	schema    *jsonschema.Schema
	required  bool
	place     place
	room      bool
	rooms     []string
	convert   func(any) (any, error)
	standard  string
}

func (p param) req() param           { p.required = true; return p }
func (p param) at(where place) param { p.place = where; return p }
func (p param) as(key string) param  { p.key = key; return p }
func (p param) inServer() param      { p.room = true; return p }
func (p param) or(v string) param    { p.standard = v; return p }

func (p param) orNull() param {
	p.schema.Types, p.schema.Type = []string{p.schema.Type, "null"}, ""
	return p
}

const idPattern = "^[0-9]{1,20}$"

func field(name, about, kind string) param {
	return param{name: name, key: name, schema: &jsonschema.Schema{Type: kind, Description: about}}
}

func text(name, about string, limit int) param {
	p := field(name, about, "string")
	p.schema.MaxLength = &limit
	return p
}

func id(name, about string) param {
	p := field(name, about, "string")
	p.schema.Pattern = idPattern
	return p
}

func pathID(name, about string) param { return id(name, about).at(inPath).req() }

func ids(name, about string) param {
	p := field(name, about, "array")
	p.schema.Items = &jsonschema.Schema{Type: "string", Pattern: idPattern}
	return p
}

func whole(name, about string, low, high float64) param {
	p := field(name, about, "integer")
	p.schema.Minimum, p.schema.Maximum = &low, &high
	return p
}

func flag(name, about string) param { return field(name, about, "boolean") }

func choice(name, about string, values ...any) param {
	kind := "string"
	if _, number := values[0].(int); number {
		kind = "integer"
	}
	p := field(name, about, kind)
	p.schema.Enum = values
	return p
}

func shaped(name, about, schema string) param {
	s := mcpframework.MustSchema(schema)
	s.Description = about
	return param{name: name, key: name, schema: s}
}

func image(name, about string) param {
	p := field(name, about+", as a data URI such as data:image/png;base64,...", "string")
	p.schema.Pattern = "^data:"
	return p
}

var permissionNames = func() []any {
	names := make([]any, len(discord.PermissionNames))
	for i, p := range discord.PermissionNames {
		names[i] = p.Name
	}
	return names
}()

func permissions(name, about string) param {
	p := field(name, about, "array")
	p.schema.Items = &jsonschema.Schema{Type: "string", Enum: permissionNames}
	p.convert = permissionBits
	return p
}

func permissionBits(v any) (any, error) {
	list, _ := v.([]any)
	var bits discord.Permissions
	for _, item := range list {
		i := slices.IndexFunc(discord.PermissionNames, func(p struct {
			Name string
			Bit  discord.Permissions
		}) bool {
			return p.Name == item
		})
		if i < 0 {
			return nil, fmt.Errorf("unknown permission %v", item)
		}
		bits |= discord.PermissionNames[i].Bit
	}
	return strconv.FormatUint(uint64(bits), 10), nil
}

func namesOf(bits discord.Permissions) []string {
	names := []string{}
	for _, p := range discord.PermissionNames {
		if bits&p.Bit != 0 {
			names = append(names, p.Name)
		}
	}
	return names
}

var placeholder = regexp.MustCompile(`\{(\w+)\}`)

func (a *action) targetParams() []param {
	switch {
	case a.on.channel():
		return []param{pathID("channel_id", "channel, thread, DM or group DM ID")}
	case a.on.server():
		return []param{pathID("guild_id", "server ID")}
	}
	return nil
}

func (a *action) schema() *jsonschema.Schema {
	s := &jsonschema.Schema{Type: "object", Properties: map[string]*jsonschema.Schema{},
		AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}}}
	for _, p := range append(a.targetParams(), a.params...) {
		s.Properties[p.name] = p.schema
		s.PropertyOrder = append(s.PropertyOrder, p.name)
		if p.required {
			s.Required = append(s.Required, p.name)
		}
	}
	if a.reason {
		limit := 512
		s.Properties["reason"] = &jsonschema.Schema{Type: "string", MaxLength: &limit, Description: "reason shown in the server's audit log"}
		s.PropertyOrder = append(s.PropertyOrder, "reason")
	}
	return s
}

func actionTools(srv toolServer) {
	for _, table := range [][]action{messageActions, threadActions, channelActions, serverActions, roleActions, moderationActions,
		expressionActions, eventActions, inviteActions, integrationActions, friendActions, membershipActions, profileActions} {
		for i := range table {
			a := &table[i]
			srv.Tool(a.definition(), a.area, a.on.needs(), func(ctx context.Context, s *session, in map[string]any) (any, error) { return a.run(ctx, s, in) })
		}
	}
	srv.lookupTools()
}

func (a *action) definition() mcpframework.Tool {
	t := mcpframework.Tool{Name: a.name, Title: a.title, Description: a.about, Class: a.class, InputSchema: a.schema()}
	if a.class == mcpframework.Read {
		t.Exposes = exposes
	}
	return t
}

func (a *action) run(ctx context.Context, s *session, in map[string]any) (any, error) {
	c := &call{in: in, method: a.method, query: url.Values{}, body: map[string]any{}}
	if err := a.checkRooms(s, in); err != nil {
		return nil, err
	}
	held, err := a.admit(ctx, s, c)
	if held != nil || err != nil {
		return held, err
	}
	if a.only != nil {
		if err := a.only(c.info); err != nil {
			return nil, err
		}
	}
	if err := a.checkRooms(s, in); err != nil {
		return nil, err
	}
	if err := a.fill(c); err != nil {
		return nil, err
	}
	if a.prepare != nil {
		if err := a.prepare(ctx, s, c); err != nil {
			return nil, err
		}
	}
	if reason := c.text("reason"); a.reason && reason != "" {
		ctx = sdk.WithReason(ctx, reason)
	}
	body, err := a.payload(c)
	if err != nil {
		return nil, err
	}
	res, err := s.request(ctx, c.method, c.path, c.query, body)
	if err != nil {
		return nil, explain(err)
	}
	return a.answer(s, res)
}

func (a *action) admit(ctx context.Context, s *session, c *call) (held *mcp.CallToolResult, err error) {
	switch a.on {
	case onChannelHistory:
		c.info, err = s.readHistory(ctx, c.text("channel_id"))
	case onChannelWrite:
		c.info, held, err = s.writeChannel(ctx, c.text("channel_id"), a.name, c.in)
	case onChannelManage:
		c.info, held, err = s.manageChannel(ctx, c.text("channel_id"), a.name, c.in)
	case onServerRead:
		c.guild, err = s.readGuild(c.text("guild_id"))
	case onServerWrite:
		c.guild, held, err = s.useGuild(ctx, c.text("guild_id"), a.name, c.in, needsWrite)
	case onServerManage:
		c.guild, held, err = s.useGuild(ctx, c.text("guild_id"), a.name, c.in, needsManage)
	case onFriends:
		held, err = s.useClass(ctx, ClassRelationships, a.name, c.in)
	case onProfile:
		held, err = s.useClass(ctx, ClassProfile, a.name, c.in)
	case onMembership:
		held, err = s.useClass(ctx, ClassServers, a.name, c.in)
	}
	if a.on.channel() {
		c.guild = c.info.GuildID
	}
	return held, err
}

func (a *action) checkRooms(s *session, in map[string]any) error {
	s = s.cached()
	guild := s.serverOf(in)
	check := func(v any) error {
		text, ok := v.(string)
		if !ok {
			return nil
		}
		id, err := parseID("channel ID", text)
		if err != nil {
			return err
		}
		info, d, ok := s.policy().lookupChannel(s.st(), id)
		if !ok || !d.Read || info.GuildID != guild || guild == 0 {
			return notFound("channel " + text)
		}
		return nil
	}
	for _, p := range a.params {
		if p.room {
			if err := check(in[p.name]); err != nil {
				return err
			}
		}
		if len(p.rooms) == 0 {
			continue
		}
		rows, _ := in[p.name].([]any)
		for _, row := range rows {
			fields, _ := row.(map[string]any)
			for _, key := range p.rooms {
				if err := check(fields[key]); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *session) serverOf(in map[string]any) snowflake.ID {
	if text, ok := in["guild_id"].(string); ok {
		id, _ := snowflake.Parse(text)
		return id
	}
	text, _ := in["channel_id"].(string)
	id, _ := snowflake.Parse(text)
	info, _, _ := s.policy().lookupChannel(s.st(), id)
	return info.GuildID
}

func (a *action) fill(c *call) error {
	params := append(a.targetParams(), a.params...)
	for _, p := range params {
		v, present := c.in[p.name]
		if !present && p.standard != "" {
			c.query.Set(p.key, p.standard)
		}
		if !present || p.place == aside || p.place == inPath {
			continue
		}
		if p.convert != nil {
			var err error
			if v, err = p.convert(v); err != nil {
				return err
			}
		}
		if p.place == inQuery {
			c.query.Set(p.key, fmt.Sprint(v))
		} else {
			c.body[p.key] = v
		}
	}
	c.path = placeholder.ReplaceAllStringFunc(a.path, func(m string) string {
		v, _ := c.in[m[1:len(m)-1]].(string)
		return url.PathEscape(strings.TrimSpace(v))
	})
	return nil
}

func (a *action) payload(c *call) (json.RawMessage, error) {
	if a.list != "" {
		return jsonrpc.Marshal(c.body[a.list])
	}
	if len(c.body) == 0 && c.method != http.MethodPost && c.method != http.MethodPatch {
		return nil, nil
	}
	return jsonrpc.Marshal(c.body)
}

func explain(err error) error {
	api, ok := errors.AsType[*sdk.APIError](err)
	switch {
	case !ok:
		return err
	case api.Captcha:
		return errors.New("the user has to solve a CAPTCHA for this in Wailscord")
	case api.Code == 60003:
		return errors.New("the user has to do this in Wailscord with their two-factor code")
	case api.Code == 50013:
		return errors.New("the user's own Discord permissions don't allow this")
	}
	var fields map[string]any
	if json.Unmarshal(api.Errors, &fields) != nil {
		return err
	}
	if details := fieldErrors("", fields); len(details) > 0 {
		return fmt.Errorf("%w. %s", err, strings.Join(details, ". "))
	}
	return err
}

func fieldErrors(path string, fields map[string]any) []string {
	var out []string
	if list, ok := fields["_errors"].([]any); ok {
		for _, item := range list {
			if e, ok := item.(map[string]any); ok {
				out = append(out, fmt.Sprintf("%s: %v", cmp.Or(path, "request"), e["message"]))
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if child, ok := fields[name].(map[string]any); ok {
			out = append(out, fieldErrors(strings.TrimPrefix(path+"."+name, "."), child)...)
		}
	}
	return out
}

func (a *action) answer(s *session, res json.RawMessage) (any, error) {
	if a.keep == nil || len(bytes.TrimSpace(res)) == 0 {
		return map[string]bool{"ok": true}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(res))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return s.trimAnswer(v, a.keep), nil
}

var people = []string{"user", "creator", "inviter", "bot"}

func (s *session) trimAnswer(v any, keep []string) any {
	switch v := v.(type) {
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = s.trimAnswer(v[i], keep)
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for _, key := range keep {
			value, ok := v[key]
			if !ok || value == nil {
				continue
			}
			switch {
			case slices.Contains(people, key):
				value = s.trimAnswer(value, []string{"id", "username", "global_name", "bot"})
			case key == "permissions" || key == "allow" || key == "deny":
				var bits discord.Permissions
				if text, ok := value.(string); ok && json.Unmarshal([]byte(strconv.Quote(text)), &bits) == nil {
					value = namesOf(bits)
				}
			}
			out[key] = value
		}
		return out
	}
	return v
}

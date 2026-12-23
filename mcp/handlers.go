package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/myoo-ai/mcp-framework/approval"

	"github.com/Wailscord/app/sdk/snowflake"
)

func handle[In any](e *instance, method string, fn func(ctx context.Context, in In) (any, error)) {
	e.h.Handle(method, func(ctx context.Context, args json.RawMessage) (any, error) {
		var in In
		if len(args) > 0 && string(args) != "null" {
			if err := json.Unmarshal(args, &in); err != nil {
				return nil, err
			}
		}
		return fn(ctx, in)
	})
}

type idArgs struct {
	ID string `json:"id"`
}

type createArgs struct {
	Name   string  `json:"name"`
	Policy *Policy `json:"policy"`
}

type updateArgs struct {
	ID     string  `json:"id"`
	Name   *string `json:"name"`
	Policy *Policy `json:"policy"`
}

type PreviewTarget struct {
	Kind string       `json:"kind"`
	ID   snowflake.ID `json:"id,omitzero"`
}

type previewArgs struct {
	Policy  Policy          `json:"policy"`
	Targets []PreviewTarget `json:"targets"`
}

type auditArgs struct {
	Limit int    `json:"limit"`
	Token string `json:"token"`
}

type decideArgs struct {
	ID      string `json:"id"`
	Approve bool   `json:"approve"`
}

var errExpired = errors.New("the request expired or was already used")

func (e *instance) checkActions(p *Policy) error {
	if p == nil {
		return nil
	}
	tools := e.tools.Load()
	for key := range p.Actions {
		area, isArea := strings.CutPrefix(key, "@")
		known := key == "*" || slices.ContainsFunc(tools.tools, func(t toolMeta) bool {
			return t.Class != "read" && (key == t.Name || isArea && area == string(t.Area))
		})
		if _, listed := tools.index[key]; !known && !listed {
			known = strings.Contains(key, "_") && toolKey.MatchString(key)
		}
		if !known {
			return fmt.Errorf("unknown action %q", key)
		}
	}
	return nil
}

var toolKey = regexp.MustCompile(`^[a-z0-9_-]{1,100}$`)

func (e *instance) publishDevice(_ context.Context, in deviceSettings) (any, error) {
	if !slices.Contains([]string{"username", "dot", "hidden"}, in.RoleStyle) {
		return nil, errors.New("unknown role color style")
	}
	if !slices.Contains([]string{"default", "no_text_color", "no_gradient", "hidden"}, in.OfficialMessageStyle) {
		return nil, errors.New("unknown official message style")
	}
	if !slices.Contains([]string{"flexible", "condensed", "hidden"}, in.ExpressionPickerFormat) {
		return nil, errors.New("unknown expression picker format")
	}
	if in.Theme != nil && !slices.Contains([]string{"system", "dark", "darker", "midnight", "light"}, *in.Theme) {
		return nil, errors.New("unknown device theme")
	}
	e.device.Store(&in)
	return nil, nil
}

func (e *instance) handlers() {
	handle(e, "status", func(context.Context, struct{}) (any, error) { return e.status(), nil })
	handle(e, "device.publish", e.publishDevice)
	handle(e, "tokens.list", func(context.Context, struct{}) (any, error) { return e.tokens.list(), nil })
	handle(e, "tokens.create", func(_ context.Context, in createArgs) (any, error) {
		p := Policy{}
		if in.Policy != nil {
			p = *in.Policy
		}
		if err := e.checkActions(&p); err != nil {
			return nil, err
		}
		t, secret, err := e.tokens.create(in.Name, p, time.Now())
		if err != nil {
			return nil, err
		}
		e.tokensChanged()
		return map[string]any{"token": t, "secret": secret}, nil
	})
	handle(e, "tokens.revoke", func(_ context.Context, in idArgs) (any, error) {
		if err := e.tokens.revoke(in.ID); err != nil {
			return nil, err
		}
		e.tokensChanged()
		return true, nil
	})
	handle(e, "tokens.update", func(_ context.Context, in updateArgs) (any, error) {
		if err := e.checkActions(in.Policy); err != nil {
			return nil, err
		}
		t, err := e.tokens.update(in.ID, in.Name, in.Policy)
		if err != nil {
			return nil, err
		}
		e.tokensChanged()
		return t, nil
	})
	handle(e, "policy.preview", func(_ context.Context, in previewArgs) (any, error) { return e.preview(in) })
	handle(e, "audit.recent", func(_ context.Context, in auditArgs) (any, error) {
		return e.audit.Recent(in.Limit, in.Token), nil
	})
	handle(e, "approvals.list", func(context.Context, struct{}) (any, error) {
		return slices.DeleteFunc(e.broker.Pending(""), func(r approval.Request) bool {
			return !e.tokens.active(r.Subject)
		}), nil
	})
	handle(e, "approvals.decide", func(_ context.Context, in decideArgs) (any, error) {
		req, ok := e.broker.Get(in.ID)
		account := e.tokens.account()
		if !ok || account.IsZero() || !strings.HasPrefix(req.Subject, accountPrefix(account)) {
			return nil, approval.ErrUnknown
		}
		by := e.userName()
		if !e.tokens.active(req.Subject) {
			return expiredPrompt(req.ID), nil
		}
		if in.Approve && !currentDestination(e.h.Discord().State(), account, req.Arguments) {
			return nil, errors.New("the channel destination changed or is no longer available. Deny this request and ask the agent to try again")
		}
		r, err := e.broker.Decide(in.ID, in.Approve, by)
		if errors.Is(err, approval.ErrUnknown) {
			return nil, errExpired
		}
		return r, err
	})
	handle(e, "approvals.allow", func(_ context.Context, in allowArgs) (any, error) { return e.allowAll(in) })
	handle(e, "approvals.stop", func(_ context.Context, in idArgs) (any, error) { return e.stopAllowing(in.ID) })
	handle(e, "client.done", func(_ context.Context, in clientResult) (any, error) {
		e.client.finish(in)
		return nil, nil
	})
}

func expiredPrompt(id string) approval.Request {
	return approval.Request{ID: id, Status: approval.Expired}
}

func (e *instance) tokensChanged() {
	for _, subject := range e.tokens.takeRetired() {
		for _, r := range e.broker.Pending(subject) {
			e.h.Emit("approval", expiredPrompt(r.ID))
		}
	}
	e.h.Emit("tokens", e.tokens.list())
	e.h.Emit("server", e.status())
}

func (e *instance) userName() string {
	raw, ok := e.h.Discord().State().Me()
	if !ok {
		return "The user"
	}
	var u user
	if json.Unmarshal(raw, &u) != nil || u.Username == "" {
		return "The user"
	}
	if u.GlobalName != "" {
		return u.GlobalName
	}
	return u.Username
}

func (e *instance) preview(in previewArgs) (map[string]Decision, error) {
	if err := e.checkActions(&in.Policy); err != nil {
		return nil, err
	}
	if err := in.Policy.Validate(); err != nil {
		return nil, err
	}
	st, tools := newCachedView(live{e.h.Discord().State()}), e.tools.Load().tools
	noWrites, noManaging := in.Policy.blocks(tools, needsWrite), in.Policy.blocks(tools, needsManage)
	limited := func(d Decision) Decision {
		if noWrites && d.Write != Deny {
			d.Write, d.WriteFrom = Deny, LevelActions
		}
		if noManaging && d.Manage != Deny {
			d.Manage, d.ManageFrom = Deny, LevelActions
		}
		return d
	}
	out := make(map[string]Decision, len(in.Targets))
	for _, t := range in.Targets {
		switch t.Kind {
		case "guild":
			out["guild:"+t.ID.String()] = limited(in.Policy.GuildAccess(st, t.ID))
		case "channel":
			if d, ok := in.Policy.ChannelAccess(st, t.ID); ok {
				out["channel:"+t.ID.String()] = limited(d)
			}
		}
	}
	for _, c := range Classes {
		d := in.Policy.ClassAccess(c)
		if c.channels() {
			d = limited(d)
		} else if d.Write != Deny && in.Policy.blocks(tools, needs(c)) {
			d.Write, d.WriteFrom = Deny, LevelActions
		}
		out["class:"+string(c)] = d
	}
	for _, p := range e.tools.Load().extensions {
		out["extension:"+p.ID] = in.Policy.ExtensionAccess(p.ID)
	}
	return out, nil
}

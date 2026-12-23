package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	urlpath "path"
	"regexp"
	"strings"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/jsonrpc"
)

const maxAPIAnswer = 200 << 10

var apiPath = regexp.MustCompile(`^/[A-Za-z0-9@_.~:%/-]+$`)

var closedRoutes = []string{"/auth", "/mfa", "/oauth2/authorize", "/oauth2/tokens", "/oauth2/device", "/users/@me/mfa", "/users/@me/remote-auth", "/users/@me/delete",
	"/users/@me/disable", "/users/@me/phone", "/users/@me/captcha", "/users/@me/billing", "/users/@me/email", "/users/@me/harvest", "/users/@me/devices", "/users/@me/entitlements",
	"/store", "/entitlements", "/promotions", "/phone-verifications", "/connections", "/safety-hub", "/family-center", "/users/@me/linked-users", "/age-verification", "/users/@me/age-verification"}

var secretFields = []string{"password", "new_password", "email", "email_token", "phone", "phone_token", "code", "token"}

func checkRoute(raw string, body any) (string, error) {
	if !apiPath.MatchString(raw) {
		return "", errors.New("path must start with / and hold no query")
	}
	decoded, err := url.PathUnescape(raw)
	if err != nil || urlpath.Clean(decoded) != decoded {
		return "", errors.New("path is not in its simplest form")
	}
	lower := strings.ToLower(decoded)
	for _, closed := range closedRoutes {
		if lower == closed || strings.HasPrefix(lower, closed+"/") {
			return "", errors.New("sign-in, account security and payments are not available to agents")
		}
	}
	if fields, ok := body.(map[string]any); ok && strings.HasPrefix(lower, "/users/@me") {
		for _, name := range secretFields {
			if _, present := fields[name]; present {
				return "", errors.New("agents cannot change how the user signs in")
			}
		}
	}
	return decoded, nil
}

func routeTargets(route string, query map[string]string, body any) (channels, guilds []string) {
	parts := strings.Split(strings.ToLower(route), "/")
	for i, part := range parts[:len(parts)-1] {
		switch next := parts[i+1]; part {
		case "channels", "stage-instances":
			if next != "@me" && !strings.HasSuffix(next, "-messages") {
				channels = append(channels, next)
			}
		case "guilds":
			guilds = append(guilds, next)
		}
	}
	collect := func(key string, v any) {
		id, ok := v.(string)
		switch {
		case !ok || id == "":
		case strings.HasSuffix(key, "channel_id"):
			channels = append(channels, id)
		case strings.HasSuffix(key, "guild_id"):
			guilds = append(guilds, id)
		}
	}
	for key, v := range query {
		collect(key, v)
	}
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for key, child := range v {
				collect(key, child)
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(body)
	return channels, guilds
}

func (s *session) checkRouteTargets(ctx context.Context, route string, in apiIn, body any, manage bool) (Mode, error) {
	limit := Allow
	channels, guilds := routeTargets(route, in.Query, body)
	for _, raw := range channels {
		_, d, err := s.readChannel(ctx, raw)
		if err != nil {
			return Deny, err
		}
		if d.HistoryDenied && strings.Contains(strings.ToLower(route), "/messages") {
			return Deny, notFound("channel")
		}
		if manage {
			limit = stricter(limit, d.Manage)
		}
	}
	for _, raw := range guilds {
		id, err := s.readGuild(raw)
		if err != nil {
			return Deny, err
		}
		if manage {
			limit = stricter(limit, s.policy().GuildAccess(s.st(), id).Manage)
		}
	}
	return limit, nil
}

func queryOf(in map[string]string) url.Values {
	q := url.Values{}
	for key, value := range in {
		q.Set(key, value)
	}
	return q
}

func readAPI(ctx context.Context, s *session, in apiIn) (any, error) {
	if !s.policy().ClassAccess(ClassAPI).Read {
		return nil, notFound("API")
	}
	route, err := checkRoute(in.Path, nil)
	if err != nil {
		return nil, err
	}
	if _, err := s.checkRouteTargets(ctx, route, in, nil, false); err != nil {
		return nil, err
	}
	return s.api(ctx, http.MethodGet, in, nil)
}

func callAPI(ctx context.Context, s *session, in apiWriteIn) (any, error) {
	route, err := checkRoute(in.Path, in.Body)
	if err != nil {
		return nil, err
	}
	d := s.policy().ClassAccess(ClassAPI)
	if !d.Read {
		return nil, notFound("API")
	}
	limit, err := s.checkRouteTargets(ctx, route, in.apiIn, in.Body, true)
	if err != nil {
		return nil, err
	}
	mode := s.actionMode(stricter(d.Write, limit), "call_api")
	held, err := s.authorize(ctx, mode, "access to that path", "call_api", in)
	if held != nil || err != nil {
		return held, err
	}
	if mode == Ask {
		if now, err := s.checkRouteTargets(ctx, route, in.apiIn, in.Body, true); err != nil || now == Deny {
			return nil, errors.New("access changed during approval")
		}
	}
	if in.Reason != "" {
		ctx = sdk.WithReason(ctx, in.Reason)
	}
	return s.api(ctx, in.Method, in.apiIn, in.Body)
}

func (s *session) api(ctx context.Context, method string, in apiIn, body any) (any, error) {
	var raw json.RawMessage
	if body != nil {
		var err error
		if raw, err = jsonrpc.Marshal(body); err != nil {
			return nil, err
		}
	}
	res, err := s.request(ctx, method, in.Path, queryOf(in.Query), raw)
	if err != nil {
		return nil, explain(err)
	}
	if len(res) == 0 {
		return map[string]bool{"ok": true}, nil
	}
	if len(res) > maxAPIAnswer {
		return nil, errors.New("the answer is too large. Ask for less, for example with a limit")
	}
	return res, nil
}

package mcp

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/myoo-ai/mcp-framework/approval"
	"github.com/myoo-ai/mcp-framework/audit"

	"github.com/Wailscord/app/sdk"
)

const (
	defaultPort = 6474
	path        = "/mcp"
	serverName  = "wailscord"
	debugID     = "debug"
	holdTime    = 50 * time.Second
)

type instance struct {
	hold    time.Duration
	h       *sdk.Host
	log     *slog.Logger
	tokens  *tokenStore
	audit   *auditLog
	broker  *approval.Broker
	members *memberRequests
	device  atomic.Pointer[deviceSettings]
	client  clientRequests

	previews sync.Map

	refreshing sync.Mutex
	tools      atomic.Pointer[toolset]

	restarting sync.Mutex
	mu         sync.Mutex
	listener   *http.Server
	addr       string
	err        string
}

func Start(ctx context.Context, h *sdk.Host) error {
	_, err := start(ctx, h, holdTime)
	return err
}

func start(ctx context.Context, h *sdk.Host, hold time.Duration) (*instance, error) {
	e := &instance{hold: hold, h: h, log: h.Logger(), members: newMemberRequests()}
	var err error
	if e.tokens, err = openTokens(filepath.Join(h.DataDir(), "tokens.json"), h); err != nil {
		return nil, fmt.Errorf("load tokens: %w", err)
	}
	if e.audit, err = openAudit(filepath.Join(h.DataDir(), "audit.jsonl"), e.tokens.account, func(en audit.Entry) { h.Emit("audit", en) }); err != nil {
		return nil, fmt.Errorf("open audit log: %w", err)
	}
	e.broker = approval.New(approval.Options{OnChange: func(r approval.Request) {
		if e.tokens.active(r.Subject) {
			h.Emit("approval", r)
		}
	}, Log: e.audit})
	if err := h.WatchTools(func() {
		if err := e.refreshTools(h.Context()); err != nil {
			e.log.Error("list tools of extensions", "err", err)
			return
		}
		h.Emit("server", e.status())
	}); err != nil {
		return nil, fmt.Errorf("watch tools: %w", err)
	}
	if err := e.refreshTools(ctx); err != nil {
		return nil, fmt.Errorf("list tools of extensions: %w", err)
	}
	if err := e.subscribe(); err != nil {
		return nil, err
	}
	e.handlers()
	h.OnSettingChange(func(key string, _ any) {
		if key == "port" || key == "bind" {
			go e.restart()
		}
	})
	h.OnStop(e.stop)
	e.listen()
	return e, nil
}

func (e *instance) subscribe() error {
	changed := func(sdk.Event) { e.tokensChanged() }
	for topic, fn := range map[string]func(sdk.Event){
		sdk.TopicDispatch + "GUILD_MEMBERS_CHUNK": e.members.dispatch,
		sdk.TopicDispatch + "READY":               changed,
		sdk.TopicDispatch + "AUTH_SESSION_CHANGE": changed,
		sdk.TopicConnection:                       changed,
		sdk.TopicCredentialChanged:                changed,
		sdk.TopicDelegationChanged:                changed,
	} {
		if _, err := e.h.Subscribe(topic, fn); err != nil {
			return fmt.Errorf("subscribe to %s: %w", topic, err)
		}
	}
	return nil
}

func (e *instance) refreshTools(ctx context.Context) error {
	e.refreshing.Lock()
	defer e.refreshing.Unlock()
	extensions, err := e.h.Tools(ctx)
	if err != nil {
		return err
	}
	e.tools.Store(e.newServer(extensions))
	return nil
}

func (e *instance) stop(ctx context.Context) error {
	e.restarting.Lock()
	defer e.restarting.Unlock()
	err := e.shutdown(ctx)
	e.tokens.account()
	return errors.Join(err, e.audit.Close())
}

func (e *instance) shutdown(ctx context.Context) error {
	e.mu.Lock()
	l := e.listener
	e.listener, e.addr = nil, ""
	e.mu.Unlock()
	if l == nil {
		return nil
	}
	if err := l.Shutdown(ctx); err != nil {
		return errors.Join(err, l.Close())
	}
	return nil
}

func (e *instance) address() (string, error) {
	bind, _ := e.h.Setting("bind").(string)
	ip := net.ParseIP(bind)
	if ip == nil || !ip.IsLoopback() {
		return "", fmt.Errorf("%q is not a loopback address", bind)
	}
	port := defaultPort
	if f, ok := e.h.Setting("port").(float64); ok {
		port = int(f)
	}
	if port < 0 || port > 65535 {
		return "", fmt.Errorf("invalid port %d", port)
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(port)), nil
}

func (e *instance) listen() {
	e.mu.Lock()
	e.err = ""
	addr, err := e.address()
	if err == nil {
		var ln net.Listener
		if ln, err = net.Listen("tcp", addr); err == nil {
			mux := http.NewServeMux()
			mux.Handle(path, guardOrigin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { e.tools.Load().ServeHTTP(w, r) })))
			srv := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
			e.listener, e.addr = srv, ln.Addr().String()
			go e.serve(srv, ln)
		}
	}
	if err != nil {
		e.err = err.Error()
		e.log.Error("mcp listen", "err", err)
	}
	e.mu.Unlock()
	e.h.Emit("server", e.status())
}

func (e *instance) serve(srv *http.Server, ln net.Listener) {
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		e.log.Error("mcp serve", "err", err)
		e.mu.Lock()
		if e.listener == srv {
			e.err = err.Error()
		}
		e.mu.Unlock()
	}
}

func (e *instance) restart() {
	e.restarting.Lock()
	defer e.restarting.Unlock()
	if e.h.Context().Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(e.h.Context(), 5*time.Second)
	defer cancel()
	if err := e.shutdown(ctx); err != nil {
		e.log.Warn("mcp shutdown", "err", err)
	}
	e.listen()
}

func guardOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origins := r.Header.Values("Origin"); len(origins) > 0 && (len(origins) != 1 || !localOrigin(origins[0])) {
			http.Error(w, "cross-origin requests are not allowed", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func localOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	host := u.Hostname()
	return host == "localhost" || net.ParseIP(host).IsLoopback()
}

type Status struct {
	Running    bool               `json:"running"`
	URL        string             `json:"url,omitempty"`
	Address    string             `json:"address,omitempty"`
	Error      string             `json:"error,omitempty"`
	Tokens     int                `json:"tokens"`
	Classes    []Class            `json:"classes"`
	Default    map[Class]Rule     `json:"defaults"`
	Tools      []toolMeta         `json:"tools"`
	Extensions []sdk.ToolProvider `json:"extensions"`
}

func (e *instance) status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	tools := e.tools.Load()
	s := Status{Running: e.listener != nil, Address: e.addr, Error: e.err,
		Tokens: e.tokens.count(), Classes: Classes, Default: Defaults, Tools: tools.tools, Extensions: tools.extensions}
	if e.addr != "" {
		s.URL = "http://" + e.addr + path
	}
	return s
}

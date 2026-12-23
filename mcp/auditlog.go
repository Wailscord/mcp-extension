package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/myoo-ai/mcp-framework/audit"

	"github.com/Wailscord/app/sdk/snowflake"
)

const (
	auditKeep         = 500
	auditRotate       = 8 << 20
	auditMaxLine      = 1 << 20
	auditMaxArguments = 4 << 10
)

type auditLog struct {
	account func() snowflake.ID
	onEntry func(audit.Entry)

	mu     sync.Mutex
	f      *os.File
	w      audit.Logger
	recent []audit.Entry
}

func openAudit(path string, account func() snowflake.ID, onEntry func(audit.Entry)) (*auditLog, error) {
	if st, err := os.Stat(path); err == nil && st.Size() > auditRotate {
		if err := os.Rename(path, path+".1"); err != nil {
			return nil, err
		}
	}
	recent, err := readTail(path, auditKeep)
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	return &auditLog{account: account, onEntry: onEntry, f: f, w: audit.JSONL(f), recent: recent}, nil
}

func readTail(path string, n int) ([]audit.Entry, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []audit.Entry
	for line := range bytes.Lines(b) {
		var e audit.Entry
		if len(line) > auditMaxLine || json.Unmarshal(line, &e) != nil {
			continue
		}
		out = append(out, e)
		if len(out) > 2*n {
			out = slices.Clone(out[len(out)-n:])
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out, nil
}

func (a *auditLog) Log(ctx context.Context, e audit.Entry) {
	if e.Kind == audit.KindApproval {
		var review struct {
			Action json.RawMessage `json:"action"`
		}
		if json.Unmarshal(e.Arguments, &review) == nil && review.Action != nil {
			e.Arguments = review.Action
		}
	}
	e.Arguments = shortArguments(e.Arguments)
	if e.Kind == audit.KindAuth && e.Subject == "" {
		if id := a.account(); !id.IsZero() {
			e.Subject = accountPrefix(id)
		}
	}
	a.mu.Lock()
	a.w.Log(ctx, e)
	a.recent = append(a.recent, e)
	if len(a.recent) > 2*auditKeep {
		a.recent = slices.Clone(a.recent[len(a.recent)-auditKeep:])
	}
	a.mu.Unlock()
	if id := a.account(); !id.IsZero() && strings.HasPrefix(e.Subject, accountPrefix(id)) {
		a.onEntry(e)
	}
}

func shortArguments(raw json.RawMessage) json.RawMessage {
	if len(raw) <= auditMaxArguments {
		return raw
	}
	short, err := json.Marshal(audit.Truncate(string(raw), auditMaxArguments))
	if err != nil {
		return nil
	}
	return short
}

func (a *auditLog) Recent(limit int, token string) []audit.Entry {
	account := a.account()
	if account.IsZero() {
		return nil
	}
	prefix := accountPrefix(account)
	if limit <= 0 || limit > auditKeep {
		limit = 100
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]audit.Entry, 0, min(limit, len(a.recent)))
	for i := len(a.recent) - 1; i >= 0 && len(out) < limit; i-- {
		if strings.HasPrefix(a.recent[i].Subject, prefix) && (token == "" || a.recent[i].Token == token) {
			out = append(out, a.recent[i])
		}
	}
	return out
}

func (a *auditLog) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.f.Close()
}

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/myoo-ai/mcp-framework/approval"
	"github.com/myoo-ai/mcp-framework/audit"
)

var allowDurations = []int{5, 30, 60, 240, 720}

type allowArgs struct {
	ID      string `json:"id"`
	Minutes int    `json:"minutes"`
}

func (e *instance) allowAll(in allowArgs) (TokenInfo, error) {
	if !slices.Contains(allowDurations, in.Minutes) {
		return TokenInfo{}, errors.New("choose one of the offered times")
	}
	req, ok := e.broker.Get(in.ID)
	if !ok {
		return TokenInfo{}, errExpired
	}
	by := e.userName()
	info, ok := e.tokens.allowUntil(func(t Token) bool { return t.grant != nil && t.grant.subject == req.Subject },
		time.Now().Add(time.Duration(in.Minutes)*time.Minute), by)
	if !ok {
		return TokenInfo{}, errExpired
	}
	account, st := e.tokens.account(), e.h.Discord().State()
	for _, r := range e.broker.Pending(req.Subject) {
		if currentDestination(st, account, r.Arguments) {
			if _, err := e.broker.Decide(r.ID, true, by); err != nil && !errors.Is(err, approval.ErrUnknown) && !errors.Is(err, approval.ErrDecided) {
				return TokenInfo{}, err
			}
		}
	}
	e.h.Emit("tokens", e.tokens.list())
	return info, nil
}

func (e *instance) stopAllowing(id string) (TokenInfo, error) {
	info, ok := e.tokens.allowUntil(func(t Token) bool { return t.ID == id }, time.Time{}, "")
	if !ok {
		return TokenInfo{}, errUnknownToken
	}
	e.h.Emit("tokens", e.tokens.list())
	return info, nil
}

func (s *session) autoApproved(ctx context.Context, tool string, args json.RawMessage) bool {
	auto := s.tok.grant.auto.Load()
	if auto == nil || !time.Now().Before(auto.until) {
		return false
	}
	s.e.audit.Log(ctx, audit.Entry{Time: time.Now(), Server: serverName, Kind: audit.KindApproval, Subject: s.tok.grant.subject,
		Name: s.tok.Name, Token: s.tok.Prefix, Target: tool, Arguments: args, Outcome: audit.Approved, By: auto.by})
	return true
}

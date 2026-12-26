package mcp

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mcpframework "github.com/myoo-ai/mcp-framework"

	"github.com/Wailscord/app/sdk"
	"github.com/Wailscord/app/sdk/snowflake"
)

const tokenPrefix = "wcmcp_"

const lastUsedInterval = time.Minute

var errUnknownToken = errors.New("unknown token")

type Token struct {
	AccountID snowflake.ID `json:"accountId"`
	ID        string       `json:"id"`
	Name      string       `json:"name"`
	Prefix    string       `json:"prefix"`
	Hash      string       `json:"hash"`
	Created   time.Time    `json:"created"`
	LastUsed  time.Time    `json:"lastUsed,omitzero"`
	Policy    Policy       `json:"policy"`

	grant *grant
}

type grant struct {
	subject string
	login   sdk.Login
	ctx     context.Context
	cancel  context.CancelFunc
	threads threadIndex
	auto    atomic.Pointer[autoApproval]
}

type autoApproval struct {
	until time.Time
	by    string
}

func accountPrefix(id snowflake.ID) string { return "account:" + id.String() + ":" }

func (t Token) belongsTo(account snowflake.ID) bool {
	return !account.IsZero() && t.AccountID == account
}

type TokenInfo struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Prefix      string    `json:"prefix"`
	Created     time.Time `json:"created"`
	LastUsed    time.Time `json:"lastUsed,omitzero"`
	Policy      Policy    `json:"policy"`
	AutoApprove time.Time `json:"autoApprove,omitzero"`
}

func (t Token) info() TokenInfo {
	info := TokenInfo{ID: t.ID, Name: t.Name, Prefix: t.Prefix, Created: t.Created, LastUsed: t.LastUsed, Policy: t.Policy}
	if t.grant != nil {
		if auto := t.grant.auto.Load(); auto != nil && time.Now().Before(auto.until) {
			info.AutoApprove = auto.until
		}
	}
	return info
}

type tokenFile struct {
	Tokens []Token `json:"tokens"`
}

type tokenStore struct {
	file jsonFile
	host *sdk.Host

	mu      sync.Mutex
	owner   sdk.Login
	tokens  []Token
	saved   map[string]time.Time
	retired []string
}

func openTokens(path string, host *sdk.Host) (*tokenStore, error) {
	s := &tokenStore{file: jsonFile(path), host: host, saved: map[string]time.Time{}}
	var f tokenFile
	if err := s.file.load(&f); err != nil {
		return nil, err
	}
	s.tokens = f.Tokens
	for _, t := range s.tokens {
		s.saved[t.ID] = t.LastUsed
	}
	return s, nil
}

func (s *tokenStore) accountLocked() snowflake.ID {
	var login sdk.Login
	if s.host.Context().Err() == nil {
		login = s.host.Discord().CurrentLogin()
	}
	if login != s.owner {
		for i := range s.tokens {
			s.invalidateLocked(&s.tokens[i])
		}
		s.owner = login
	}
	return login.AccountID
}

func (s *tokenStore) invalidateLocked(t *Token) {
	if t.grant != nil {
		t.grant.cancel()
		s.retired = append(s.retired, t.grant.subject)
		t.grant = nil
	}
}

func (s *tokenStore) takeRetired() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accountLocked()
	out := s.retired
	s.retired = nil
	return out
}

func (s *tokenStore) account() snowflake.ID {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accountLocked()
}

func (s *tokenStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	account := s.accountLocked()
	n := 0
	for _, t := range s.tokens {
		if t.belongsTo(account) {
			n++
		}
	}
	return n
}

func (s *tokenStore) saveLocked() error {
	return s.file.save(tokenFile{Tokens: s.tokens})
}

func (s *tokenStore) list() []TokenInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	account := s.accountLocked()
	out := []TokenInfo{}
	for _, t := range s.tokens {
		if t.belongsTo(account) {
			out = append(out, t.info())
		}
	}
	return out
}

func (s *tokenStore) create(name string, p Policy, now time.Time) (TokenInfo, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return TokenInfo{}, "", errors.New("the token needs a name")
	}
	if err := p.Validate(); err != nil {
		return TokenInfo{}, "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	account := s.accountLocked()
	if account.IsZero() {
		return TokenInfo{}, "", sdk.ErrOffline
	}
	secret := mcpframework.NewToken(tokenPrefix)
	t := Token{
		AccountID: account,
		ID:        strings.ToLower(rand.Text()[:12]),
		Name:      name,
		Prefix:    secret[:len(tokenPrefix)+6],
		Hash:      mcpframework.HashToken(secret),
		Created:   now,
		Policy:    p,
	}
	s.tokens = append(s.tokens, t)
	if err := s.saveLocked(); err != nil {
		s.tokens = s.tokens[:len(s.tokens)-1]
		return TokenInfo{}, "", err
	}
	return t.info(), secret, nil
}

func (s *tokenStore) revoke(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	account := s.accountLocked()
	i := slices.IndexFunc(s.tokens, func(t Token) bool { return t.belongsTo(account) && t.ID == id })
	if i < 0 {
		return errUnknownToken
	}
	removed := s.tokens[i]
	s.tokens = slices.Delete(s.tokens, i, i+1)
	if err := s.saveLocked(); err != nil {
		s.tokens = slices.Insert(s.tokens, i, removed)
		return err
	}
	s.invalidateLocked(&removed)
	delete(s.saved, id)
	return nil
}

func (s *tokenStore) update(id string, name *string, p *Policy) (TokenInfo, error) {
	if p != nil {
		if err := p.Validate(); err != nil {
			return TokenInfo{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	account := s.accountLocked()
	i := slices.IndexFunc(s.tokens, func(t Token) bool { return t.belongsTo(account) && t.ID == id })
	if i < 0 {
		return TokenInfo{}, errUnknownToken
	}
	old := s.tokens[i]
	if name != nil {
		n := strings.TrimSpace(*name)
		if n == "" {
			return TokenInfo{}, errors.New("the token needs a name")
		}
		s.tokens[i].Name = n
	}
	if p != nil {
		s.tokens[i].Policy = *p
	}
	if err := s.saveLocked(); err != nil {
		s.tokens[i] = old
		return TokenInfo{}, err
	}
	if p != nil && (old.Policy.DenyByDefault != p.DenyByDefault || !maps.Equal(old.Policy.Classes, p.Classes) ||
		!maps.Equal(old.Policy.Guilds, p.Guilds) || !maps.Equal(old.Policy.Channels, p.Channels) ||
		!maps.Equal(old.Policy.Extensions, p.Extensions) || !maps.Equal(old.Policy.Actions, p.Actions)) {
		s.invalidateLocked(&s.tokens[i])
	}
	return s.tokens[i].info(), nil
}

func (s *tokenStore) allowUntil(match func(Token) bool, until time.Time, by string) (TokenInfo, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	account := s.accountLocked()
	i := slices.IndexFunc(s.tokens, func(t Token) bool { return t.belongsTo(account) && match(t) })
	if i < 0 {
		return TokenInfo{}, false
	}
	if t := s.tokens[i]; t.grant != nil {
		t.grant.auto.Store(&autoApproval{until: until, by: by})
	}
	return s.tokens[i].info(), true
}

func (s *tokenStore) active(subject string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	account := s.accountLocked()
	for _, t := range s.tokens {
		if t.belongsTo(account) && t.grant != nil && t.grant.subject == subject {
			return t.grant.ctx.Err() == nil
		}
	}
	return false
}

func (s *tokenStore) known(hash string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.tokens, func(t Token) bool { return !t.AccountID.IsZero() && t.Hash == hash })
}

func (s *tokenStore) lookup(hash string, now time.Time) (t Token, ok, saved bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	account := s.accountLocked()
	i := slices.IndexFunc(s.tokens, func(x Token) bool { return x.belongsTo(account) && x.Hash == hash })
	if i < 0 {
		return Token{}, false, false, nil
	}
	if s.tokens[i].grant == nil {
		ctx, cancel := context.WithCancel(s.host.Context())
		s.tokens[i].grant = &grant{subject: accountPrefix(account) + "token:" + s.tokens[i].ID + ":" + rand.Text(), login: s.owner, ctx: ctx, cancel: cancel}
	}
	s.tokens[i].LastUsed = now
	t = s.tokens[i]
	if now.Sub(s.saved[t.ID]) < lastUsedInterval {
		return t, true, false, nil
	}
	s.saved[t.ID] = now
	return t, true, true, s.saveLocked()
}

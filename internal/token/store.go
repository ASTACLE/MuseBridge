package token

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Errors the gateway maps to HTTP statuses: unknown token -> 401,
// disabled token -> 403, missing token id -> 404.
var (
	ErrUnknownToken  = errors.New("unknown token")
	ErrTokenDisabled = errors.New("token is disabled")
	ErrTokenNotFound = errors.New("token not found")
)

// storeFile is the on-disk format. It holds hashes only; a plaintext
// token never appears in this file.
type storeFile struct {
	Version int      `json:"version"`
	Tokens  []*Token `json:"tokens"`
}

// Store is the token file in the program data directory. Every method
// reloads the file first and saves atomically after mutating, so the
// file on disk is always the truth and a restart loses nothing.
type Store struct {
	mu   sync.Mutex
	path string
}

// NewStore builds a store for the given file path (for example
// <DataDir>/tokens.json).
func NewStore(path string) *Store {
	return &Store{path: path}
}

// Path returns the token file path (for the local UI to show where
// tokens live, and for tests to grep).
func (s *Store) Path() string { return s.path }

// load reads the file; a missing file means no tokens yet.
func (s *Store) load() (*storeFile, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return &storeFile{Version: 1, Tokens: []*Token{}}, nil
		}
		return nil, fmt.Errorf("read token file: %w", err)
	}
	var f storeFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, fmt.Errorf("parse token file: %w", err)
	}
	if f.Tokens == nil {
		f.Tokens = []*Token{}
	}
	return &f, nil
}

// save writes the file atomically (temp file + rename) with mode 0600,
// creating the directory (0700) when needed.
func (s *Store) save(f *storeFile) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return fmt.Errorf("create token dir: %w", err)
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write token file: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("replace token file: %w", err)
	}
	return nil
}

// Get returns one token by id (full record, hash included: callers
// are server-side only and never send it to a UI). The local console
// uses it to run a command under the token the user picked by name.
func (s *Store) Get(id string) (*Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return nil, err
	}
	for _, tok := range f.Tokens {
		if tok.ID == id {
			return tok, nil
		}
	}
	return nil, ErrTokenNotFound
}

// List returns all tokens, newest first, without hashes.
func (s *Store) List() ([]Public, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return nil, err
	}
	out := make([]Public, 0, len(f.Tokens))
	for i := len(f.Tokens) - 1; i >= 0; i-- {
		out = append(out, f.Tokens[i].Public())
	}
	return out, nil
}

// Create mints a worker token (the historical signature; old
// callers keep working unchanged).
func (s *Store) Create(name string, scopes Scopes, roots []string) (*Token, string, error) {
	return s.CreateWithRole(name, scopes, roots, RoleWorker)
}

// CreateWithRole mints a token with an explicit role, stores
// only its hash, and returns the token plus its plaintext. The
// plaintext is returned exactly once to the caller; it is never
// written to disk. A reviewer token is forced to no scopes and
// no roots whatever the caller passed: the role must never be
// widenable through creation inputs.
func (s *Store) CreateWithRole(name string, scopes Scopes, roots []string, role string) (*Token, string, error) {
	switch role {
	case "", RoleWorker:
		role = RoleWorker
		if err := ValidateCreate(name, scopes, roots); err != nil {
			return nil, "", err
		}
	case RoleReviewer:
		if err := ValidateName(name); err != nil {
			return nil, "", err
		}
		scopes, roots = Scopes{}, []string{}
	default:
		return nil, "", fmt.Errorf("unknown token role %q (worker|reviewer)", role)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return nil, "", err
	}
	id, err := NewID()
	if err != nil {
		return nil, "", err
	}
	plaintext, err := GeneratePlaintext()
	if err != nil {
		return nil, "", err
	}
	now := time.Now().UTC()
	if role == RoleReviewer {
		// Single-live invariant, enforced in the store so no
		// caller can leave two reviewer credentials active:
		// minting a reviewer disables every other reviewer.
		for _, other := range f.Tokens {
			if other.EffectiveRole() == RoleReviewer && other.Status != StatusDisabled {
				other.Status = StatusDisabled
				other.UpdatedAt = now
			}
		}
	}
	tok := &Token{
		ID: id, Name: name, Hash: HashPlaintext(plaintext), Role: role,
		Scopes: scopes, Roots: CleanRoots(roots),
		Status: StatusActive, CreatedAt: now, UpdatedAt: now,
	}
	f.Tokens = append(f.Tokens, tok)
	if err := s.save(f); err != nil {
		return nil, "", err
	}
	return tok, plaintext, nil
}

// CreateOrRotateReviewer mints or rotates THE cloud reviewer
// identity: if a reviewer token already exists its credential
// is rotated in place (same id, scopes/roots forced empty,
// re-activated) and any other reviewer tokens are disabled, so
// at most one reviewer credential is ever live. Otherwise a
// fresh reviewer token is created. Returns the token, the new
// plaintext (once, to the caller that delivers it), and whether
// it was newly created.
func (s *Store) CreateOrRotateReviewer(name string) (*Token, string, bool, error) {
	if err := ValidateName(name); err != nil {
		return nil, "", false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return nil, "", false, err
	}
	plaintext, err := GeneratePlaintext()
	if err != nil {
		return nil, "", false, err
	}
	now := time.Now().UTC()
	var target *Token
	for _, tok := range f.Tokens {
		if tok.EffectiveRole() != RoleReviewer {
			continue
		}
		if target == nil {
			target = tok
		} else if tok.Status != StatusDisabled {
			tok.Status = StatusDisabled
			tok.UpdatedAt = now
		}
	}
	created := false
	if target == nil {
		id, err := NewID()
		if err != nil {
			return nil, "", false, err
		}
		target = &Token{ID: id, CreatedAt: now}
		f.Tokens = append(f.Tokens, target)
		created = true
	}
	target.Name = name
	target.Role = RoleReviewer
	target.Hash = HashPlaintext(plaintext)
	target.Scopes = Scopes{}
	target.Roots = []string{}
	// A reviewer is never a network/mesh node: clear any
	// widened state a stray record accumulated.
	target.NetworkEnabled = false
	target.VirtualIP = ""
	target.Mesh = MeshPerms{}
	target.Status = StatusActive
	target.UpdatedAt = now
	if err := s.save(f); err != nil {
		return nil, "", false, err
	}
	return target, plaintext, created, nil
}

// Rotate replaces a token's hash with a fresh one. The old plaintext
// stops working immediately; the new plaintext is returned exactly
// once. Name, scopes, roots and status are unchanged.
func (s *Store) Rotate(id string) (*Token, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return nil, "", err
	}
	for _, tok := range f.Tokens {
		if tok.ID != id {
			continue
		}
		plaintext, err := GeneratePlaintext()
		if err != nil {
			return nil, "", err
		}
		tok.Hash = HashPlaintext(plaintext)
		tok.UpdatedAt = time.Now().UTC()
		if err := s.save(f); err != nil {
			return nil, "", err
		}
		return tok, plaintext, nil
	}
	return nil, "", ErrTokenNotFound
}

// SetStatus switches a token between active and disabled. A disabled
// token is refused with 403 until it is enabled again.
func (s *Store) SetStatus(id, status string) (*Token, error) {
	if status != StatusActive && status != StatusDisabled {
		return nil, fmt.Errorf("unknown status %q", status)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return nil, err
	}
	var target *Token
	for _, tok := range f.Tokens {
		if tok.ID == id {
			target = tok
		}
	}
	if target == nil {
		return nil, ErrTokenNotFound
	}
	now := time.Now().UTC()
	if status == StatusActive && target.EffectiveRole() == RoleReviewer {
		// Single-live invariant: re-enabling one reviewer
		// disables every other reviewer atomically.
		for _, other := range f.Tokens {
			if other != target && other.EffectiveRole() == RoleReviewer && other.Status != StatusDisabled {
				other.Status = StatusDisabled
				other.UpdatedAt = now
			}
		}
	}
	target.Status = status
	target.UpdatedAt = now
	if err := s.save(f); err != nil {
		return nil, err
	}
	return target, nil
}

// Revoke deletes a token from disk. After this its plaintext matches
// nothing and authenticates as unknown (401).
func (s *Store) Revoke(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	kept := f.Tokens[:0]
	found := false
	for _, tok := range f.Tokens {
		if tok.ID == id {
			found = true
			continue
		}
		kept = append(kept, tok)
	}
	if !found {
		return ErrTokenNotFound
	}
	f.Tokens = kept
	return s.save(f)
}

// Authenticate finds the token whose stored hash matches the presented
// plaintext (constant-time, see Token.Matches) and reports whether it
// may be used. An unknown plaintext is 401; a disabled token is 403.
func (s *Store) Authenticate(plaintext string) (*Token, error) {
	if plaintext == "" {
		return nil, ErrUnknownToken
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return nil, err
	}
	for _, tok := range f.Tokens {
		if !tok.Matches(plaintext) {
			continue
		}
		if tok.Status != StatusActive {
			return nil, ErrTokenDisabled
		}
		return tok, nil
	}
	return nil, ErrUnknownToken
}

// Update changes an account's name, operation switches and roots
// (the account-management UI edits these; the credential itself is
// untouched, so the account stays connected).
func (s *Store) Update(id, name string, scopes Scopes, roots []string) (*Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return nil, err
	}
	for _, tok := range f.Tokens {
		if tok.ID != id {
			continue
		}
		if tok.EffectiveRole() == RoleReviewer {
			// A reviewer can be renamed but never widened:
			// scopes/roots stay empty whatever was passed.
			if err := ValidateName(name); err != nil {
				return nil, err
			}
			scopes, roots = Scopes{}, []string{}
			tok.NetworkEnabled = false
			tok.VirtualIP = ""
			tok.Mesh = MeshPerms{}
		} else if err := ValidateCreate(name, scopes, roots); err != nil {
			return nil, err
		}
		tok.Name = name
		tok.Scopes = scopes
		tok.Roots = CleanRoots(roots)
		tok.UpdatedAt = time.Now().UTC()
		if err := s.save(f); err != nil {
			return nil, err
		}
		return tok, nil
	}
	return nil, ErrTokenNotFound
}

// SetAvatar records the account avatar (local filename or https URL)
// reported by Muse when it knocked.
func (s *Store) SetAvatar(id, avatar string) error {
	return s.setProfile(id, func(tok *Token) { tok.Avatar = avatar })
}

// SetDevice records the self-reported device name from knock time.
func (s *Store) SetDevice(id, device string) error {
	return s.setProfile(id, func(tok *Token) { tok.Device = device })
}

// SetNetworkEnabled flips the per-account networking switch (may
// the Osaka gateway auto-issue this Muse a Link config). A
// reviewer can never enable networking (clearing is allowed so
// legacy widened state can be healed).
func (s *Store) SetNetworkEnabled(id string, enabled bool) error {
	return s.setProfileGuarded(id, func(tok *Token) error {
		if enabled && tok.EffectiveRole() == RoleReviewer {
			return fmt.Errorf("reviewer token cannot enable networking")
		}
		tok.NetworkEnabled = enabled
		return nil
	})
}

// SetVirtualIP records the Link address assigned to one account.
// A reviewer never gets a Link address (clearing is allowed).
func (s *Store) SetVirtualIP(id, ip string) error {
	return s.setProfileGuarded(id, func(tok *Token) error {
		if ip != "" && tok.EffectiveRole() == RoleReviewer {
			return fmt.Errorf("reviewer token cannot hold a virtual IP")
		}
		tok.VirtualIP = ip
		return nil
	})
}

// AllocateVirtualIP assigns the lowest free 10.0.0.21–10.0.0.254
// address to id and persists it before returning, so restarts and
// concurrent pairings cannot collide. extraUsed carries addresses
// known outside the token file (live node registry reports). An
// account that already has an address keeps it (idempotent retry).
func (s *Store) AllocateVirtualIP(id string, extraUsed map[string]bool) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return "", err
	}
	used := map[string]bool{}
	var self *Token
	for _, tok := range f.Tokens {
		if tok.VirtualIP != "" {
			used[tok.VirtualIP] = true
		}
		if tok.ID == id {
			self = tok
		}
	}
	if self == nil {
		return "", ErrTokenNotFound
	}
	if self.EffectiveRole() == RoleReviewer {
		return "", fmt.Errorf("reviewer token cannot hold a virtual IP")
	}
	if self.VirtualIP != "" {
		return self.VirtualIP, nil
	}
	for ip := range extraUsed {
		used[ip] = true
	}
	for host := 21; host <= 254; host++ {
		cand := fmt.Sprintf("10.0.0.%d", host)
		if used[cand] {
			continue
		}
		self.VirtualIP = cand
		self.UpdatedAt = time.Now().UTC()
		if err := s.save(f); err != nil {
			return "", err
		}
		return cand, nil
	}
	return "", fmt.Errorf("no free Link virtual IP in 10.0.0.21/24 range")
}

// SetMesh replaces the MuseMesh matrix switches for one account.
// A reviewer can never hold mesh permissions (clearing to the
// empty/report tier is allowed so legacy state can be healed).
func (s *Store) SetMesh(id string, mesh MeshPerms) error {
	return s.setProfileGuarded(id, func(tok *Token) error {
		if !mesh.Empty() && tok.EffectiveRole() == RoleReviewer {
			return fmt.Errorf("reviewer token cannot hold mesh permissions")
		}
		tok.Mesh = mesh
		return nil
	})
}

// setProfileGuarded is setProfile with a veto: apply may refuse
// the change, in which case nothing is saved.
func (s *Store) setProfileGuarded(id string, apply func(*Token) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	for _, tok := range f.Tokens {
		if tok.ID == id {
			if err := apply(tok); err != nil {
				return err
			}
			tok.UpdatedAt = time.Now().UTC()
			return s.save(f)
		}
	}
	return ErrTokenNotFound
}

func (s *Store) setProfile(id string, apply func(*Token)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	for _, tok := range f.Tokens {
		if tok.ID == id {
			apply(tok)
			tok.UpdatedAt = time.Now().UTC()
			return s.save(f)
		}
	}
	return ErrTokenNotFound
}

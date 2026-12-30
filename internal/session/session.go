// Package session persists logins between runs.
//
// One JSON file holds two kinds of entry, both keyed by base URL:
//
//   - Tokens: JWT access/refresh tokens for the HostBill User API.
//   - Cookie: a client-area session cookie plus the exact User-Agent of the
//     browser that created it (Oxahost binds sessions to it).
//
// Passwords are never stored.
package session

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const cookiePrefix = "clientarea:"

// DefaultCookieName is the session cookie of the Oxahost client area.
const DefaultCookieName = "SESSIDc499"

// Tokens is a User API session.
type Tokens struct {
	Token            string `json:"token"`
	Refresh          string `json:"refresh"`
	ExpiresAt        int64  `json:"expires_at"`
	RefreshExpiresAt int64  `json:"refresh_expires_at"`
}

// Cookie is a client-area session.
type Cookie struct {
	Value      string `json:"cookie"`
	UserAgent  string `json:"user_agent"`
	Name       string `json:"cookie_name"`
	CapturedAt int64  `json:"captured_at"`
}

// NewCookie returns a session captured now, with the default cookie name.
func NewCookie(value, userAgent string) *Cookie {
	return &Cookie{Value: value, UserAgent: userAgent, Name: DefaultCookieName, CapturedAt: time.Now().Unix()}
}

// String and GoString keep secrets out of logs.
func (Tokens) String() string   { return "Tokens(***)" }
func (Tokens) GoString() string { return "Tokens(***)" }
func (Cookie) String() string   { return "Cookie(***)" }
func (Cookie) GoString() string { return "Cookie(***)" }

// ConfigDir is $XDG_CONFIG_HOME/oxahost, or ~/.config/oxahost on every system.
func ConfigDir() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			home = "."
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "oxahost")
}

// Store is a small JSON file: {key: entry}.
type Store struct{ Path string }

// DefaultStore is the store used by `oxahost login`.
func DefaultStore() *Store { return &Store{filepath.Join(ConfigDir(), "session.json")} }

// Tokens returns the stored User API session, or nil.
func (s *Store) Tokens(baseURL string) *Tokens {
	var t Tokens
	if !s.load(baseURL, &t) || t.Token == "" {
		return nil
	}
	return &t
}

// SaveTokens stores a User API session.
func (s *Store) SaveTokens(baseURL string, t *Tokens) error { return s.set(baseURL, t) }

// ClearTokens forgets the User API session.
func (s *Store) ClearTokens(baseURL string) error { return s.set(baseURL, nil) }

// Cookie returns the stored client-area session, or nil.
func (s *Store) Cookie(baseURL string) *Cookie {
	c := Cookie{Name: DefaultCookieName}
	if !s.load(cookieKey(baseURL), &c) || c.Value == "" || c.UserAgent == "" {
		return nil
	}
	return &c
}

// SaveCookie stores a client-area session.
func (s *Store) SaveCookie(baseURL string, c *Cookie) error { return s.set(cookieKey(baseURL), c) }

// ClearCookie forgets the client-area session.
func (s *Store) ClearCookie(baseURL string) error { return s.set(cookieKey(baseURL), nil) }

func cookieKey(baseURL string) string { return cookiePrefix + strings.TrimRight(baseURL, "/") }

func (s *Store) load(key string, into any) bool {
	raw, ok := s.readAll()[key]
	return ok && json.Unmarshal(raw, into) == nil
}

// readAll returns an empty map if the file is missing or corrupt.
func (s *Store) readAll() map[string]json.RawMessage {
	all := map[string]json.RawMessage{}
	data, err := os.ReadFile(s.Path)
	if err != nil || json.Unmarshal(data, &all) != nil || all == nil {
		return map[string]json.RawMessage{}
	}
	return all
}

// set stores value under key, or removes the key if value is nil.
func (s *Store) set(key string, value any) error {
	all := s.readAll()
	if value == nil {
		if _, ok := all[key]; !ok {
			return nil
		}
		delete(all, key)
	} else {
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		all[key] = raw
	}
	if len(all) == 0 {
		if err := os.Remove(s.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}
	return WriteFile(s.Path, data)
}

// WriteFile replaces a private file atomically. The temporary file has a
// unique name (parallel runs) and mode 0600 from the start.
func WriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}

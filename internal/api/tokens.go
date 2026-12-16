package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Scope dei token.
const (
	ScopeRO = "ro" // sola lettura (GET)
	ScopeRW = "rw" // lettura e modifica (POST, DELETE)
)

// TokenRec è un token registrato: il valore in chiaro non viene mai salvato,
// solo il suo SHA-256.
type TokenRec struct {
	Name    string    `json:"name"`
	Scope   string    `json:"scope"`
	Hash    string    `json:"sha256"`
	Created time.Time `json:"created"`
}

// TokenStore è un file JSON (0600) di token, riletto quando cambia.
type TokenStore struct {
	Path string

	mu    sync.Mutex
	mtime time.Time
	size  int64
	recs  []TokenRec
	last  time.Time
}

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func (s *TokenStore) load() ([]TokenRec, error) {
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var recs []TokenRec
	if err := json.Unmarshal(b, &recs); err != nil {
		return nil, fmt.Errorf("%s: %w", s.Path, err)
	}
	return recs, nil
}

func (s *TokenStore) save(recs []TokenRec) error {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(recs, "", "  ")
	tmp, err := os.CreateTemp(filepath.Dir(s.Path), ".tokens-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.Path)
}

// Add crea un token e ne restituisce il valore (mostrato una sola volta).
func (s *TokenStore) Add(name, scope string) (string, error) {
	if name == "" {
		return "", errors.New("nome del token richiesto")
	}
	if scope != ScopeRO && scope != ScopeRW {
		return "", fmt.Errorf("scope %q non valido (ro|rw)", scope)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.load()
	if err != nil {
		return "", err
	}
	for _, r := range recs {
		if r.Name == name {
			return "", fmt.Errorf("esiste già un token chiamato %q", name)
		}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	tok := "se_" + base64.RawURLEncoding.EncodeToString(raw)
	recs = append(recs, TokenRec{Name: name, Scope: scope, Hash: hashToken(tok), Created: time.Now().UTC()})
	if err := s.save(recs); err != nil {
		return "", err
	}
	s.mtime = time.Time{}
	return tok, nil
}

func (s *TokenStore) Remove(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, err := s.load()
	if err != nil {
		return err
	}
	out := recs[:0:0]
	found := false
	for _, r := range recs {
		if r.Name == name {
			found = true
			continue
		}
		out = append(out, r)
	}
	if !found {
		return fmt.Errorf("token %q inesistente", name)
	}
	s.mtime = time.Time{}
	return s.save(out)
}

func (s *TokenStore) List() ([]TokenRec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

// Count restituisce il numero di token registrati.
func (s *TokenStore) Count() int {
	r, _ := s.List()
	return len(r)
}

// Verify controlla un token. Il file viene riletto se cambiato (al massimo
// una volta al secondo), così add/rm hanno effetto senza riavviare il server.
func (s *TokenStore) Verify(tok string) (name, scope string, ok bool) {
	if tok == "" {
		return "", "", false
	}
	s.mu.Lock()
	if time.Since(s.last) > time.Second {
		s.last = time.Now()
		if st, err := os.Stat(s.Path); err == nil {
			if !st.ModTime().Equal(s.mtime) || st.Size() != s.size {
				if recs, err := s.load(); err == nil {
					s.recs, s.mtime, s.size = recs, st.ModTime(), st.Size()
				}
			}
		} else {
			s.recs, s.mtime, s.size = nil, time.Time{}, 0
		}
	}
	recs := s.recs
	s.mu.Unlock()

	h := hashToken(tok)
	for _, r := range recs { // nessuna uscita anticipata: tempo indipendente dal token
		if subtle.ConstantTimeCompare([]byte(h), []byte(r.Hash)) == 1 {
			name, scope, ok = r.Name, r.Scope, true
		}
	}
	return
}

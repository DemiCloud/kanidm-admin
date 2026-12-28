package app

import (
	"context"
	"os"
	"path/filepath"
	"sync"

	"github.com/DemiCloud/DemiBase/secret"
)

const (
	sessionsFile = "sessions.bin"
	// plainFile is where versions up to 0.1.1 kept tokens unencrypted.
	plainFile = "tokens.json"
)

// secretStore is the part of secret.Store the cache uses.
type secretStore interface {
	Get(key string) ([]byte, bool, error)
	Set(key string, value []byte) error
	Delete(key string) error
}

// openKeyring opens the encrypted session file; tests replace it, so that they
// never touch the real keyring.
var openKeyring = func(path string) (secretStore, error) {
	// One at a time: two first uses could each create the key.
	keyringMu.Lock()
	defer keyringMu.Unlock()
	return secret.Open(context.Background(), "kanidm-admin", path)
}

var keyringMu sync.Mutex

// tokenCache keeps session tokens per cluster, encrypted under a key the OS
// holds, or only in memory where there is no keyring. It exists only when the
// config sets cache = true.
type tokenCache struct {
	store   func() secretStore
	changed func() // called when the state below changes, on any goroutine

	mu       sync.Mutex
	opened   bool // the keyring has answered
	volatile bool // there is none: tokens stay in memory
	failed   bool // the last save failed
}

// newTokenCache starts opening the keyring in the background, as that can take
// seconds; the first use waits for it. changed may be nil.
func newTokenCache(dir string, changed func()) *tokenCache {
	open := openKeyring
	t := &tokenCache{changed: changed}
	t.store = sync.OnceValue(func() secretStore {
		s, err := open(filepath.Join(dir, sessionsFile))
		t.mu.Lock()
		defer t.mu.Unlock()
		t.opened, t.volatile = true, err != nil
		if err != nil {
			return &memStore{m: map[string][]byte{}, volatile: true}
		}
		return s
	})
	go func() {
		t.store()
		t.notify()
	}()
	return t
}

func (t *tokenCache) notify() {
	if t.changed != nil {
		t.changed()
	}
}

// state is what is known about the cache, without waiting for the keyring.
func (t *tokenCache) state() (opened, volatile, failed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.opened, t.volatile, t.failed
}

// removePlainTokens deletes the unencrypted file of earlier versions.
func removePlainTokens(dir string) { _ = os.Remove(filepath.Join(dir, plainFile)) }

// persists reports whether tokens outlive the app. It waits for the keyring.
func (t *tokenCache) persists() bool {
	m, ok := t.store().(*memStore)
	return !ok || !m.volatile
}

// Get returns the cached token for cluster, or "". A file that cannot be read
// only means signing in again.
func (t *tokenCache) Get(cluster string) string {
	v, ok, err := t.store().Get(cluster)
	if err != nil || !ok {
		return ""
	}
	return string(v)
}

// Put stores (or, for an empty token, removes) the token for cluster.
func (t *tokenCache) Put(cluster, token string) error {
	var err error
	if token == "" {
		err = t.store().Delete(cluster)
	} else {
		err = t.store().Set(cluster, []byte(token))
	}
	t.mu.Lock()
	before := t.failed
	// Removing an absent token writes nothing, so only a save clears a failure.
	if err != nil {
		t.failed = true
	} else if token != "" {
		t.failed = false
	}
	changed := before != t.failed
	t.mu.Unlock()
	if changed {
		t.notify()
	}
	return err
}

// memStore stands in for the file where there is no keyring.
type memStore struct {
	mu       sync.Mutex
	m        map[string][]byte
	volatile bool // forgotten when the app closes
}

func (s *memStore) Get(key string) ([]byte, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[key]
	return v, ok, nil
}

func (s *memStore) Set(key string, value []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[key] = value
	return nil
}

func (s *memStore) Delete(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, key)
	return nil
}

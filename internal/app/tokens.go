package app

import "github.com/DemiCloud/DemiBase"

// tokenCache keeps session tokens per cluster in a user-only file. It exists
// only when the config sets cache = true.
type tokenCache struct{ path string }

func (t tokenCache) read() map[string]string {
	m := map[string]string{}
	_ = demibase.LoadJSON(t.path, &m) // an unreadable cache only means signing in again
	return m
}

// Get returns the cached token for cluster, or "".
func (t tokenCache) Get(cluster string) string { return t.read()[cluster] }

// Put stores (or, for an empty token, removes) the token for cluster.
func (t tokenCache) Put(cluster, token string) error {
	m := t.read()
	if token == "" {
		if _, ok := m[cluster]; !ok {
			return nil
		}
		delete(m, cluster)
	} else {
		m[cluster] = token
	}
	return demibase.SaveJSON(t.path, m)
}

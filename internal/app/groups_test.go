package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func TestSavePolicy(t *testing.T) {
	const (
		results  = "limit_search_max_results"
		filter   = "limit_search_max_filter_test"
		fallback = "allow_primary_cred_fallback"
	)
	stored := map[string][]string{results: {"100"}, fallback: {"true"}}
	tests := []struct {
		name    string
		edit    map[string]string // what differs from what is stored
		written []string          // the attributes written
		after   map[string][]string
	}{
		{"sets one, keeps the rest", map[string]string{filter: "2048"}, []string{filter},
			map[string][]string{results: {"100"}, filter: {"2048"}, fallback: {"true"}}},
		{"changes a switch", map[string]string{fallback: "false"}, []string{fallback},
			map[string][]string{results: {"100"}, fallback: {"false"}}},
		{"unsets", map[string]string{fallback: "", results: ""}, []string{fallback, results},
			map[string][]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			attrs := map[string][]string{}
			for k, v := range stored {
				attrs[k] = v
			}
			var written []string
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				attr, ok := strings.CutPrefix(r.URL.Path, "/v1/group/g1/_attr/")
				if !ok {
					switch r.URL.Path {
					case "/status":
						w.Write([]byte(`true`))
					case "/v1/self":
						w.Write([]byte(`{"youare":{"attrs":{"uuid":["u0"],"spn":["admin@idm.example.com"]}}}`))
					default:
						w.Write([]byte(`[]`))
					}
					return
				}
				if r.Method == http.MethodGet {
					json.NewEncoder(w).Encode(attrs[attr])
					return
				}
				written = append(written, attr)
				var v []string
				if err := json.NewDecoder(r.Body).Decode(&v); err != nil {
					t.Error(err)
				}
				if r.Method == http.MethodDelete {
					delete(attrs, attr)
				} else {
					attrs[attr] = v
				}
				w.Write([]byte(`null`))
			}))
			defer srv.Close()

			var client *kanidm.Client
			cfg := &config.Config{Clusters: []config.Cluster{{Name: "test", URL: srv.URL}}}
			root := New(func(cl config.Cluster) (c *kanidm.Client, err error) {
				client, err = kanidm.New(kanidm.Options{BaseURL: cl.URL, Token: "t", Insecure: true})
				return client, err
			}, cfg)
			s := ui.NewSim(ui.Config{Root: root}, 1000, 700)
			root.Start(s.App())
			s.Frame()

			e := kanidm.Entry{Attrs: kanidm.Attrs{"uuid": {"g1"}, "class": {"account_policy"}, kindAttr: {kanidm.Group}}}
			want := map[string]string{}
			for k, v := range stored {
				e.Attrs[k] = v
			}
			for _, a := range policy {
				want[a.attr] = e.Get(a.attr)
			}
			for k, v := range tt.edit {
				want[k] = v
			}
			for end := time.Now().Add(5 * time.Second); ; s.Frame() {
				if _, c := root.signedIn(); c != nil {
					break
				}
				if time.Now().After(end) {
					t.Fatalf("never signed in:\n%s", s.Dump())
				}
				time.Sleep(10 * time.Millisecond)
			}
			root.savePolicy("test", e, want, nil)
			for end := time.Now().Add(5 * time.Second); len(root.history) == 0; s.Frame() {
				if time.Now().After(end) {
					t.Fatalf("never saved:\n%s", s.Dump())
				}
				time.Sleep(10 * time.Millisecond)
			}
			check := func(what string, state map[string][]string) {
				t.Helper()
				mu.Lock()
				defer mu.Unlock()
				if !reflect.DeepEqual(attrs, state) {
					t.Errorf("%s: %v, want %v", what, attrs, state)
				}
				if !sameValues(written, tt.written) {
					t.Errorf("%s: wrote %v, want %v", what, written, tt.written)
				}
				written = nil
			}
			check("save", tt.after)
			if err := root.history[0].back(context.Background(), client); err != nil {
				t.Fatal(err)
			}
			check("undo", stored)
		})
	}
}

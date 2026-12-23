package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func TestClientSettingValues(t *testing.T) {
	public := kanidm.Entry{Attrs: map[string][]string{"class": {"oauth2_resource_server", "oauth2_resource_server_public"}}}
	tests := []struct {
		name   string
		entry  kanidm.Entry
		attr   string
		stored []string // on the server
		on     bool     // the switch as shown
		write  []string // what flipping it stores
	}{
		{"pkce default", kanidm.Entry{}, "oauth2_allow_insecure_client_disable_pkce", nil, true, []string{"true"}},
		{"pkce disabled", kanidm.Entry{}, "oauth2_allow_insecure_client_disable_pkce", []string{"true"}, false, []string{}},
		{"consent default", kanidm.Entry{}, "oauth2_consent_prompt_enable", nil, true, []string{"false"}},
		{"consent off", kanidm.Entry{}, "oauth2_consent_prompt_enable", []string{"false"}, false, []string{}},
		{"short names default", kanidm.Entry{}, "oauth2_prefer_short_username", nil, false, []string{"true"}},
		{"localhost on", public, "oauth2_allow_localhost_redirect", []string{"true"}, true, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := kanidm.Entry{Attrs: map[string][]string{"class": tt.entry.Attrs["class"], tt.attr: tt.stored}}
			for _, s := range clientSettings(e) {
				if s.attr != tt.attr {
					continue
				}
				if got := s.on(e); got != tt.on {
					t.Errorf("on = %v, want %v", got, tt.on)
				}
				if got := s.values(!tt.on); !reflect.DeepEqual(got, tt.write) {
					t.Errorf("values = %#v, want %#v", got, tt.write)
				}
				return
			}
			t.Fatalf("no setting %s", tt.attr)
		})
	}
}

func TestParseClaimMap(t *testing.T) {
	tests := []struct {
		in   string
		want claimMap
		ok   bool
	}{
		{`role:team@idm.example.com:,:"reader,writer"`, claimMap{"role", "team@idm.example.com", "csv", []string{"reader", "writer"}}, true},
		{`role:team@idm.example.com: :"reader"`, claimMap{"role", "team@idm.example.com", "ssv", []string{"reader"}}, true},
		{`role:team@idm.example.com:;:"a:b"`, claimMap{"role", "team@idm.example.com", "array", []string{"a:b"}}, true},
		{"nonsense", claimMap{}, false},
	}
	for _, tt := range tests {
		got, ok := parseClaimMap(tt.in)
		if ok != tt.ok || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("parseClaimMap(%q) = %+v, %v", tt.in, got, ok)
		}
	}
}

func TestLoadImage(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("fetched over plain http")
	}))
	defer plain.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("image fetch carried credentials")
		}
		switch r.URL.Path {
		case "/logo":
			w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
		case "/down":
			http.Redirect(w, r, plain.URL+"/logo", http.StatusFound)
			return
		case "/moved":
			http.Redirect(w, r, "/logo", http.StatusFound)
			return
		case "/page":
			w.Header().Set("Content-Type", "text/html")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
		w.Write([]byte("<svg/>"))
	}))
	defer srv.Close()
	old := imageClient.Transport
	imageClient.Transport = srv.Client().Transport
	defer func() { imageClient.Transport = old }()
	file := filepath.Join(t.TempDir(), "my logo.png")
	if err := os.WriteFile(file, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ from, name, data string }{
		{file, file, "png"},
		{"file://" + filepath.ToSlash(file), file, "png"},
		{srv.URL + "/logo", "image.svg", "<svg/>"},
		{srv.URL + "/moved", "image.svg", "<svg/>"},
		{srv.URL + "/down", "", ""},
		{plain.URL + "/logo", "", ""},
		{srv.URL + "/page", "", ""},
		{srv.URL + "/gone", "", ""},
	}
	for _, tt := range tests {
		name, data, err := loadImage(context.Background(), tt.from)
		if tt.name == "" {
			if err == nil {
				t.Errorf("loadImage(%q) = %q, want an error", tt.from, name)
			}
			continue
		}
		if err != nil || filepath.Clean(name) != filepath.Clean(tt.name) || string(data) != tt.data {
			t.Errorf("loadImage(%q) = %q, %q, %v", tt.from, name, data, err)
		}
	}
}

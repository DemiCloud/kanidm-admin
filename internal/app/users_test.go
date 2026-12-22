package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func TestUsersPage(t *testing.T) {
	answers := map[string]string{
		"/status":             `true`,
		"/v1/self":            `{"youare":{"attrs":{"uuid":["u0"],"spn":["admin@idm.example.com"]}}}`,
		"/v1/person":          `[{"attrs":{"uuid":["u1"],"name":["alice"],"displayname":["Alice"],"spn":["alice@idm.example.com"]}}]`,
		"/v1/service_account": `[{"attrs":{"uuid":["u2"],"name":["backup"],"displayname":["Backup job"],"spn":["backup@idm.example.com"]}}]`,
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(answers[r.URL.Path]))
	}))
	defer srv.Close()

	cfg := &config.Config{Clusters: []config.Cluster{{Name: "test", URL: srv.URL}}}
	root := New(func(cl config.Cluster) (*kanidm.Client, error) {
		return kanidm.New(kanidm.Options{BaseURL: cl.URL, Token: "t", Insecure: true})
	}, cfg)
	s := ui.NewSim(ui.Config{Root: root}, 1000, 700)
	root.Start(s.App())
	s.Frame()
	if err := s.ClickText("Users"); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); !s.Has("2 of 2"); s.Frame() {
		if time.Now().After(end) {
			t.Fatalf("users never loaded:\n%s", s.Dump())
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, want := range []string{"alice", "Backup job", "Person", "Service"} {
		if !s.Has(want) {
			t.Errorf("missing %q", want)
		}
	}
	if path := os.Getenv("SIM_PNG"); path != "" {
		if err := s.PNG(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSetAttrsPartial(t *testing.T) {
	tests := []struct {
		name string
		fail string // the attribute the server refuses
		want []string
	}{
		{name: "first", fail: "description", want: []string{"description, mail, name: "}},
		{name: "later", fail: "mail", want: []string{"saved: description\n", "not confirmed: mail, name\n"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/"+tc.fail) {
					w.WriteHeader(http.StatusInternalServerError)
				}
			}))
			defer srv.Close()
			c, err := kanidm.New(kanidm.Options{BaseURL: srv.URL, Token: "t", Insecure: true})
			if err != nil {
				t.Fatal(err)
			}
			e := kanidm.Entry{Attrs: kanidm.Attrs{kindAttr: {kanidm.Group}, "uuid": {"g1"}, "name": {"ops"}}}
			err = setAttrs(context.Background(), c, e, map[string]string{"name": "admins", "description": "d", "mail": "ops@example.com"})
			for _, want := range tc.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("err = %v, want %q", err, want)
				}
			}
		})
	}
}

func TestValues(t *testing.T) {
	e := kanidm.Entry{Attrs: kanidm.Attrs{"mail": {"alice@example.com", "a@example.org"}}}
	for _, c := range []struct {
		name, attr, v string
		want          []string
	}{
		{"keeps other addresses", "mail", "new@example.com", []string{"new@example.com", "a@example.org"}},
		{"clears only the first", "mail", "", []string{"a@example.org"}},
		{"promotes without repeating", "mail", "a@example.org", []string{"a@example.org"}},
		{"sets", "displayname", "Alice", []string{"Alice"}},
		{"purges with an empty list", "displayname", "", []string{}},
	} {
		got := values(e, c.attr, c.v)
		if got == nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: got %#v, want %#v", c.name, got, c.want)
		}
	}
}

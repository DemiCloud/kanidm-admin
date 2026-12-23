package kanidm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRedirectNotFollowed(t *testing.T) {
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("redirect followed: %s %s", r.Method, r.URL.Path)
	}))
	defer other.Close()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		code := http.StatusTemporaryRedirect // keeps the method and body
		if r.Method == http.MethodGet {
			code = http.StatusFound
		}
		http.Redirect(w, r, other.URL+r.URL.Path, code)
	}))
	defer srv.Close()
	c, err := New(Options{BaseURL: srv.URL, Token: "t", Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tests := []struct {
		name string
		do   func() error
	}{
		{"status", func() error { _, err := c.Status(ctx); return err }},
		{"read", func() error { _, err := c.Groups(ctx); return err }},
		{"write", func() error { return c.SetAttr(ctx, Person, "alice", "mail", "alice@example.com") }},
		{"image", func() error { _, err := c.Image(ctx, "wiki"); return err }},
		{"upload", func() error { return c.SetImage(ctx, "wiki", "a.png", []byte("x")) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var e *Error
			err := tt.do()
			if !errors.As(err, &e) || e.Status/100 != 3 || !strings.Contains(err.Error(), "redirect to "+other.URL+" not followed") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

func TestDotSegments(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("null"))
	}))
	defer srv.Close()
	c, err := New(Options{BaseURL: srv.URL, Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		id string
		ok bool
	}{{".", false}, {"..", false}, {"...", true}, {"a.b", true}, {"../x", true}} {
		err := c.Delete(context.Background(), Group, tt.id)
		if (err == nil) != tt.ok {
			t.Errorf("Delete(%q) = %v", tt.id, err)
		}
	}
}

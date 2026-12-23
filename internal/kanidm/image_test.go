package kanidm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientImage(t *testing.T) {
	tests := []struct {
		name    string
		code    int
		body    []byte
		wantErr bool
	}{
		{
			name:    "200 with bytes",
			code:    200,
			body:    []byte("image data"),
			wantErr: false,
		},
		{
			name:    "404",
			code:    404,
			body:    []byte("not found"),
			wantErr: true,
		},
		{
			name:    "too large",
			code:    200,
			body:    make([]byte, MaxImage+1),
			wantErr: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/ui/images/oauth2/test" {
					t.Errorf("path = %s", r.URL.Path)
				}
				w.WriteHeader(tc.code)
				w.Write(tc.body)
			}))
			defer srv.Close()
			c, err := New(Options{BaseURL: srv.URL, Insecure: true})
			if err != nil {
				t.Fatal(err)
			}
			data, err := c.Image(context.Background(), "test")
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if err != nil {
				if !strings.Contains(err.Error(), "HTTP") && !strings.Contains(err.Error(), "image is over") {
					t.Errorf("want *Error or size error, got %T", err)
				}
			} else if string(data) != string(tc.body) {
				t.Errorf("data = %q, want %q", data, tc.body)
			}
		})
	}
}

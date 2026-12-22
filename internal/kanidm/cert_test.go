package kanidm

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCertificate(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte(`true`))
	}))
	defer srv.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	block := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(ca, block, 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name     string
		opts     Options
		refused  bool
		verified bool
	}{
		{name: "trusted CA file", opts: Options{CAPath: ca}, verified: true},
		{name: "unknown authority", refused: true},
		{name: "insecure", opts: Options{Insecure: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := tt.opts
			opts.BaseURL = srv.URL
			c, err := New(opts)
			if err != nil {
				t.Fatal(err)
			}
			_, err = c.Status(context.Background())
			if got := IsCertificateError(err); got != tt.refused {
				t.Fatalf("IsCertificateError(%v) = %v, want %v", err, got, tt.refused)
			}
			cert, ok := c.Certificate()
			if ok == tt.refused {
				t.Fatalf("Certificate() ok = %v", ok)
			}
			if cert.Verified != tt.verified {
				t.Errorf("Verified = %v, want %v", cert.Verified, tt.verified)
			}
		})
	}
}

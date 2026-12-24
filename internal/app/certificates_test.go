package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadCertificate(t *testing.T) {
	const cert = `-----BEGIN CERTIFICATE-----
MIIBdTCCARugAwIBAgIUGuTSbRESbeR7FVGfL3GI/dbJ7HEwCgYIKoZIzj0EAwIw
EDEOMAwGA1UEAwwFYWxpY2UwHhcNMjYxMjI0MDkwOTM3WhcNMjcwMTIzMDkwOTM3
WjAQMQ4wDAYDVQQDDAVhbGljZTBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABDJR
92nrdGcLgSiTbxLOkyYXUsL9le35CphGsEsHcTe13EgtIcWXU+AId5toMrCpXJyk
HziFhY0GyCNlVx0/vJ+jUzBRMB0GA1UdDgQWBBRk91jhDaSCj2XC4YI5jE82nXHW
yTAfBgNVHSMEGDAWgBRk91jhDaSCj2XC4YI5jE82nXHWyTAPBgNVHRMBAf8EBTAD
AQH/MAoGCCqGSM49BAMCA0gAMEUCIQDjv7pGA2qBuMWcBXktA1uzcK68x2omBBW5
cawxXAbYfgIgBZFe0hD+KRBAgsGSS71f+fLOIp70IUuRKlDyXrTfsN0=
-----END CERTIFICATE-----
`
	const key = "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"
	tests := []struct {
		name, content string
		ok            bool
	}{
		{"certificate", cert, true},
		{"text before it", "subject=alice\n" + cert, true},
		{"private key", key, false},
		{"certificate and key", cert + key, false},
		{"two certificates", cert + cert, false},
		{"not PEM", "hello", false},
		{"too large", strings.Repeat("x", certificateLimit+1), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "c.pem")
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := readCertificate(path)
			if (err == nil) != tt.ok {
				t.Fatalf("err = %v, want ok %v", err, tt.ok)
			}
			if tt.ok && got != cert {
				t.Errorf("sent %q", got)
			}
		})
	}
}

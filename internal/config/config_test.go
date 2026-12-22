package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/DemiCloud/DemiBase"
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		file    string // empty: no file
		wantErr string
		check   func(t *testing.T, c *Config)
	}{
		{name: "missing", check: func(t *testing.T, c *Config) {
			if len(c.Clusters) != 0 {
				t.Fatal("want empty")
			}
		}},
		{name: "full", file: `
default = "home"
user = "alice"
cache = true

[[cluster]]
name = "home"
url = "https://idm.example.com"
nodes = ["https://node1.example.com", "https://node2.example.com"]
ca = "ca.pem"
`, check: func(t *testing.T, c *Config) {
			cl, ok := c.DefaultCluster()
			if !ok || cl.URL != "https://idm.example.com" || len(cl.Nodes) != 2 {
				t.Fatalf("cluster = %+v", cl)
			}
			if !c.Cache || c.User != "alice" {
				t.Fatalf("cfg = %+v", c)
			}
			if !strings.HasSuffix(cl.CA, "ca.pem") || !filepath.IsAbs(cl.CA) {
				t.Fatalf("ca = %q", cl.CA)
			}
		}},
		{name: "only one is default", file: "[[cluster]]\nurl = \"https://idm.example.com\"\n",
			check: func(t *testing.T, c *Config) {
				cl, ok := c.DefaultCluster()
				if !ok || cl.Name != "https://idm.example.com" {
					t.Fatalf("cluster = %+v", cl)
				}
			}},
		{name: "no url", file: "[[cluster]]\nname = \"x\"\n", wantErr: "no url"},
		{name: "http url", file: "[[cluster]]\nurl = \"http://idm.example.com\"\n", wantErr: "not an https"},
		{name: "http node", file: "[[cluster]]\nurl = \"https://idm.example.com\"\nnodes = [\"http://node1.example.com\"]\n", wantErr: "not an https"},
		{name: "no scheme", file: "[[cluster]]\nurl = \"idm.example.com\"\n", wantErr: "not an https"},
		{name: "credentials in url", file: "[[cluster]]\nurl = \"https://alice@idm.example.com\"\n", wantErr: "not an https"},
		{name: "bare node", file: "[[cluster]]\nurl = \"https://idm.example.com\"\nnodes = [\"node1.example.com\"]\n",
			check: func(t *testing.T, c *Config) {
				if got := c.Clusters[0].Nodes[0]; got != "https://node1.example.com" {
					t.Fatalf("node = %q", got)
				}
			}},
		{name: "bad toml", file: "default = ", wantErr: FileName},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), FileName)
			if tc.file != "" {
				if err := os.WriteFile(p, []byte(tc.file), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			c, err := Load(p, demibase.Dirs{})
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, c)
		})
	}
}

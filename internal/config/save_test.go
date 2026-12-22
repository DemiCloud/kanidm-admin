package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/DemiCloud/DemiBase"
)

func TestSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	c, err := Load(path, demibase.Dirs{})
	if err != nil {
		t.Fatal(err)
	}
	c.User, c.Default = "alice", "home"
	c.Clusters = []Cluster{{Name: "home", URL: "https://idm.example.com",
		Nodes: []string{"https://idm1.example.com"}, CA: filepath.Join(c.Dir, "ca.pem")}}
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), c.Dir) {
		t.Errorf("CA path not written relative:\n%s", b)
	}
	got, err := Load(path, demibase.Dirs{})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, c) {
		t.Errorf("got %+v, want %+v", got, c)
	}
	if err := got.Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Error(err)
	}
}

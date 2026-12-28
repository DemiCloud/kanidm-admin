// Command kanidm-admin manages a KanIDM server from a window or a terminal.
package main

import (
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/app"
	"github.com/DemiCloud/kanidm-admin/internal/config"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
	"github.com/spf13/pflag"
)

var version = "dev"

const usage = `kanidm-admin - manage a KanIDM server in a window or a terminal

Usage: kanidm-admin [flags]

  -c, --config FILE   config file (env KANIDM_ADMIN_CONFIG)
      --token-file F  file holding a bearer token (env KANIDM_TOKEN_FILE)
      --insecure      skip certificate verification (development only)
      --tui           run in the terminal
  -V, --version       print the version
  -h, --help          show this help
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		attachConsole() // no-op once attached; lets startup errors be seen
		fmt.Fprintln(os.Stderr, "kanidm-admin:", err)
		os.Exit(1)
	}
}

func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// bindToken gives the token to one cluster only: the one connected at start,
// or without one the first connected to. Its URL is what identifies it.
func bindToken(token string, start config.Cluster, ok bool) func(config.Cluster) string {
	var once sync.Once
	url := start.URL
	return func(cl config.Cluster) string {
		once.Do(func() {
			if !ok {
				url = cl.URL
			}
		})
		if cl.URL != url {
			return ""
		}
		return token
	}
}

func run(args []string) error {
	fs := pflag.NewFlagSet("kanidm-admin", pflag.ContinueOnError)
	fs.Usage = func() {}
	var (
		cfgFile   = fs.StringP("config", "c", env("KANIDM_ADMIN_CONFIG", ""), "")
		tokenFile = fs.String("token-file", env("KANIDM_TOKEN_FILE", ""), "")
		insecure  = fs.Bool("insecure", false, "")
		tui       = fs.Bool("tui", false, "")
		ver       = fs.BoolP("version", "V", false, "")
		help      = fs.BoolP("help", "h", false, "")
	)
	if err := fs.Parse(args); err != nil {
		attachConsole()
		return err
	}
	if *help || *ver || *tui {
		attachConsole()
	}
	switch {
	case *help:
		fmt.Print(usage)
		return nil
	case *ver:
		fmt.Println(version)
		return nil
	}
	token := ""
	if *tokenFile != "" {
		b, err := os.ReadFile(*tokenFile)
		if err != nil {
			return err
		}
		token = strings.TrimSpace(string(b))
	}
	path, dirs, err := config.Find(*cfgFile)
	if err != nil {
		return err
	}
	cfg, err := config.Load(path, dirs)
	if err != nil {
		return err
	}
	start, ok := cfg.DefaultCluster()
	tokenOf := bindToken(token, start, ok)
	connect := func(cl config.Cluster) (*kanidm.Client, error) {
		return kanidm.New(kanidm.Options{BaseURL: cl.URL, Nodes: cl.Nodes, CAPath: cl.CA, Token: tokenOf(cl), Insecure: *insecure})
	}
	if *tui {
		os.Setenv("DEMIGLASS_BACKEND", "tui")
	}
	root := app.New(connect, cfg)
	root.Version, root.Insecure = version, *insecure
	win := ui.Config{Title: "Kanidm Admin", Size: ui.Size{W: 1000, H: 700}, Root: root, Icon: app.Icon(), AppID: "io.github.demicloud.kanidm-admin", Borderless: true, HitTest: root.HitTest}
	if os.Getenv("DEMIGLASS_BACKEND") != "tui" {
		root.Window(&win)
	}
	a := ui.New(win)
	root.Start(a)
	defer root.Close()
	return a.Run()
}

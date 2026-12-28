package app

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	demibase "github.com/DemiCloud/DemiBase"
	"github.com/DemiCloud/DemiGlass/ui"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// Things saved to a file: the membership graph and the API description.

// graph draws who is a member of what, as Graphviz or else as Mermaid.
// Dynamic groups are left out: they hold everyone of a kind.
func graph(groups []kanidm.Entry, dot bool) string {
	var b strings.Builder
	ids := map[string]string{}
	node := func(spn string) string {
		if id, ok := ids[spn]; ok {
			return id
		}
		id := fmt.Sprintf("n%d", len(ids))
		ids[spn] = id
		name, _, _ := strings.Cut(spn, "@")
		name = strings.ReplaceAll(name, `"`, "'")
		if dot {
			fmt.Fprintf(&b, "  %s [label=\"%s\"];\n", id, strings.ReplaceAll(name, `\`, `\\`))
		} else {
			fmt.Fprintf(&b, "  %s[\"%s\"]\n", id, name)
		}
		return id
	}
	arrow := "  %s --> %s\n"
	if dot {
		b.WriteString("digraph members {\n  rankdir=LR;\n")
		arrow = "  %s -> %s;\n"
	} else {
		b.WriteString("graph LR\n")
	}
	for _, g := range groups {
		if slices.Contains(g.Attrs["class"], "dyngroup") {
			continue
		}
		for _, m := range g.Attrs["member"] {
			from, to := node(g.Get("spn")), node(m)
			fmt.Fprintf(&b, arrow, from, to)
		}
	}
	if dot {
		b.WriteString("}\n")
	}
	return b.String()
}

func (r *Root) saveGraph(cluster string) {
	r.saveFile(cluster, "Export membership graph", "members.mmd",
		[]ui.FileFilter{{Name: "Mermaid", Exts: []string{"mmd"}}, {Name: "Graphviz", Exts: []string{"dot", "gv"}}},
		func(ctx context.Context, c *kanidm.Client, path string) ([]byte, error) {
			groups, err := c.Groups(ctx)
			ext := strings.ToLower(filepath.Ext(path))
			return []byte(graph(groups, ext == ".dot" || ext == ".gv")), err
		})
}

func (r *Root) saveAPIDescription(cluster string) {
	r.saveFile(cluster, "Save API description", "kanidm-openapi.json",
		[]ui.FileFilter{{Name: "JSON", Exts: []string{"json"}}},
		func(ctx context.Context, c *kanidm.Client, _ string) ([]byte, error) {
			return c.APIDescription(ctx)
		})
}

// saveFile asks where to save and writes there what content returns.
func (r *Root) saveFile(cluster, title, name string, filters []ui.FileFilter,
	content func(ctx context.Context, c *kanidm.Client, path string) ([]byte, error)) {
	r.app.SaveFile(ui.FileDialog{Title: title, Name: name, Filters: filters}, func(path string, err error) {
		switch {
		case err != nil:
			r.app.Alert(title, err.Error())
		case path != "":
			r.writeFile(cluster, title, path, content)
		}
	})
}

func (r *Root) writeFile(cluster, title, path string,
	content func(ctx context.Context, c *kanidm.Client, path string) ([]byte, error)) {
	r.run(cluster, title, false, func(ctx context.Context, c *kanidm.Client) error {
		data, err := content(ctx, c, path)
		if err != nil {
			return err
		}
		return demibase.WriteFile(path, data, 0o600)
	}, func() { r.app.Toast("Saved " + filepath.Base(path)) })
}

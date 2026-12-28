package app

import (
	"path/filepath"
	"reflect"
	"strings"

	"github.com/DemiCloud/DemiBase"
	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// prefs is what the window remembers between runs, in window.json in the
// state directory: its size, the tab shown, the View menu and the tables.
type prefs struct {
	ui.WindowState                    // the toolkit keeps it current
	Page            string            `json:"page,omitempty"` // tab title
	ServiceAccounts bool              `json:"service_accounts"`
	GroupTree       bool              `json:"group_tree"`
	BuiltIns        bool              `json:"built_ins"`
	Tables          map[string]string `json:"tables,omitempty"` // tab title: ui.Table.Layout
	PreviewChanges  bool              `json:"preview_changes,omitempty"`
}

// builtinPrefix starts the UUIDs KanIDM reserves for the entries it ships:
// admin, idm_admin, anonymous, the idm_* groups, system_admins and so on.
const builtinPrefix = "00000000-0000-0000-0000-"

func builtin(e kanidm.Entry) bool { return strings.HasPrefix(e.Get("uuid"), builtinPrefix) }

func (r *Root) statePath() string {
	if r.cfg.StateDir == "" {
		return ""
	}
	return filepath.Join(r.cfg.StateDir, "window.json")
}

// readState reads the saved view; a missing or unreadable file gives the
// defaults.
func (r *Root) readState() prefs {
	def := prefs{ServiceAccounts: true}
	saved := def
	if path := r.statePath(); path == "" || demibase.LoadJSON(path, &saved) != nil {
		return def
	}
	return saved
}

// Window restores the saved window geometry into cfg and records later changes.
// Call it before the app is made; a terminal has no window to restore.
func (r *Root) Window(cfg *ui.Config) {
	cfg.State = &r.prefs.WindowState
	cfg.OnClose = func() {
		r.clearSecret()
		r.saveState()
	}
}

// loadState restores the saved view once the tabs exist.
func (r *Root) loadState() {
	for i, p := range r.pages {
		if p != nil {
			p.table.SetLayout(r.prefs.Tables[r.tabs.Titles[i]])
			// Layouts saved by 0.1.x hold the old, truncating POSIX width.
			for j, c := range p.table.Columns {
				if c.Title == "POSIX" && c.Width == 70 {
					p.table.Columns[j].Width = posixWidth
				}
			}
		}
	}
	for i, title := range r.tabs.Titles {
		if title == r.prefs.Page {
			r.tabs.Select(i)
		}
	}
	r.saved = r.currentState()
}

// currentState is the view as it is now.
func (r *Root) currentState() prefs {
	s := r.prefs
	s.Page = r.tabs.Titles[r.tabs.Selected]
	s.Tables = map[string]string{}
	for i, p := range r.pages {
		if p != nil {
			s.Tables[r.tabs.Titles[i]] = p.table.Layout()
		}
	}
	return s
}

// saveState writes the view if it changed. Losing it is harmless, so a failed
// write is only retried on the next change.
func (r *Root) saveState() {
	s := r.currentState()
	if r.statePath() == "" || reflect.DeepEqual(s, r.saved) {
		return
	}
	r.saved = s
	_ = demibase.SaveJSON(r.statePath(), s)
}

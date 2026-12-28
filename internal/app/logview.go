package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
)

const (
	logTitle      = "Application Log"
	logWarning    = "The file contains cluster, account and entry names."
	diagnosticMax = 20 // newest failures in a diagnostic report
)

// storageStatus is the status line under the log.
var storageStatus = map[logStorage]string{
	logOpening: "Storage: checking",
	logKept:    "Storage: persistent (encrypted)",
	logMemory:  "Storage: not persistent (no keyring)",
	logNoDir:   "Storage: not persistent",
	logUnsaved: "Storage: not persistent (save failed)",
}

// logView is the Application Log tab.
type logView struct {
	r       *Root
	table   ui.Table
	rows    []logEvent // newest first
	version int
}

func newLogView(r *Root) *logView {
	v := &logView{r: r, version: -1}
	cells := []func(logEvent) string{
		func(e logEvent) string { return e.Time.Local().Format("2006-01-02 15:04:05") },
		func(e logEvent) string { return e.Level },
		func(e logEvent) string { return e.Cluster },
		func(e logEvent) string { return e.Account },
		func(e logEvent) string { return e.Operation },
		func(e logEvent) string {
			if e.Name != "" {
				return e.Name
			}
			return e.UUID
		},
		func(e logEvent) string { return e.Outcome },
		func(e logEvent) string { return e.Error },
	}
	v.table = ui.Table{
		Columns: []ui.Column{{Title: "Time", Width: 170}, {Title: "Level", Width: 70}, {Title: "Cluster", Width: 100},
			{Title: "Account", Width: 140}, {Title: "Operation", Width: 180}, {Title: "Object", Width: 140},
			{Title: "Outcome", Width: 90}, {Title: "Error", Width: 360}},
		Len:  func() int { return len(v.rows) },
		Cell: func(row, col int) string { return cells[col](v.rows[row]) },
		Key:  func(row int) string { return fmt.Sprint(v.rows[row].seq) },
		OnActivate: func(row int) {
			if row >= 0 && row < len(v.rows) {
				v.show(v.rows[row])
			}
		},
		Placeholder: "Nothing logged",
	}
	return v
}

func (v *logView) sync() {
	if version, _ := v.r.log.state(); version != v.version {
		v.version, v.rows = version, v.r.log.newest()
		v.table.Refresh()
	}
}

// Draw implements ui.View.
func (v *logView) Draw(c *ui.Canvas, body ui.Rect) {
	v.sync()
	pad, gap := c.Cols(8, 1), c.Cols(8, 1)
	y := body.Y + c.Rows(8, 0)
	x := body.X + pad
	var export, clear func()
	if len(v.rows) > 0 {
		export, clear = v.export, v.confirmClear
	}
	x += c.Button("Export…", x, y, 0, export) + gap
	x += c.Button("Clear", x, y, 0, clear) + gap
	top := y + c.RowHeight() + c.Rows(8, 0)
	bottom := body.Y + body.H - c.RowHeight()
	v.table.Draw(c, ui.Rect{X: body.X, Y: top, W: body.W, H: bottom - top})
	_, storage := v.r.log.state()
	c.Text(storageStatus[storage], body.X+pad, bottom+c.Rows(8, 0), 14, false, c.Theme().Text)
}

// Event implements ui.View.
func (v *logView) Event(e ui.Event) bool { return v.table.Event(e) }

func (v *logView) confirmClear() {
	v.r.app.ConfirmDanger("Clear log", "Delete every entry of this application's log?", "Clear", v.r.log.clear)
}

func (v *logView) export() {
	const title = "Export log"
	v.r.app.Confirm(title, logWarning, "Export", func() {
		v.r.app.SaveFile(ui.FileDialog{Title: title, Name: "kanidm-admin-log.json",
			Filters: []ui.FileFilter{{Name: "JSON", Exts: []string{"json"}}}}, func(path string, err error) {
			switch {
			case err != nil:
				v.r.app.Alert(title, err.Error())
			case path != "":
				v.write(path)
			}
		})
	})
}

// write saves the log as a JSON array, newest first, off the UI goroutine.
func (v *logView) write(path string) {
	events := v.r.log.newest()
	if events == nil {
		events = []logEvent{}
	}
	go func() {
		data, err := json.MarshalIndent(events, "", "  ")
		if err == nil {
			err = os.WriteFile(path, data, 0o600)
		}
		v.r.app.Post(func() {
			if err != nil {
				v.r.app.Alert("Export log", err.Error())
				return
			}
			v.r.app.Toast("Saved " + filepath.Base(path))
		})
	}()
}

func (v *logView) show(e logEvent) {
	data, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return
	}
	v.r.showText("Application log event", string(data), "json")
}

// codeView is read-only text to select, as a dialog body.
type codeView struct{ code *ui.CodeBlock }

func (v codeView) Draw(c *ui.Canvas, r ui.Rect) { v.code.Draw(c, r) }
func (codeView) Event(ui.Event) bool            { return false }

func (r *Root) showText(title, text, lang string) {
	d := &ui.Dialog{Title: title, Body: codeView{ui.NewCodeBlock(text, lang)}, BodySize: ui.Size{W: 700, H: 420}}
	d.Right = []ui.DialogButton{
		{Label: "Close", Cancel: true},
		{Label: "Copy", Default: true, Keep: true, Do: func() {
			r.app.SetClipboard(text)
			r.app.Toast("Copied")
		}},
	}
	d.Open(r.app)
}

// diagnosticReport describes this installation and its recent failures without
// addresses, accounts or the names of anything.
func (r *Root) diagnosticReport(backend string) string {
	r.mu.Lock()
	ver := r.ver
	r.mu.Unlock()
	if !versionPattern.MatchString(ver) {
		ver = "unknown"
	}
	version := r.Version
	if version == "" {
		version = "unknown"
	}
	_, storage := r.log.state()
	keyring := map[logStorage]string{logOpening: "unknown", logKept: "available",
		logMemory: "unavailable", logNoDir: "not used", logUnsaved: "save failed"}[storage]
	var b strings.Builder
	fmt.Fprintf(&b, "Kanidm Admin %s\nOS: %s/%s\nBackend: %s\nServer version: %s\nKeyring: %s\n\nRecent errors:\n",
		version, runtime.GOOS, runtime.GOARCH, backend, ver, keyring)
	n := 0
	for _, e := range r.log.newest() {
		if e.Outcome == outcomeOK {
			continue
		}
		if n++; n > diagnosticMax {
			break
		}
		fmt.Fprintf(&b, "%s %s %s", e.Time.UTC().Format(time.RFC3339), e.Level, e.Outcome)
		if e.Method != "" {
			fmt.Fprintf(&b, " %s %s", e.Method, pathShape(e.Path))
		}
		fmt.Fprintf(&b, ": %s\n", e.Error)
	}
	if n == 0 {
		b.WriteString("none\n")
	}
	return b.String()
}

func (r *Root) diagnostics() {
	backend := "window"
	if os.Getenv("DEMIGLASS_BACKEND") == "tui" {
		backend = "terminal"
	}
	r.showText("Diagnostic report", r.diagnosticReport(backend), "")
}

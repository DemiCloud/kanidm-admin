package app

import (
	"slices"
	"strconv"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
)

// showHistory lists what can be undone, newest first.
func (r *Root) showHistory() {
	columns := []ui.Column{{Title: "Time", Width: 90}, {Title: "Cluster", Width: 120}, {Title: "Change", Width: 420}}
	m := r.newLocalManager("", columns, func() []item {
		var out []item
		for i, ch := range slices.Backward(r.history) {
			out = append(out, item{strconv.Itoa(i), []string{ch.at.Format(time.TimeOnly), ch.cluster, ch.what}})
		}
		return out
	}, nil, nil)
	m.none = "Nothing to undo"
	d := &ui.Dialog{Title: "Undo history", Body: m, BodySize: ui.Size{W: 660, H: 320}}
	d.Right = []ui.DialogButton{{Label: "Close", Cancel: true}}
	d.Open(r.app)
}

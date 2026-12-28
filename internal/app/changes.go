package app

import (
	"maps"
	"slices"
	"strings"
)

// changeLines is what a save is about to change, one attribute to a line.
func changeLines(k check) []string {
	var lines []string
	for _, n := range slices.Sorted(maps.Keys(k.want)) {
		was, now := k.loaded[n], k.want[n]
		if sameAttr(n, was, now) {
			continue
		}
		if len(was) > 1 || len(now) > 1 {
			var parts []string
			for _, v := range without(now, was) {
				parts = append(parts, "+"+shorten(v))
			}
			for _, v := range without(was, now) {
				parts = append(parts, "-"+shorten(v))
			}
			lines = append(lines, n+": "+strings.Join(parts, ", "))
			continue
		}
		lines = append(lines, n+": "+oneValue(was)+" → "+oneValue(now))
	}
	return lines
}

func oneValue(v []string) string {
	if len(v) == 0 || v[0] == "" {
		return "(none)"
	}
	return shorten(v[0])
}

// shorten keeps a long value from filling the dialog.
func shorten(v string) string {
	const limit = 60
	if r := []rune(v); len(r) > limit {
		return string(r[:limit]) + "…"
	}
	return v
}

// confirmChanges runs save, after showing what it changes if that is asked for.
func (r *Root) confirmChanges(title string, k check, save func()) {
	lines := changeLines(k)
	if !r.prefs.PreviewChanges || len(lines) == 0 {
		save()
		return
	}
	// Posted, so that the confirmation has closed before save opens anything.
	r.app.Confirm(title, strings.Join(lines, "\n"), "Save", func() { r.app.Post(save) })
}

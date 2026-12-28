package app

import (
	"slices"
	"testing"
	"time"

	"github.com/DemiCloud/DemiGlass/ui"
	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func TestCopiedSecretCleared(t *testing.T) {
	ttl := clipboardTTL
	clipboardTTL = 20 * time.Millisecond
	t.Cleanup(func() { clipboardTTL = ttl })
	tests := []struct {
		name  string
		later string // copied after the secret
		want  string
	}{
		{"still there", "", ""},
		{"replaced", "other", "other"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, s, wait := signedInSim(t, "", newUndoFake().ServeHTTP)
			r.copySecret("s3cret")
			if tt.later != "" {
				r.app.SetClipboard(tt.later)
			}
			wait("the end of the timer", func() bool { return r.secret == "" })
			s.Frame()
			if got := r.app.Clipboard(); got != tt.want {
				t.Errorf("clipboard %q, want %q", got, tt.want)
			}
		})
	}
}

func TestChangeLines(t *testing.T) {
	k := check{
		loaded: kanidm.Attrs{"name": {"crew"}, "mail": {"a@example.com"}, "member": {"alice", "bob"}},
		want:   kanidm.Attrs{"name": {"crew"}, "mail": {}, "member": {"bob", "carol"}, "description": {"x"}},
	}
	want := []string{"description: (none) → x", "mail: a@example.com → (none)", "member: +carol, -alice"}
	if got := changeLines(k); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPreviewChanges(t *testing.T) {
	k := check{loaded: kanidm.Attrs{"mail": {"a@example.com"}}, want: kanidm.Attrs{"mail": {"b@example.com"}}}
	tests := []struct {
		name   string
		on     bool
		button string // pressed on the preview
		saved  bool
	}{
		{"off", false, "", true},
		{"confirmed", true, "Save", true},
		{"cancelled", true, "Cancel", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, s, wait := signedInSim(t, "", newUndoFake().ServeHTTP)
			r.prefs.PreviewChanges = tt.on
			saved := false
			r.confirmChanges("Save crew", k, func() { saved = true })
			s.Frame()
			if tt.button != "" {
				if saved {
					t.Fatal("saved before asking")
				}
				if err := s.Invoke(ui.RoleButton, tt.button); err != nil {
					t.Fatal(err)
				}
			}
			if tt.saved {
				wait("the save", func() bool { return saved })
			} else {
				s.Frame()
				s.Frame()
				if saved {
					t.Error("saved after Cancel")
				}
			}
		})
	}
}

func TestHistoryDialog(t *testing.T) {
	r, s, wait := signedInSim(t, "", newUndoFake().ServeHTTP)
	r.history = []*change{{cluster: "test", what: "Rename crew", at: time.Now()}}
	r.showHistory()
	wait("the change", func() bool { return s.Has("Rename crew") })
}

package app

import (
	"testing"

	"github.com/DemiCloud/DemiGlass/ui"
)

type formRoot struct{ f *formView }

func (v formRoot) Draw(c *ui.Canvas, r ui.Rect) { v.f.Draw(c, r) }
func (v formRoot) Event(e ui.Event) bool        { return v.f.Event(e) }

func TestSuggestInput(t *testing.T) {
	for _, tc := range []struct{ name, value, typed, want string }{
		{"keeps the value", "/bin/ksh", "", "/bin/ksh"},
		{"accepts free text", "/bin/bash", "/opt/sh", "/opt/sh"},
		{"empty stays empty", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := suggest("Login shell", tc.value, "/bin/bash", shells)
			s := ui.NewSim(ui.Config{Root: formRoot{&formView{inputs: []*input{in}}}}, 600, 300)
			s.Frame()
			if tc.typed != "" {
				if err := s.ClickText(tc.value); err != nil {
					t.Fatal(err)
				}
				s.Key(ui.KeyA, "ctrl") // a click places the caret; replace it all
				s.Type(tc.typed)
				s.Frame()
			}
			if got := in.val(); got != tc.want {
				t.Errorf("val() = %q, want %q", got, tc.want)
			}
		})
	}
}

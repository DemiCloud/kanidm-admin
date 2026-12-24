package app

import (
	"testing"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func TestIsOn(t *testing.T) {
	for _, tt := range []struct {
		value       string
		unset, want bool
	}{
		{"", false, false},
		{"", true, true},
		{"true", false, true},
		{"false", true, false},
	} {
		e := kanidm.Entry{Attrs: map[string][]string{}}
		if tt.value != "" {
			e.Attrs[kanidm.DomainRecovery] = []string{tt.value}
		}
		if got := isOn(e, kanidm.DomainRecovery, tt.unset); got != tt.want {
			t.Errorf("isOn(%q, unset %v) = %v, want %v", tt.value, tt.unset, got, tt.want)
		}
	}
}

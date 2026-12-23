package main

import (
	"testing"

	"github.com/DemiCloud/kanidm-admin/internal/config"
)

func TestBindToken(t *testing.T) {
	a := config.Cluster{Name: "a", URL: "https://idm.example.com"}
	b := config.Cluster{Name: "b", URL: "https://idm.example.org"}
	tests := []struct {
		name  string
		start *config.Cluster
		calls []config.Cluster
		want  []string
	}{
		{"startup cluster only", &a, []config.Cluster{b, a, b}, []string{"", "t", ""}},
		{"without one, the first connected", nil, []config.Cluster{b, a, b}, []string{"t", "", "t"}},
		{"edited URL", &a, []config.Cluster{{Name: "a", URL: b.URL}}, []string{""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var start config.Cluster
			if tt.start != nil {
				start = *tt.start
			}
			tokenOf := bindToken("t", start, tt.start != nil)
			for i, cl := range tt.calls {
				if got := tokenOf(cl); got != tt.want[i] {
					t.Errorf("call %d (%s): %q, want %q", i, cl.URL, got, tt.want[i])
				}
			}
		})
	}
}

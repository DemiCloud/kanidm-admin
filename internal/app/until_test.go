package app

import (
	"testing"
	"time"
)

func TestUntil(t *testing.T) {
	now := time.Date(2030, time.March, 4, 10, 0, 0, 0, time.Local)
	tests := []struct {
		name string
		left time.Duration
		want string
	}{
		{"same day under an hour", 45 * time.Minute, "10:45 (in 45m)"},
		{"same day over an hour", 2*time.Hour + 5*time.Minute, "12:05 (in 2h 5m)"},
		{"next day", 26 * time.Hour, "2030-03-05 12:00 (in 26h 0m)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := until(now.Add(tt.left), now); got != tt.want {
				t.Errorf("until = %q, want %q", got, tt.want)
			}
		})
	}
}

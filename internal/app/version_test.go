package app

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestUntested(t *testing.T) {
	tests := []struct {
		ver  string
		want bool
	}{
		{"", false},
		{"unknown", false},
		{"1.8.6", false},
		{"1.12.4", false},
		{"1.12.0-dev", false},
		{"1.7.0", true},
		{"1.13.0-dev", true},
		{"2.0.0", true},
	}
	for _, tt := range tests {
		if got := untested(tt.ver); got != tt.want {
			t.Errorf("untested(%q) = %v, want %v", tt.ver, got, tt.want)
		}
	}
}

func TestTestedReleasesMatchMakefile(t *testing.T) {
	data, err := os.ReadFile("../../Makefile")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^VERSIONS \?= (.+)$`).FindSubmatch(data)
	if m == nil {
		t.Fatal("no VERSIONS in the Makefile")
	}
	var minors []string
	for _, v := range strings.Fields(string(m[1])) {
		minors = append(minors, v[:strings.LastIndex(v, ".")])
	}
	slices.Reverse(minors)
	if !slices.Equal(minors, testedReleases) {
		t.Errorf("testedReleases = %v, Makefile has %v", testedReleases, minors)
	}
}

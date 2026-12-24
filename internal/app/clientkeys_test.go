package app

import (
	"slices"
	"testing"
)

func TestParseKey(t *testing.T) {
	for _, c := range []struct {
		in   string
		cols []string // nil when the value is not a key
	}{
		{"0ff5: valid jws_es256 0", []string{"0ff5", "Signing (ES256)", "valid", ""}},
		{"0ff5: revoked new_alg 0", []string{"0ff5", "new_alg", "revoked", ""}},
		{"0ff5: valid", nil},
		{"nonsense", nil},
	} {
		got, ok := parseKey(c.in)
		if ok != (c.cols != nil) || !slices.Equal(got.cols, c.cols) {
			t.Errorf("parseKey(%q) = %q, %v", c.in, got.cols, ok)
		}
	}
}

func TestWholeSeconds(t *testing.T) {
	for in, want := range map[string]bool{"": true, "3600": true, "0": false, "-1": false, "1.5": false, "1h": false} {
		if wholeSeconds(in) != want {
			t.Errorf("wholeSeconds(%q) = %v", in, !want)
		}
	}
}

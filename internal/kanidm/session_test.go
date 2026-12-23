package kanidm

import (
	"encoding/base64"
	"testing"
	"time"
)

func TestParseSessionID(t *testing.T) {
	payload := `{"session_id":"s1","purpose":"readonly"}`
	s, ok := ParseSession("h." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".s")
	if !ok || s.ID != "s1" {
		t.Errorf("ok = %v, id = %q", ok, s.ID)
	}
}

func TestParseSession(t *testing.T) {
	now := time.Unix(1000, 0)
	jws := func(payload string) string {
		return "h." + base64.RawURLEncoding.EncodeToString([]byte(payload)) + ".s"
	}
	tests := []struct {
		name      string
		token     string
		ok, write bool
	}{
		{"read-only", jws(`{"expiry":2000,"purpose":"readonly"}`), true, false},
		{"write", jws(`{"expiry":2000,"purpose":{"readwrite":{"expiry":1500}}}`), true, true},
		{"write lapsed", jws(`{"expiry":2000,"purpose":{"readwrite":{"expiry":900}}}`), true, false},
		{"may re-authenticate", jws(`{"expiry":2000,"purpose":{"readwrite":{"expiry":null}}}`), true, false},
		{"session expired", jws(`{"expiry":900,"purpose":{"readwrite":{"expiry":1500}}}`), true, false},
		{"no purpose", jws(`{"expiry":2000}`), false, false},
		{"not a jws", "opaque", false, false},
		{"bad base64", "a.!!.c", false, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, ok := ParseSession(tc.token)
			if ok != tc.ok || s.CanWrite(now) != tc.write {
				t.Errorf("ok = %v, write = %v; want %v, %v", ok, s.CanWrite(now), tc.ok, tc.write)
			}
		})
	}
}

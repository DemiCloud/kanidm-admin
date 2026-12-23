package app

import (
	"slices"
	"testing"
	"time"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

func entry(attrs map[string][]string) kanidm.Entry { return kanidm.Entry{Attrs: attrs} }

func group(name string, members, of []string) kanidm.Entry {
	return entry(map[string][]string{"name": {name}, "spn": {name + "@x"}, "member": members, "memberof": of})
}

func TestAccessRows(t *testing.T) {
	groups := []kanidm.Entry{
		group("inner", []string{"alice@x"}, []string{"outer@x", "idm_high_privilege@x"}),
		group("outer", []string{"inner@x"}, []string{"idm_high_privilege@x"}),
		group("idm_high_privilege", []string{"outer@x"}, []string{"idm_high_privilege@x"}),
		group("everyone", nil, nil),
	}
	alice := entry(map[string][]string{
		"directmemberof": {"inner@x"},
		"memberof":       {"everyone@x", "inner@x", "outer@x", "idm_high_privilege@x"},
	})
	want := [][3]string{
		{"idm_high_privilege", "through outer", "Yes"},
		{"inner", "direct", "Yes"},
		{"outer", "through inner", "Yes"},
		{"everyone", "automatic", ""},
	}
	if got := accessRows(alice, groups); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestExpiringAccounts(t *testing.T) {
	now := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	account := func(name, expire string) kanidm.Entry {
		return entry(map[string][]string{"name": {name}, "account_expire": {expire}})
	}
	got := expiringAccounts([]kanidm.Entry{
		account("never", ""),
		account("later", "2026-06-01T00:00:00Z"),
		account("long-gone", "2025-01-01T00:00:00Z"),
		account("next-week", "2026-01-17T00:00:00Z"),
		account("yesterday", "2026-01-09T00:00:00Z"),
		account("tomorrow", "2026-01-11T00:00:00+00:00"),
	}, now)
	var names []string
	for _, e := range got {
		names = append(names, e.name)
	}
	if want := []string{"tomorrow", "next-week", "yesterday", "long-gone"}; !slices.Equal(names, want) {
		t.Errorf("got %v, want %v", names, want)
	}
}

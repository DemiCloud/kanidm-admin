package app

import "testing"

func TestCheckCAList(t *testing.T) {
	for _, tt := range []struct{ name, in, want string }{
		{"a list", "{\n \"cas\": {\"k\": {\"ca\": \"x\"}}\n}", `{"cas":{"k":{"ca":"x"}}}`},
		{"empty", `{"cas":{}}`, ""},
		{"something else", `{"a":1}`, ""},
		{"not JSON", `cas`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := checkCAList([]byte(tt.in))
			if got != tt.want || (err == nil) != (tt.want != "") {
				t.Errorf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

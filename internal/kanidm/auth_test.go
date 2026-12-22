package kanidm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

// fakeAuth walks init2 -> begin -> cred and checks the session header.
func fakeAuth(t *testing.T, finalState string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Step map[string]json.RawMessage `json:"step"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		switch {
		case body.Step["init2"] != nil:
			w.Header().Set(sessionHeader, "sess-1")
			_, _ = w.Write([]byte(`{"state":{"choose":["password","passkey"]}}`))
		case r.Header.Get(sessionHeader) != "sess-1":
			http.Error(w, "no session", http.StatusBadRequest)
		case body.Step["begin"] != nil:
			_, _ = w.Write([]byte(`{"state":{"continue":["password",{"passkey":{}}]}}`))
		case body.Step["cred"] != nil:
			_, _ = w.Write([]byte(finalState))
		}
	}))
}

func TestAuthFlow(t *testing.T) {
	tests := []struct {
		name   string
		final  string
		token  string
		denied string
	}{
		{"success", `{"state":{"success":"tok123"}}`, "tok123", ""},
		{"denied", `{"state":{"denied":"bad password"}}`, "", "bad password"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := fakeAuth(t, tc.final)
			defer srv.Close()
			c, err := New(Options{BaseURL: srv.URL, Insecure: true})
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			a, st, err := c.StartAuth(ctx, "alice", false)
			if err != nil || len(st.Choose) != 2 {
				t.Fatalf("start: %v %+v", err, st)
			}
			st, err = a.Begin(ctx, "password")
			if err != nil || len(st.Allowed) != 2 || st.Allowed[1] != "passkey" {
				t.Fatalf("begin: %v %+v", err, st)
			}
			st, err = a.Cred(ctx, "password", "hunter2")
			if err != nil {
				t.Fatal(err)
			}
			if st.Token != tc.token || st.Denied != tc.denied || st.Finished != (tc.token != "") {
				t.Fatalf("final: %+v", st)
			}
		})
	}
}

func TestSelf(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		want    Self
		wantErr bool
	}{
		{"entry", `{"youare":{"attrs":{"spn":["alice@idm.example.com"],"uuid":["u-1"]}}}`,
			Self{SPN: "alice@idm.example.com", UUID: "u-1"}, false},
		{"no uuid", `{"youare":{"attrs":{"spn":["alice@idm.example.com"]}}}`, Self{}, true},
		{"wrong shape", `{"attrs":{"uuid":["u-1"]}}`, Self{}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer tok" {
					http.Error(w, "no", http.StatusUnauthorized)
					return
				}
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c, err := New(Options{BaseURL: srv.URL, Token: "tok", Insecure: true})
			if err != nil {
				t.Fatal(err)
			}
			got, err := c.Self(context.Background())
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if !tc.wantErr && !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestNeedsWrite(t *testing.T) {
	tests := []struct {
		err  error
		want bool
	}{
		{&Error{Status: 403}, true},
		{&Error{Status: 500}, false},
		{context.Canceled, false},
		{nil, false},
	}
	for _, tc := range tests {
		if got := NeedsWrite(tc.err); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("NeedsWrite(%v) = %v", tc.err, got)
		}
	}
}

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/DemiCloud/kanidm-admin/internal/kanidm"
)

// The linked group comes as one reference from 1.12 and as a list before.
func TestApplicationsList(t *testing.T) {
	for _, tt := range []struct {
		name, group string
		want        []string
	}{
		{"one", `{"uuid":"g1","value":"team@idm.example.com"}`, []string{"team@idm.example.com"}},
		{"list", `[{"uuid":"g1","value":"team@idm.example.com"}]`, []string{"team@idm.example.com"}},
		{"none", `null`, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Write([]byte(`{"totalResults":1,"resources":[{"id":"a1","name":"mail","displayname":"Mail","linked_group":` + tt.group + `}]}`))
			}))
			defer srv.Close()
			c, err := kanidm.New(kanidm.Options{BaseURL: srv.URL, Token: "t", Insecure: true})
			if err != nil {
				t.Fatal(err)
			}
			got, err := c.Applications(context.Background())
			if err != nil || len(got) != 1 || got[0].Get("uuid") != "a1" || !slices.Equal(got[0].Attrs[kanidm.LinkedGroup], tt.want) {
				t.Fatalf("%v %v", got, err)
			}
		})
	}
}

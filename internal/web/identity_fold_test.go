package web

import (
	"context"
	"net/http"
	"testing"

	"github.com/toddawhittaker/foreman/cmd/fakeidp/idp"
)

// foldedEmile is "Émile" as a proxy or identity provider might send it:
// in lower case, and decomposed (NFD).
var foldedEmile = []string{"émile", "émile", "ÉMILE"}

// SPEC 12.12: a name equal to an existing user's under NFC and Unicode
// case folding is that user. A trusted proxy that sends "émile" for
// "Émile" signs in as Émile, never as a lookalike and never to an error.
func TestHeaderNameFoldsToTheExistingUser(t *testing.T) {
	for _, name := range foldedEmile {
		hn := headerHarness(t, "headers", "")
		emile, err := hn.store.CreateFirstAdmin(context.Background(), "Émile", "", hn.clock.Now())
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if rec := hn.get(PathWorlds, asUser(name)...); rec.Code != http.StatusOK {
				t.Fatalf("%q: header sign-in: %d", name, rec.Code)
			}
		}
		users, err := hn.store.ListUsers(context.Background())
		if err != nil || len(users) != 1 || users[0].ID != emile.ID {
			t.Errorf("%q: users %+v err %v, want only Émile", name, users, err)
		}
	}
}

// SPEC 12.7, 12.12: an identity provider's "émile" links the header user
// "Émile" on the first sign-in, as an exact match would.
func TestOIDCNameFoldsToTheHeaderUser(t *testing.T) {
	for _, name := range foldedEmile {
		o := newOIDCHarness(t, "oidc", nil)
		emile, err := o.store.CreateFirstAdmin(context.Background(), "Émile", "", o.clock.Now())
		if err != nil {
			t.Fatal(err)
		}
		c := idp.DefaultClaims()
		c.Username = name
		o.idp.SetNext(c)
		o.wantRedirect(o.signIn(""), PathServer)
		linked, found, err := o.store.UserByOIDC(context.Background(), o.idp.URL, c.Subject)
		if err != nil || !found || linked.ID != emile.ID {
			t.Errorf("%q: linked %+v found %v err %v, want Émile %d", name, linked, found, err, emile.ID)
		}
	}
}

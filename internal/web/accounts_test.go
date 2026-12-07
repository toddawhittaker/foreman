package web

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"

	"github.com/toddawhittaker/foreman/internal/auth"
)

func signInForm(user, pw string) url.Values {
	return url.Values{"username": {user}, "password": {pw}}
}

func TestEmptyDatabaseSendsVisitorsToSetup(t *testing.T) {
	hn := newHarness(t, nil)
	hn.wantRedirect(hn.get(PathWorlds), PathSetup)
}

func TestSetupCreatesAdminAndSignsIn(t *testing.T) {
	hn := newHarness(t, nil)
	if rec := hn.get(PathSetup); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Use at least 12 characters") {
		t.Fatalf("setup form: %d", rec.Code)
	}
	rec := hn.post(PathSetup, url.Values{"username": {"  alice "}, "password": {testPassword}, "confirm": {testPassword}})
	hn.wantRedirect(rec, PathServer)
	c := sessionCookie(rec)
	if c == nil || c.Value == "" {
		t.Fatal("setup set no session cookie")
	}
	u, ok, err := hn.store.UserByUsername(context.Background(), "alice")
	if err != nil || !ok || u.Role != "admin" || u.PasswordHash == "" || strings.Contains(u.PasswordHash, testPassword) {
		t.Fatalf("stored user: %+v ok=%v err=%v", u, ok, err)
	}
	home := hn.get(PathWorlds, withCookie(c))
	if home.Code != http.StatusOK || !strings.Contains(home.Body.String(), "alice") {
		t.Fatalf("home after setup: %d", home.Code)
	}
}

func TestSetupRefusesBadInput(t *testing.T) {
	cases := []struct {
		name string
		form url.Values
		want string
	}{
		{"no username", url.Values{"password": {testPassword}, "confirm": {testPassword}}, "Enter a username"},
		{"blank username", url.Values{"username": {"   "}, "password": {testPassword}, "confirm": {testPassword}}, "Enter a username"},
		{"long username", url.Values{"username": {strings.Repeat("a", 65)}, "password": {testPassword}, "confirm": {testPassword}}, "at most 64"},
		{"control character", url.Values{"username": {"al\x07ice"}, "password": {testPassword}, "confirm": {testPassword}}, "control characters"},
		{"no password", url.Values{"username": {"alice"}}, "Enter a password"},
		{"short password", url.Values{"username": {"alice"}, "password": {"short"}, "confirm": {"short"}}, "Use at least 12 characters"},
		{"huge password", url.Values{"username": {"alice"}, "password": {strings.Repeat("p", 2000)}, "confirm": {strings.Repeat("p", 2000)}}, "at most 1,024 bytes"}, // CLDR grouping (SPEC 22.4)
		{"no confirm", url.Values{"username": {"alice"}, "password": {testPassword}}, "Enter the password again"},
		{"mismatch", url.Values{"username": {"alice"}, "password": {testPassword}, "confirm": {testPassword + "x"}}, "same password in both fields"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hn := newHarness(t, nil)
			rec := hn.post(PathSetup, c.form)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), c.want) {
				t.Fatalf("got %d, want 400 containing %q", rec.Code, c.want)
			}
			if pw := c.form.Get("password"); pw != "" && strings.Contains(rec.Body.String(), pw) {
				t.Error("the page echoes the password")
			}
			if has, _ := hn.store.HasUsers(context.Background()); has {
				t.Error("a rejected setup created a user")
			}
		})
	}
}

func TestSecondSetupIsRefused(t *testing.T) {
	hn := newHarness(t, nil)
	hn.addUser("alice", testPassword)
	hn.wantRedirect(hn.get(PathSetup), PathSignIn)
	rec := hn.post(PathSetup, url.Values{"username": {"bob"}, "password": {testPassword}, "confirm": {testPassword}})
	hn.wantRedirect(rec, PathSignIn)
	if sessionCookie(rec) != nil {
		t.Error("a refused setup started a session")
	}
	if _, ok, _ := hn.store.UserByUsername(context.Background(), "bob"); ok {
		t.Error("a second setup created a user")
	}
}

func TestNoSetupOrSignInWithoutLocalMethod(t *testing.T) {
	hn := newHarness(t, map[string]string{
		"FOREMAN_AUTH_METHODS": "headers", "FOREMAN_AUTH_USER_HEADER": "X-User", "FOREMAN_TRUSTED_PROXIES": "10.0.0.0/8",
		"FOREMAN_AUTH_GROUPS_HEADER": "X-Groups", "FOREMAN_AUTH_REQUIRED_GROUP": "foreman",
	})
	for _, p := range []string{PathSetup, PathSignIn} {
		if rec := hn.get(p); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: got %d, want 404", p, rec.Code)
		}
		if rec := hn.post(p, signInForm("alice", testPassword)); rec.Code != http.StatusNotFound {
			t.Errorf("POST %s: got %d, want 404", p, rec.Code)
		}
	}
}

func TestSignInSucceeds(t *testing.T) {
	hn := newHarness(t, nil)
	hn.addUser("Alice", testPassword)
	if rec := hn.get(PathSignIn); rec.Code != http.StatusOK {
		t.Fatalf("sign-in form: %d", rec.Code)
	}
	rec := hn.post(PathSignIn, signInForm(" alice ", testPassword))
	hn.wantRedirect(rec, PathServer)
	c := sessionCookie(rec)
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie: %+v", c)
	}
	if home := hn.get(PathWorlds, withCookie(c)); home.Code != http.StatusOK {
		t.Fatalf("home: %d", home.Code)
	}
}

func TestSignInFailuresLookAlike(t *testing.T) {
	hn := newHarness(t, nil)
	hn.addUser("alice", testPassword)
	// A header-style user has no password.
	if _, err := hn.store.CreateUser(context.Background(), "bob", "", hn.clock.Now()); err != nil {
		t.Fatal(err)
	}
	attempts := map[string]url.Values{
		"wrong password":   signInForm("alice", "not the password"),
		"unknown user":     signInForm("nobody", "not the password"),
		"header-only user": signInForm("bob", "anything at all"),
	}
	var bodies []string
	for name, form := range attempts {
		rec := hn.post(PathSignIn, form)
		if rec.Code != http.StatusUnauthorized || sessionCookie(rec) != nil {
			t.Fatalf("%s: got %d, cookie %v", name, rec.Code, sessionCookie(rec))
		}
		body := rec.Body.String()
		if !strings.Contains(body, "The username or password is not right") {
			t.Errorf("%s: no combined error message", name)
		}
		// The refilled username is the only difference between the pages.
		bodies = append(bodies, strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(body, "alice", "X"), "nobody", "X"), "bob", "X"))
	}
	for _, b := range bodies[1:] {
		if b != bodies[0] {
			t.Error("failure pages differ, so they reveal which part was wrong")
		}
	}
}

func TestSignInNeedsBothFields(t *testing.T) {
	hn := newHarness(t, nil)
	if rec := hn.post(PathSignIn, signInForm("", "")); rec.Code != http.StatusBadRequest ||
		!strings.Contains(rec.Body.String(), "Enter your username") || !strings.Contains(rec.Body.String(), "Enter your password") {
		t.Fatalf("got %d", rec.Code)
	}
}

func TestSignInRateLimitReturns429(t *testing.T) {
	hn := newHarness(t, nil)
	hn.addUser("alice", testPassword)
	for i := 0; i < auth.LimitPerUsername; i++ {
		if rec := hn.post(PathSignIn, signInForm("alice", "wrong password")); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, rec.Code)
		}
	}
	rec := hn.post(PathSignIn, signInForm("alice", testPassword))
	if rec.Code != http.StatusTooManyRequests || sessionCookie(rec) != nil {
		t.Fatalf("got %d, want 429 even with the right password", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Too many failed sign-ins") || rec.Header().Get("Retry-After") == "" {
		t.Error("no wait message or Retry-After")
	}
	if strings.Contains(hn.logs.String(), `"username"`) {
		t.Error("a failed or refused sign-in logged the username")
	}
	hn.clock.Advance(auth.LimitWindow + time.Minute)
	hn.wantRedirect(hn.post(PathSignIn, signInForm("alice", testPassword)), PathServer)
}

// SPEC 12.4: a burst of parallel guesses cannot check more passwords than
// the per-username limit allows. A 401 is the only answer that means a
// password was checked.
func TestSignInParallelBurstStaysWithinLimit(t *testing.T) {
	hn := newHarness(t, nil)
	hn.addUser("alice", testPassword)
	const n = 50
	recs := make([]*httptest.ResponseRecorder, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			recs[i] = hn.post(PathSignIn, signInForm("alice", "wrong password"),
				withPeer(fmt.Sprintf("192.0.2.%d:1234", i+1)))
		})
	}
	wg.Wait()
	checked := 0
	for i, rec := range recs {
		switch rec.Code {
		case http.StatusUnauthorized:
			checked++
		case http.StatusTooManyRequests:
		case http.StatusServiceUnavailable:
			if rec.Header().Get("Retry-After") != "1" || !strings.Contains(rec.Body.String(), "Foreman is busy") {
				t.Errorf("request %d: busy answer lacks Retry-After 1 or the busy message", i)
			}
		default:
			t.Errorf("request %d: unexpected status %d", i, rec.Code)
		}
	}
	if checked > auth.LimitPerUsername {
		t.Fatalf("%d passwords were checked, limit is %d", checked, auth.LimitPerUsername)
	}
}

func TestSignOutEndsSession(t *testing.T) {
	hn := newHarness(t, nil)
	hn.addUser("alice", testPassword)
	c := sessionCookie(hn.post(PathSignIn, signInForm("alice", testPassword)))
	rec := hn.post(PathSignOut, nil, withCookie(c))
	hn.wantRedirect(rec, PathSignedOut)
	if cleared := sessionCookie(rec); cleared == nil || cleared.MaxAge >= 0 {
		t.Errorf("cookie not cleared: %+v", cleared)
	}
	// The old cookie is dead on the server side too.
	hn.wantRedirect(hn.get(PathWorlds, withCookie(c)), signInAfter(PathWorlds))
	// Signing out with no session is harmless.
	hn.wantRedirect(hn.post(PathSignOut, nil), PathSignedOut)
}

func TestIdleSessionExpires(t *testing.T) {
	hn := newHarness(t, nil)
	hn.addUser("alice", testPassword)
	c := sessionCookie(hn.post(PathSignIn, signInForm("alice", testPassword)))

	hn.clock.Advance(6 * 24 * time.Hour)
	if rec := hn.get(PathWorlds, withCookie(c)); rec.Code != http.StatusOK {
		t.Fatalf("after 6 days idle: %d", rec.Code)
	}
	// That request refreshed the session, so another 6 days is still fine.
	hn.clock.Advance(6 * 24 * time.Hour)
	if rec := hn.get(PathWorlds, withCookie(c)); rec.Code != http.StatusOK {
		t.Fatalf("activity did not extend the session: %d", rec.Code)
	}
	hn.clock.Advance(7*24*time.Hour + time.Minute)
	hn.wantRedirect(hn.get(PathWorlds, withCookie(c)), signInAfter(PathWorlds))
}

func TestSignInRehashesOldHash(t *testing.T) {
	hn := newHarness(t, nil)
	salt := []byte("0123456789abcdef")
	key := argon2.IDKey([]byte(testPassword), salt, 1, 8, 1, 32)
	b64 := base64.RawStdEncoding
	weak := fmt.Sprintf("$argon2id$v=%d$m=8,t=1,p=1$%s$%s", argon2.Version, b64.EncodeToString(salt), b64.EncodeToString(key))
	u, err := hn.store.CreateUser(context.Background(), "alice", weak, hn.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	hn.wantRedirect(hn.post(PathSignIn, signInForm("alice", testPassword)), PathServer)
	got, _, _ := hn.store.UserByID(context.Background(), u.ID)
	if got.PasswordHash == weak {
		t.Fatal("the weak hash was not replaced")
	}
	if ok, again, err := auth.Verify(testPassword, got.PasswordHash); !ok || again || err != nil {
		t.Fatalf("new hash: ok=%v needsRehash=%v err=%v", ok, again, err)
	}
}

func TestSecureFlagFollowsPublicURL(t *testing.T) {
	for _, c := range []struct {
		publicURL string
		secure    bool
	}{
		{"https://foreman.example.com", true},
		{"http://foreman.example.com", false},
		{"", false},
	} {
		env := map[string]string{}
		if c.publicURL != "" {
			env["FOREMAN_PUBLIC_URL"] = c.publicURL
		}
		hn := newHarness(t, env)
		hn.addUser("alice", testPassword)
		cookie := sessionCookie(hn.post(PathSignIn, signInForm("alice", testPassword)))
		if cookie == nil || cookie.Secure != c.secure {
			t.Errorf("public URL %q: cookie %+v, want Secure=%v", c.publicURL, cookie, c.secure)
		}
	}
}

func TestCrossOriginPostsAreRefused(t *testing.T) {
	hn := newHarness(t, nil)
	hn.addUser("alice", testPassword)
	cross := withHeader("Sec-Fetch-Site", "cross-site")

	rec := hn.post(PathSignIn, signInForm("alice", testPassword), cross)
	if rec.Code != http.StatusForbidden || sessionCookie(rec) != nil {
		t.Fatalf("cross-site sign-in: %d", rec.Code)
	}
	c := sessionCookie(hn.post(PathSignIn, signInForm("alice", testPassword)))
	if rec := hn.post(PathSignOut, nil, withCookie(c), cross); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site sign-out: %d", rec.Code)
	}
	if rec := hn.get(PathWorlds, withCookie(c)); rec.Code != http.StatusOK {
		t.Error("the refused sign-out still ended the session")
	}
	// A foreign Origin is refused too, and the same-origin form works.
	r := withHeader("Origin", "https://evil.example")
	if rec := hn.post(PathSignIn, signInForm("alice", testPassword), r); rec.Code != http.StatusForbidden {
		t.Fatalf("foreign origin: %d", rec.Code)
	}
	same := withHeader("Sec-Fetch-Site", "same-origin")
	hn.wantRedirect(hn.post(PathSignIn, signInForm("alice", testPassword), same), PathServer)
}

// SPEC 12.3: with FOREMAN_PUBLIC_URL set, setup is accepted only from a
// page at the public URL's host, a literal IP address or localhost, so a
// page that rebinds its own name to Foreman's address cannot create the
// first admin. The browser's Origin carries the page's own name, and a
// proxy does not rewrite it, so the check reads Origin and never Host.
func TestSetupChecksOriginWhenPublicURLIsSet(t *testing.T) {
	form := url.Values{"username": {"alice"}, "password": {testPassword}, "confirm": {testPassword}}
	const pub = "https://foreman.example.org"
	cases := []struct {
		name, public, host, origin, fetchSite string
		ok                                    bool
	}{
		{"public origin, Host rewritten to the backend", pub, "foreman:8080", "https://foreman.example.org", "same-origin", true},
		{"public origin on the public Host", pub, "foreman.example.org", "https://foreman.example.org", "same-origin", true},
		{"public origin in capitals", pub, "foreman:8080", "https://Foreman.Example.ORG", "same-origin", true},
		{"public origin with a trailing dot", pub, "foreman:8080", "https://foreman.example.org.", "same-origin", true},
		{"public URL with a trailing dot", "https://foreman.example.org.", "foreman:8080", "https://foreman.example.org", "same-origin", true},
		{"public origin on another port", pub, "foreman:8080", "https://foreman.example.org:8443", "same-origin", true},
		{"IPv4 origin", pub, "192.168.1.20:8080", "http://192.168.1.20:8080", "same-origin", true},
		{"IPv6 origin", pub, "[2001:db8::20]:8080", "http://[2001:db8::20]:8080", "same-origin", true},
		{"localhost origin", pub, "localhost:8080", "http://localhost:8080", "same-origin", true},
		{"no Origin and no fetch metadata", pub, "foreman:8080", "", "", true},
		{"rebound name", pub, "attacker.example", "http://attacker.example", "same-origin", false},
		{"rebound name, Host rewritten to an IP", pub, "10.0.0.5:8080", "http://attacker.example:8080", "same-origin", false},
		{"rebound name, Host rewritten to the backend", pub, "foreman:8080", "http://attacker.example", "same-origin", false},
		{"public host as a prefix of the origin", pub, "foreman:8080", "https://foreman.example.org.attacker.example", "same-origin", false},
		{"null origin", pub, "foreman:8080", "null", "same-origin", false},
		{"origin with no host", pub, "foreman:8080", "https://", "same-origin", false},
		{"no Origin but fetch metadata", pub, "foreman:8080", "", "same-origin", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hn := newHarness(t, map[string]string{"FOREMAN_PUBLIC_URL": c.public})
			rec := hn.post(PathSetup, form, func(r *http.Request) {
				r.Host = c.host
				if c.origin != "" {
					r.Header.Set("Origin", c.origin)
				}
				if c.fetchSite != "" {
					r.Header.Set("Sec-Fetch-Site", c.fetchSite)
				}
			})
			has, _ := hn.store.HasUsers(context.Background())
			if c.ok {
				if rec.Code != http.StatusSeeOther || !has {
					t.Fatalf("got %d, users=%v; want the admin created", rec.Code, has)
				}
				return
			}
			if rec.Code != http.StatusForbidden || has || sessionCookie(rec) != nil {
				t.Fatalf("got %d, users=%v; want 403 and no user", rec.Code, has)
			}
			if !strings.Contains(rec.Body.String(), "FOREMAN_PUBLIC_URL") {
				t.Errorf("the refusal does not say why: %s", rec.Body.String())
			}
		})
	}
}

// SPEC 12.3: setup's hash shares the sign-in's slots, so while every slot
// is taken a setup post is told to retry and creates no account.
func TestSetupBusyWhileHashSlotsAreTaken(t *testing.T) {
	hn := newHarness(t, nil)
	form := url.Values{"username": {"alice"}, "password": {testPassword}, "confirm": {testPassword}}
	release := auth.HoldAllHashSlots()
	rec := hn.post(PathSetup, form)
	release()
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("got %d, Retry-After %q; want 503 with Retry-After", rec.Code, rec.Header().Get("Retry-After"))
	}
	if has, _ := hn.store.HasUsers(context.Background()); has {
		t.Fatal("a busy setup created the admin")
	}
	hn.wantRedirect(hn.post(PathSetup, form), PathServer)
}

// Without FOREMAN_PUBLIC_URL Foreman cannot know its own name, so setup
// takes any host.
func TestSetupTakesAnyHostWithoutPublicURL(t *testing.T) {
	hn := newHarness(t, nil)
	form := url.Values{"username": {"alice"}, "password": {testPassword}, "confirm": {testPassword}}
	rec := hn.post(PathSetup, form, func(r *http.Request) { r.Host = "foreman.lan:8080" })
	hn.wantRedirect(rec, PathServer)
}

// SPEC 14.14: an unusable stored hash is logged with the user id, never
// the username.
func TestUnusableHashLogsUserIDNotName(t *testing.T) {
	hn := newHarness(t, nil)
	u, err := hn.store.CreateUser(context.Background(), "alice", "not-a-hash", hn.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if rec := hn.post(PathSignIn, signInForm("alice", testPassword)); rec.Code != http.StatusUnauthorized {
		t.Fatalf("got %d, want 401", rec.Code)
	}
	logs := hn.logs.String()
	if !strings.Contains(logs, "stored password hash is unusable") || !strings.Contains(logs, fmt.Sprintf(`"user_id":%d`, u.ID)) {
		t.Errorf("no unusable-hash line with the user id: %s", logs)
	}
	if strings.Contains(logs, `"username"`) || strings.Contains(logs, "alice") {
		t.Errorf("the log names the user: %s", logs)
	}
}

// SPEC 12.4, 12.12: the sign-in form takes a name in NFC or NFD alike. A
// decomposed "Émile" signs in, and failures under either spelling count
// against the one name.
func TestSignInNameIsNormalised(t *testing.T) {
	hn := newHarness(t, nil)
	hn.addUser("Émile", testPassword)
	spellings := []string{"Émile", "Émile"}
	for i := 0; i < auth.LimitPerUsername; i++ {
		if rec := hn.post(PathSignIn, signInForm(spellings[i%2], "wrong password")); rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: %d", i, rec.Code)
		}
	}
	for _, name := range spellings {
		if rec := hn.post(PathSignIn, signInForm(name, testPassword)); rec.Code != http.StatusTooManyRequests {
			t.Errorf("%q after %d failures across spellings: %d, want 429", name, auth.LimitPerUsername, rec.Code)
		}
	}
	hn.clock.Advance(auth.LimitWindow + time.Minute)
	hn.wantRedirect(hn.post(PathSignIn, signInForm("Émile", testPassword)), PathServer)
}

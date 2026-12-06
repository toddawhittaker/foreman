package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/cmd/fakeidp/idp"
	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/store"
)

func userPath(u store.User, action string) string { return userActionPath(u.ID, action) }

// SPEC 12.12, 12.9: an admin renames a user; a name another user has, in
// any case, is refused; the audit entry names the old and new names.
func TestUserRename(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	bob := hn.addUser("bob", testPassword)
	hn.addUser("carol", testPassword)

	if body := hn.get(userPath(bob, "rename"), withCookie(c)).Body.String(); !strings.Contains(body, `value="bob"`) {
		t.Error("the form does not hold the current name")
	}
	for _, name := range []string{"carol", "CAROL", "Alice", "  "} {
		rec := hn.post(userPath(bob, "rename"), url.Values{"username": {name}}, withCookie(c))
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `id="rename-name-error"`) {
			t.Errorf("rename to %q: %d", name, rec.Code)
		}
	}
	// The same name again changes nothing: back to the list, no error, no
	// audit entry.
	hn.wantRedirect(hn.post(userPath(bob, "rename"), url.Values{"username": {"bob"}}, withCookie(c)), usersPath())
	if n := len(hn.audits(AuditUserRename)); n != 0 {
		t.Errorf("a rename to the same name was audited %d times", n)
	}
	hn.wantRedirect(hn.post(userPath(bob, "rename"), url.Values{"username": {" Robert "}}, withCookie(c)), usersPath()+"?done=renamed")
	if u, _, _ := hn.store.UserByID(context.Background(), bob.ID); u.Username != "Robert" {
		t.Errorf("name %q", u.Username)
	}
	if got := strings.Join(hn.audits(AuditUserRename), "|"); got != "alice  from bob to Robert" {
		t.Errorf("audit %q", got)
	}
	// The renamed user signs in with the new name and the same password.
	if sessionCookie(hn.post(PathSignIn, signInForm("robert", testPassword))) == nil {
		t.Error("the new name does not sign in")
	}
	if !strings.Contains(hn.get(usersPath()+"?done=renamed", withCookie(c)).Body.String(), "The user was renamed.") {
		t.Error("no done message")
	}
}

// SPEC 12.12: names are unique under Unicode case folding, and a new name
// is kept in NFC whichever form the browser sent.
func TestUserRenameUnicodeFolding(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	bob := hn.addUser("bob", testPassword)
	hn.addUser("Émile", testPassword)
	for _, name := range []string{"émile", "e\u0301mile"} {
		if rec := hn.post(userPath(bob, "rename"), url.Values{"username": {name}}, withCookie(c)); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("rename to %q: %d", name, rec.Code)
		}
	}
	hn.wantRedirect(hn.post(userPath(bob, "rename"), url.Values{"username": {"Zo\u0065\u0308"}}, withCookie(c)), usersPath()+"?done=renamed")
	if u, _, _ := hn.store.UserByID(context.Background(), bob.ID); u.Username != "Zo\u00eb" {
		t.Errorf("name %q, want the NFC form", u.Username)
	}
}

// SPEC 12.12: a proxy user's name is how the proxy finds them, so it is not
// renamed here; you may rename yourself.
func TestUserRenameProxyRefusedSelfAllowed(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	proxy, _ := hn.store.CreateUser(context.Background(), "pat", "", hn.clock.Now())
	if rec := hn.post(userPath(proxy, "rename"), url.Values{"username": {"patricia"}}, withCookie(c)); rec.Code != http.StatusForbidden {
		t.Errorf("proxy rename: %d", rec.Code)
	}
	if strings.Contains(hn.get(usersPath(), withCookie(c)).Body.String(), userPath(proxy, "rename")) {
		t.Error("the list offers to rename a proxy user")
	}
	alice, _, _ := hn.store.UserByUsername(context.Background(), "alice")
	hn.wantRedirect(hn.post(userPath(alice, "rename"), url.Values{"username": {"alicia"}}, withCookie(c)), usersPath()+"?done=renamed")
	if rec := hn.get(usersPath(), withCookie(c)); rec.Code != http.StatusOK {
		t.Errorf("the renamed admin's session: %d", rec.Code)
	}
}

var shownPassword = regexp.MustCompile(`<textarea id="reset-password"[^>]*>([^<]+)</textarea>`)

// SPEC 12.12: a reset makes a random password that signs in, shows it once
// in the answer to the POST only, sent with no-store, and ends the user's
// sessions. It is never logged, never in the audit log, never stored in
// plain text, and the list and confirm pages never show it.
func TestPasswordResetShownOnce(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	bob := hn.addUser("bob", testPassword)
	bobCookie := hn.signInAgain("bob")

	ask := hn.get(userPath(bob, "password-reset"), withCookie(c))
	if ask.Code != http.StatusOK || !strings.Contains(ask.Body.String(), `id="act-user-reset"`) {
		t.Fatalf("ask: %d", ask.Code)
	}
	rec := hn.post(userPath(bob, "password-reset"), url.Values{}, withCookie(c))
	m := shownPassword.FindStringSubmatch(rec.Body.String())
	if rec.Code != http.StatusOK || m == nil {
		t.Fatalf("reset: %d, password shown: %v", rec.Code, m != nil)
	}
	password := m[1]
	if err := auth.CheckPassword(password); err != nil {
		t.Errorf("the password is too weak: %v", err)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control %q", got)
	}
	if !strings.Contains(rec.Body.String(), "will not show it again") {
		t.Error("no note that it is shown once")
	}

	if rec := hn.get(usersPath(), withCookie(bobCookie)); rec.Code != http.StatusSeeOther {
		t.Errorf("bob's session after the reset: %d", rec.Code)
	}
	if sessionCookie(hn.post(PathSignIn, signInForm("bob", testPassword))) != nil {
		t.Error("the old password still signs in")
	}
	if sessionCookie(hn.post(PathSignIn, signInForm("bob", password))) == nil {
		t.Error("the new password does not sign in")
	}

	if strings.Contains(hn.logs.String(), password) {
		t.Error("the log holds the password")
	}
	hash := hn.passwordHash("bob")
	if hash == password || !strings.HasPrefix(hash, "$argon2id$") {
		t.Errorf("the stored password is not a hash")
	}
	if got := strings.Join(hn.audits(AuditPasswordReset), "|"); got != "alice  bob" {
		t.Errorf("audit %q", got)
	}
	for _, path := range []string{usersPath(), userPath(bob, "password-reset")} {
		if strings.Contains(hn.get(path, withCookie(c)).Body.String(), password) {
			t.Errorf("%s shows the password again", path)
		}
	}
}

// SPEC 12.12: nobody resets their own password here, and a proxy or single
// sign-on user never gets a password.
func TestPasswordResetRefusals(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	ctx := context.Background()
	alice, _, _ := hn.store.UserByUsername(ctx, "alice")
	proxy, _ := hn.store.CreateUser(ctx, "pat", "", hn.clock.Now())
	oidc, _ := hn.store.CreateOIDCUser(ctx, "carol", "https://id.example.com/", "s", hn.clock.Now())
	before := hn.passwordHash("alice")
	for _, u := range []store.User{alice, proxy, oidc} {
		if rec := hn.get(userPath(u, "password-reset"), withCookie(c)); rec.Code != http.StatusForbidden {
			t.Errorf("%s ask: %d", u.Username, rec.Code)
		}
		if rec := hn.post(userPath(u, "password-reset"), url.Values{}, withCookie(c)); rec.Code != http.StatusForbidden {
			t.Errorf("%s reset: %d", u.Username, rec.Code)
		}
	}
	if hn.passwordHash("alice") != before || hn.passwordHash("pat") != "" || hn.passwordHash("carol") != "" {
		t.Error("a refused reset changed a password")
	}
	if len(hn.audits(AuditPasswordReset)) != 0 {
		t.Error("a refused reset was audited")
	}
}

// SPEC 12.12: a block ends the user's sessions at once, refuses their
// password sign-in and their API tokens on MCP and the REST API; an
// unblock lets them sign in again and their tokens work, while the ended
// sessions stay ended. Both are audited.
func TestUserBlockAndUnblock(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	apiOnFor(t, hn)
	bob := hn.addUser("bob", testPassword)
	bobCookie := hn.signInAgain("bob")
	secret, _ := apiToken(t, hn, bob, "Claude", auth.ScopeRead)

	if body := hn.get(userPath(bob, "block"), withCookie(c)).Body.String(); !strings.Contains(body, `id="act-user-block"`) {
		t.Fatal("no block confirm page")
	}
	hn.wantRedirect(hn.post(userPath(bob, "block"), url.Values{}, withCookie(c)), usersPath()+"?done=blocked")

	if rec := hn.get(usersPath(), withCookie(bobCookie)); rec.Code != http.StatusSeeOther {
		t.Errorf("bob's session after the block: %d", rec.Code)
	}
	rec := hn.post(PathSignIn, signInForm("bob", testPassword))
	if sessionCookie(rec) != nil || rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "This account is blocked") {
		t.Errorf("blocked sign-in: %d", rec.Code)
	}
	if rec := mcpReq(hn, peerUntrusted, bearer(secret)); rec.Code != http.StatusUnauthorized {
		t.Errorf("MCP with a blocked owner's token: %d", rec.Code)
	}
	if rec := apiReq(hn, http.MethodGet, PathAPITools, "", bearer(secret)); rec.Code != http.StatusUnauthorized {
		t.Errorf("REST API with a blocked owner's token: %d", rec.Code)
	}
	list := hn.get(usersPath(), withCookie(c)).Body.String()
	if !strings.Contains(list, `id="user-blocked-`) || !strings.Contains(list, userPath(bob, "unblock")) {
		t.Error("the list does not show bob blocked with an unblock button")
	}

	hn.wantRedirect(hn.post(userPath(bob, "unblock"), url.Values{}, withCookie(c)), usersPath()+"?done=unblocked")
	if rec := hn.get(usersPath(), withCookie(bobCookie)); rec.Code != http.StatusSeeOther {
		t.Errorf("the ended session came back: %d", rec.Code)
	}
	if sessionCookie(hn.post(PathSignIn, signInForm("bob", testPassword))) == nil {
		t.Error("bob cannot sign in after the unblock")
	}
	if rec := mcpReq(hn, peerUntrusted, bearer(secret)); rec.Code != http.StatusOK {
		t.Errorf("MCP after the unblock: %d", rec.Code)
	}
	if got := strings.Join(append(hn.audits(AuditUserBlock), hn.audits(AuditUserUnblock)...), "|"); got != "alice  bob|alice  bob" {
		t.Errorf("audit %q", got)
	}
}

// SPEC 12.12: an admin cannot block themselves, so Foreman always keeps an
// unblocked admin.
func TestUserBlockSelfRefused(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	alice, _, _ := hn.store.UserByUsername(context.Background(), "alice")
	if rec := hn.get(userPath(alice, "block"), withCookie(c)); rec.Code != http.StatusForbidden {
		t.Errorf("ask: %d", rec.Code)
	}
	if rec := hn.post(userPath(alice, "block"), url.Values{}, withCookie(c)); rec.Code != http.StatusForbidden {
		t.Errorf("block: %d", rec.Code)
	}
	if u, _, _ := hn.store.UserByID(context.Background(), alice.ID); u.Blocked {
		t.Fatal("alice blocked herself")
	}
	if strings.Contains(hn.get(usersPath(), withCookie(c)).Body.String(), userPath(alice, "block")) {
		t.Error("the list offers to block yourself")
	}
	if len(hn.audits(AuditUserBlock)) != 0 {
		t.Error("a refused block was audited")
	}
}

// SPEC 12.12: unblocking yourself does nothing and says nothing, since a
// blocked user cannot be signed in.
func TestUserUnblockSelfDoesNothing(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	alice, _, _ := hn.store.UserByUsername(context.Background(), "alice")
	hn.wantRedirect(hn.post(userPath(alice, "unblock"), url.Values{}, withCookie(c)), usersPath()+"?done=unblocked")
	if len(hn.audits(AuditUserUnblock)) != 0 {
		t.Error("an unblock that changed nothing was audited")
	}
}

// SPEC 12.12: a user the trusted proxy names is refused while blocked.
func TestBlockedProxyUserRefused(t *testing.T) {
	hn := headerHarness(t, "headers", "")
	if rec := hn.get(usersPath(), asUser("alice")...); rec.Code != http.StatusOK {
		t.Fatalf("alice: %d", rec.Code)
	}
	if rec := hn.get(usersPath(), asUser("bob")...); rec.Code != http.StatusOK {
		t.Fatalf("bob: %d", rec.Code)
	}
	bob, _, _ := hn.store.UserByUsername(context.Background(), "bob")
	hn.wantRedirect(hn.post(userPath(bob, "block"), url.Values{}, asUser("alice")...), usersPath()+"?done=blocked")
	if rec := hn.get(usersPath(), asUser("bob")...); rec.Code != http.StatusForbidden {
		t.Errorf("blocked bob through the proxy: %d", rec.Code)
	}
	if hn.userCount() != 2 {
		t.Error("the blocked proxy user was made again")
	}
	hn.wantRedirect(hn.post(userPath(bob, "unblock"), url.Values{}, asUser("alice")...), usersPath()+"?done=unblocked")
	if rec := hn.get(usersPath(), asUser("bob")...); rec.Code != http.StatusOK {
		t.Errorf("bob after the unblock: %d", rec.Code)
	}
}

// SPEC 12.12: a single sign-on user is refused while blocked, even when the
// identity provider vouches for them.
func TestBlockedOIDCUserRefused(t *testing.T) {
	o := newOIDCHarness(t, "local,oidc", nil)
	o.addUser("admin", testPassword)
	c := o.signInAgain("admin")
	first := sessionCookie(o.signIn(""))
	if first == nil {
		t.Fatal("no session")
	}
	u, _, _ := o.store.UserByUsername(context.Background(), idp.Username)
	o.wantRedirect(o.post(userPath(u, "block"), url.Values{}, withCookie(c)), usersPath()+"?done=blocked")
	if rec := o.get(usersPath(), withCookie(first)); rec.Code != http.StatusSeeOther {
		t.Errorf("the session after the block: %d", rec.Code)
	}
	rec := o.signIn("")
	if sessionCookie(rec) != nil || rec.Code != http.StatusForbidden {
		t.Errorf("blocked single sign-on: %d", rec.Code)
	}
	o.wantRedirect(o.post(userPath(u, "unblock"), url.Values{}, withCookie(c)), usersPath()+"?done=unblocked")
	if sessionCookie(o.signIn("")) == nil {
		t.Error("no sign-in after the unblock")
	}
}

// SPEC 12.8, 14.7: another site cannot make a signed-in browser rename,
// reset, block or unblock a user.
func TestUserManageRefusesCrossSiteRequests(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	bob := hn.addUser("bob", testPassword)
	carol := hn.addUser("carol", testPassword)
	if _, err := hn.store.BlockUser(context.Background(), carol.ID, bob.ID); err != nil {
		t.Fatal(err)
	}
	before := hn.passwordHash("bob")
	cross := withHeader("Sec-Fetch-Site", "cross-site")
	for _, p := range []struct {
		path string
		form url.Values
	}{
		{userPath(bob, "rename"), url.Values{"username": {"mallory"}}},
		{userPath(bob, "password-reset"), url.Values{}},
		{userPath(bob, "block"), url.Values{}},
		{userPath(carol, "unblock"), url.Values{}},
	} {
		if rec := hn.post(p.path, p.form, withCookie(c), cross); rec.Code != http.StatusForbidden {
			t.Errorf("%s: %d", p.path, rec.Code)
		}
	}
	u, _, _ := hn.store.UserByID(context.Background(), bob.ID)
	cu, _, _ := hn.store.UserByID(context.Background(), carol.ID)
	if u.Username != "bob" || u.Blocked || u.PasswordHash != before || !cu.Blocked {
		t.Error("a cross-site request changed a user")
	}
}

// SPEC 12.12: an unknown user is not found for every action.
func TestUserManageUnknownIsNotFound(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	for _, a := range []string{"rename", "password-reset", "block"} {
		if rec := hn.get(userActionPath(999, a), withCookie(c)); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s: %d", a, rec.Code)
		}
	}
	for _, a := range []string{"rename", "password-reset", "block", "unblock"} {
		if rec := hn.post(userActionPath(999, a), url.Values{"username": {"x"}}, withCookie(c)); rec.Code != http.StatusNotFound {
			t.Errorf("POST %s: %d", a, rec.Code)
		}
	}
}

// A proxy user's own row has no button, so it has no empty actions bar.
func TestUsersListOwnProxyRowHasNoActions(t *testing.T) {
	hn := headerHarness(t, "headers", "")
	body := hn.get(usersPath(), asUser("bob")...).Body.String()
	if list := between(body, `id="user-list"`, "</ul>"); list == "" || strings.Contains(list, `class="actions"`) {
		t.Errorf("the list has an actions bar on the proxy user's own row: %q", list)
	}
}

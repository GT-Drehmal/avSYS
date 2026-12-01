package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/auth"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// Only the panel's administrator lists everyone and deletes accounts, and
// not their own that way; an organization's only owner, and the panel's
// administrator, are not deleted at all.
func TestDeletingAccounts(t *testing.T) {
	p := newPanel(t)
	id := func(who string) string { return p.users[who].ID }
	for _, who := range []string{"owner", "admin", "viewer", "outsider"} {
		if code, _ := p.do(who, "GET", "/users", ""); code != http.StatusForbidden {
			t.Errorf("GET /users as %s: %d", who, code)
		}
		if code, _ := p.do(who, "DELETE", "/users/"+id("operator"), ""); code != http.StatusForbidden {
			t.Errorf("DELETE /users as %s: %d", who, code)
		}
	}
	code, body := call(p, "root", "GET", "/users", "")
	var users []store.UserSummary
	if code != http.StatusOK || json.Unmarshal([]byte(body), &users) != nil || len(users) != 6 {
		t.Fatalf("GET /users as root: %d %s", code, body)
	}

	steps := []struct {
		name, who, target string
		want              int
		code              string
	}{
		{"not their own", "root", "root", 409, "self"},
		{"not an organization's only owner", "root", "owner", 409, "last_owner"},
		{"nobody who is not there", "root", "", 404, "not_found"},
		{"someone else", "root", "operator", 204, ""},
		{"and not twice", "root", "operator", 404, "not_found"},
	}
	for _, step := range steps {
		target := "no-such-user"
		if step.target != "" {
			target = id(step.target)
		}
		if got, code := p.do(step.who, "DELETE", "/users/"+target, ""); got != step.want || code != step.code {
			t.Errorf("%s: got %d %q, want %d %q", step.name, got, code, step.want, step.code)
		}
	}
	_, body = call(p, "root", "DELETE", "/users/"+id("owner"), "")
	if !strings.Contains(body, "They are the only owner of Alpha.") {
		t.Errorf("why the only owner is not deleted: %s", body)
	}
	// Their token no longer works, and they are out of the organization.
	if code, _ := p.do("operator", "GET", "/me", ""); code != http.StatusUnauthorized {
		t.Errorf("the deleted account's token: %d", code)
	}
	_, body = call(p, "admin", "GET", "/orgs/alpha/members", "")
	if strings.Contains(body, id("operator")) {
		t.Errorf("still a member: %s", body)
	}
}

// Someone deletes their own account with their password, as they turn
// two-factor off; the organizations they own alone, and the panel's
// administrator, are refused as when the administrator deletes them.
func TestDeletingYourOwnAccount(t *testing.T) {
	p := newPanel(t)
	hash, err := auth.HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{"viewer", "owner", "root"} {
		if err := p.srv.Store.SetPassword(context.Background(), p.users[who].ID, hash); err != nil {
			t.Fatal(err)
		}
	}
	steps := []struct {
		name, who, body string
		want            int
		code            string
	}{
		{"not without the password", "viewer", `{}`, 400, "password_needed"},
		{"not with a wrong one", "viewer", `{"password":"wrong"}`, 400, "wrong_password"},
		{"not an organization's only owner", "owner", `{"password":"correct horse battery staple"}`, 409, "last_owner"},
		{"not the panel's administrator", "root", `{"password":"correct horse battery staple"}`, 409, "last_admin"},
		{"with it", "viewer", `{"password":"correct horse battery staple"}`, 204, ""},
		{"and is then signed out", "viewer", `{}`, 401, "unauthorized"},
	}
	for _, step := range steps {
		if got, code := p.do(step.who, "DELETE", "/me", step.body); got != step.want || code != step.code {
			t.Errorf("%s: got %d %q, want %d %q", step.name, got, code, step.want, step.code)
		}
	}
	_, body := call(p, "owner", "DELETE", "/me", `{"password":"correct horse battery staple"}`)
	if !strings.Contains(body, "You are the only owner of Alpha.") {
		t.Errorf("why the only owner is not deleted: %s", body)
	}
}

// Deleting an account ends its browser sessions, and what it has open now,
// at once.
func TestDeletedAccountSignedOutEverywhere(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	token, err := p.srv.Store.CreateSession(ctx, p.users["viewer"].ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(p.h)
	defer srv.Close()
	get := func(path string, byCookie bool) *http.Response {
		t.Helper()
		req, _ := http.NewRequest("GET", srv.URL+"/api/v1"+path, nil)
		if byCookie {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		} else {
			req.Header.Set("Authorization", "Bearer "+p.tokens["viewer"])
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	// Streams of events, open in a tab and through a token.
	streams := map[string]*http.Response{"tab": get("/events?tab=one", true), "token": get("/events", false)}
	ended := make(chan string, len(streams))
	for name, res := range streams {
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d", name, res.StatusCode)
		}
		go func() {
			_, _ = io.Copy(io.Discard, res.Body)
			res.Body.Close()
			ended <- name
		}()
	}
	if code, _ := p.do("root", "DELETE", "/users/"+p.users["viewer"].ID, ""); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	for range streams {
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Fatal("a stream of the deleted account's was not ended")
		}
	}
	if res := get("/me", true); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("their session after: %d", res.StatusCode)
	}
}

// The players of someone deleted come off the lists they were on for being
// a member, as when they leave; what they did stays in the server's
// activity, by the name they had.
func TestDeletedAccountLeavesTheLists(t *testing.T) {
	p := newPanel(t)
	ctx := context.Background()
	g := runningWithLists(t, p)
	changeWorld(t, p, func(mc *avsysv1.MinecraftServer) { mc.Spec.AutoWhitelist, mc.Spec.AutoOp = "admin", "admin" })
	if err := p.srv.syncOps(ctx, world(t, p), nil); err != nil {
		t.Fatal(err)
	}
	if got := g.commands(); got != "op Ada; op Olive; whitelist add Ada; whitelist add Olive" {
		t.Fatalf("members put on: %s", got)
	}
	org, err := p.srv.Store.OrgBySlug(ctx, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	p.srv.audit(ctx, p.users["admin"], org, "server.start", "world", "")

	if code, _ := p.do("root", "DELETE", "/users/"+p.users["admin"].ID, ""); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	var ran []string
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(strings.Join(ran, "; "), "whitelist remove Ada") && time.Now().Before(deadline) {
		if c := g.commands(); c != "" {
			ran = append(ran, c)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := strings.Join(ran, "; "); got != "deop Ada; whitelist remove Ada" {
		t.Errorf("commands after deleting Ada's account: %q", got)
	}

	_, body := call(p, "owner", "GET", "/orgs/alpha/servers/world/activity", "")
	var activity []activityView
	if err := json.Unmarshal([]byte(body), &activity); err != nil {
		t.Fatal(err)
	}
	if len(activity) == 0 || activity[0].Action != "server.start" || activity[0].User == nil || activity[0].User.Name != "admin" {
		t.Errorf("activity: %s", body)
	}
}

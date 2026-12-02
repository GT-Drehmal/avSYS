package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

// Deleting an account takes everything that is only theirs, of every kind,
// and leaves what they did and made: the log, under the name they had, and
// what is their organizations'.
func TestDeleteUser(t *testing.T) {
	s, ctx := open(t), context.Background()
	root := user(t, s, "root")
	ada := &User{Username: "ada", DisplayName: "Ada L"}
	if err := s.CreateUserWithIdentity(ctx, ada, Identity{Provider: "discord", Subject: "42", Login: "ada#1"}, AnyUser); err != nil {
		t.Fatal(err)
	}
	bob := user(t, s, "bob")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// An organization Bob owns too, and one Ada is only an operator in.
	shared, other := &Org{Name: "Shared", Slug: "shared"}, &Org{Name: "Other", Slug: "other"}
	must(s.CreateOrg(ctx, shared, ada.ID))
	must(s.CreateOrg(ctx, other, bob.ID))
	join := func(org *Org, u *User, role Role) {
		t.Helper()
		inv := &Invite{OrgID: org.ID, Role: role, CreatedBy: "root"}
		must(s.CreateInvite(ctx, inv))
		if _, err := s.AcceptInvite(ctx, inv.Token, u.ID); err != nil {
			t.Fatal(err)
		}
	}
	join(shared, bob, RoleOwner)
	join(other, ada, RoleOperator)

	// Everything an account can have.
	_, err := s.CreateSession(ctx, ada.ID, time.Hour)
	must(err)
	must(s.SetPendingTwoFactor(ctx, ada.ID, "SECRET"))
	must(s.EnableTwoFactor(ctx, ada.ID, "SECRET", 1, []string{"code-1", "code-2"}))
	must(s.AddSSHKey(ctx, &SSHKey{UserID: ada.ID, Name: "laptop", PublicKey: "ssh-ed25519 AAAA", Fingerprint: "SHA256:ada"}))
	_, err = s.CreateAPIToken(ctx, &APIToken{UserID: ada.ID, Name: "ci"})
	must(err)
	must(s.SetMinecraftAccount(ctx, ada.ID, &MinecraftAccount{UUID: "0123456789abcdef0123456789abcdef", Name: "Ada"}))
	_, err = s.CreateResetLink(ctx, &ResetLink{UserID: ada.ID, CreatedBy: root.ID}, time.Hour)
	must(err)
	// A reset link Ada made, as an administrator might have, and an invite.
	_, err = s.CreateResetLink(ctx, &ResetLink{UserID: bob.ID, CreatedBy: ada.ID}, time.Hour)
	must(err)
	must(s.CreateInvite(ctx, &Invite{OrgID: shared.ID, Role: RoleViewer, CreatedBy: "ada"}))
	kept := &Invite{OrgID: shared.ID, Role: RoleViewer, CreatedBy: "bob"}
	must(s.CreateInvite(ctx, kept))
	must(s.SetImage(ctx, UserImage(ada.ID), []byte("png")))
	must(s.SetSetting(ctx, ProviderAvatarSetting(ada.ID), "https://cdn.test/ada.png"))
	// What she did and made in the organizations.
	must(s.Audit(ctx, AuditEntry{UserID: ada.ID, OrgID: shared.ID, Action: "server.start", Target: "world"}))
	must(s.SetSnapshotName(ctx, shared.ID, "snap1", SnapshotName{Name: "Before", By: "ada"}))
	must(s.CreateTemplate(ctx, &Template{OrgID: shared.ID, Name: "Hers", CreatedBy: "ada"}))
	must(s.CreateWorld(ctx, &World{OrgID: shared.ID, Name: "Hers", CreatedBy: "ada"}))
	must(s.CreatePlayerList(ctx, &PlayerList{OrgID: shared.ID, Name: "Hers", CreatedBy: "ada"}))
	must(s.SetServerNotes(ctx, shared.ID, "world", "Ada's notes"))

	orgs, err := s.DeleteUser(ctx, ada.ID, root.ID)
	if err != nil {
		t.Fatal(err)
	}
	var slugs []string
	for _, o := range orgs {
		slugs = append(slugs, o.Slug)
	}
	if !slices.Equal(slugs, []string{"other", "shared"}) {
		t.Errorf("organizations she was in: %v", slugs)
	}

	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		if err := s.db.QueryRowContext(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	// Nothing of hers is left in any table that says whose it is.
	for _, table := range []string{"minecraft_links", "identities", "sessions", "two_factor", "recovery_codes", "reset_links", "ssh_keys", "api_tokens", "memberships"} {
		if n := count(`SELECT COUNT(*) FROM `+table+` WHERE user_id = ?`, ada.ID); n != 0 {
			t.Errorf("%s: %d rows of hers left", table, n)
		}
	}
	if n := count(`SELECT COUNT(*) FROM users WHERE id = ?`, ada.ID); n != 0 {
		t.Error("the account is still there")
	}
	if n := count(`SELECT COUNT(*) FROM reset_links WHERE created_by = ?`, ada.ID); n != 0 {
		t.Error("a reset link she made still works")
	}
	invites, _ := s.Invites(ctx, shared.ID)
	if slices.ContainsFunc(invites, func(i Invite) bool { return i.CreatedBy == "ada" }) || !slices.ContainsFunc(invites, func(i Invite) bool { return i.Token == kept.Token }) {
		t.Errorf("invites left: %+v, want Bob's and none of hers", invites)
	}
	if _, _, err := s.Image(ctx, UserImage(ada.ID)); !errors.Is(err, ErrNotFound) {
		t.Errorf("her picture: %v", err)
	}
	if _, err := s.Setting(ctx, ProviderAvatarSetting(ada.ID)); !errors.Is(err, ErrNotFound) {
		t.Errorf("her provider's picture: %v", err)
	}
	if _, err := s.UserByIdentity(ctx, "discord", "42"); !errors.Is(err, ErrNotFound) {
		t.Errorf("signing in with her Discord: %v", err)
	}

	// Others are as they were.
	if n := count(`SELECT COUNT(*) FROM memberships WHERE user_id = ?`, bob.ID); n != 2 {
		t.Errorf("Bob's memberships: %d", n)
	}
	if n := count(`SELECT COUNT(*) FROM reset_links WHERE user_id = ?`, bob.ID); n != 0 {
		t.Errorf("Bob's reset link, made by Ada: %d", n)
	}

	// What she did is still in the log, by the name she had.
	activity, err := s.ServerActivity(ctx, shared.ID, "world", time.Time{}, []string{"server."}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(activity) != 1 || activity[0].User == nil || activity[0].User.Username != "ada" {
		t.Errorf("activity after deleting her: %+v", activity)
	}
	if n := count(`SELECT COUNT(*) FROM audit WHERE action = 'user.delete' AND user_id = ? AND target = 'ada'`, root.ID); n != 1 {
		t.Errorf("user.delete entries: %d", n)
	}
	// And what she made stays with its organization, by her name.
	if names, _ := s.SnapshotNames(ctx, shared.ID); names["snap1"].By != "ada" {
		t.Errorf("snapshot name: %+v", names["snap1"])
	}
	if ts, _ := s.Templates(ctx, shared.ID); len(ts) != 1 || ts[0].CreatedBy != "ada" {
		t.Errorf("templates: %+v", ts)
	}
	if ws, _ := s.Worlds(ctx, shared.ID); len(ws) != 1 || ws[0].CreatedBy != "ada" {
		t.Errorf("worlds: %+v", ws)
	}
	if ls, _ := s.PlayerLists(ctx, shared.ID); len(ls) != 1 || ls[0].CreatedBy != "ada" {
		t.Errorf("player lists: %+v", ls)
	}
	if notes, _ := s.ServerNotes(ctx, shared.ID, "world"); notes != "Ada's notes" {
		t.Errorf("notes: %q", notes)
	}

	if _, err := s.DeleteUser(ctx, ada.ID, root.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting her again: %v", err)
	}
}

// An organization is never left without an owner, nor the panel without
// its administrator: either refusal leaves everything as it was.
func TestDeleteUserRefusals(t *testing.T) {
	s, ctx := open(t), context.Background()
	root := user(t, s, "root")
	ada := user(t, s, "ada")
	for _, name := range []string{"Zeta", "Alpha"} {
		if err := s.CreateOrg(ctx, &Org{Name: name, Slug: name}, ada.ID); err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.DeleteUser(ctx, ada.ID, root.ID)
	var alone *OnlyOwnerError
	if !errors.As(err, &alone) || !slices.Equal(alone.Orgs, []string{"Alpha", "Zeta"}) {
		t.Fatalf("deleting the only owner: %v", err)
	}
	if _, err := s.User(ctx, ada.ID); err != nil {
		t.Errorf("refused, and the account is gone: %v", err)
	}
	var logged int
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit`).Scan(&logged)
	if logged != 0 {
		t.Errorf("refused, and logged: %d", logged)
	}

	if _, err := s.DeleteUser(ctx, root.ID, root.ID); !errors.Is(err, ErrLastAdmin) {
		t.Errorf("deleting the only administrator: %v", err)
	}

	// With a second owner, she can go.
	zeta, _ := s.OrgBySlug(ctx, "Zeta")
	alpha, _ := s.OrgBySlug(ctx, "Alpha")
	for _, o := range []*Org{zeta, alpha} {
		inv := &Invite{OrgID: o.ID, Role: RoleOwner, CreatedBy: "root"}
		if err := s.CreateInvite(ctx, inv); err != nil {
			t.Fatal(err)
		}
		if _, err := s.AcceptInvite(ctx, inv.Token, root.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.DeleteUser(ctx, ada.ID, ada.ID); err != nil {
		t.Errorf("deleting her once she is not the only owner: %v", err)
	}
	if n, _ := s.CountOwners(ctx, zeta.ID); n != 1 {
		t.Errorf("owners of Zeta: %d", n)
	}
}

// The administrator's list of everyone has each account's organizations
// and players.
func TestUsers(t *testing.T) {
	s, ctx := open(t), context.Background()
	root := user(t, s, "root")
	ada := user(t, s, "ada")
	if err := s.CreateOrg(ctx, &Org{Name: "Alpha", Slug: "alpha"}, ada.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMinecraftAccount(ctx, ada.ID, &MinecraftAccount{UUID: "0123456789abcdef0123456789abcdef", Name: "Ada"}); err != nil {
		t.Fatal(err)
	}
	users, err := s.Users(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 2 || users[0].ID != ada.ID || users[1].ID != root.ID {
		t.Fatalf("users: %+v", users)
	}
	if o := users[0].Orgs; len(o) != 1 || o[0].Slug != "alpha" || o[0].Role != RoleOwner {
		t.Errorf("Ada's organizations: %+v", o)
	}
	if !slices.Equal(users[0].Minecraft, []string{"Ada"}) || len(users[1].Minecraft) != 0 || len(users[1].Orgs) != 0 || !users[1].IsAdmin {
		t.Errorf("users: %+v", users)
	}
}

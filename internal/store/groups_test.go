package store

import (
	"context"
	"errors"
	"testing"
)

func TestGroups(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	owner := user(t, s, "owner")
	a, b := &Org{Slug: "a", Name: "A"}, &Org{Slug: "b", Name: "B"}
	for _, o := range []*Org{a, b} {
		if err := s.CreateOrg(ctx, o, owner.ID); err != nil {
			t.Fatal(err)
		}
	}
	events := &Group{OrgID: a.ID, Name: "Events", Color: "gold"}
	if err := s.CreateGroup(ctx, events); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateGroup(ctx, &Group{OrgID: a.ID, Name: "events"}); !errors.Is(err, ErrGroupNameTaken) {
		t.Errorf("same name in another case: %v", err)
	}
	// Another organization may have a group of the same name.
	theirs := &Group{OrgID: b.ID, Name: "Events"}
	if err := s.CreateGroup(ctx, theirs); err != nil {
		t.Fatal(err)
	}
	tests := &Group{OrgID: a.ID, Name: "Tests"}
	if err := s.CreateGroup(ctx, tests); err != nil {
		t.Fatal(err)
	}
	list, err := s.Groups(ctx, a.ID)
	if err != nil || len(list) != 2 || list[0].Name != "Events" || list[0].Color != "gold" || list[1].Name != "Tests" {
		t.Fatalf("listed: %+v, %v", list, err)
	}

	// One group each, by kind: a server and a world may share a name or ID.
	for _, kind := range []string{GroupServer, GroupWorld, GroupTemplate} {
		if err := s.SetGroupOf(ctx, a.ID, kind, "lobby", events.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetGroupOf(ctx, a.ID, GroupServer, "lobby", tests.ID); err != nil {
		t.Fatal(err)
	}
	if id, err := s.GroupOf(ctx, a.ID, GroupServer, "lobby"); err != nil || id != tests.ID {
		t.Errorf("moved: %q, %v", id, err)
	}
	if id, err := s.GroupOfIn(ctx, "a", GroupWorld, "lobby"); err != nil || id != events.ID {
		t.Errorf("world by slug: %q, %v", id, err)
	}
	// Not into another organization's group, nor one that is not there.
	if err := s.SetGroupOf(ctx, a.ID, GroupServer, "arena", theirs.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("another's group: %v", err)
	}
	if err := s.SetGroupOf(ctx, a.ID, GroupServer, "arena", "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such group: %v", err)
	}
	if id, _ := s.GroupOf(ctx, a.ID, GroupServer, "arena"); id != "" {
		t.Errorf("arena is in %q", id)
	}

	events.Name, events.Color = "Big events", ""
	if err := s.UpdateGroup(ctx, events); err != nil {
		t.Fatal(err)
	}
	if g, err := s.Group(ctx, a.ID, events.ID); err != nil || g.Name != "Big events" || g.Color != "" {
		t.Errorf("renamed: %+v, %v", g, err)
	}
	if err := s.UpdateGroup(ctx, &Group{OrgID: a.ID, ID: tests.ID, Name: "BIG EVENTS"}); !errors.Is(err, ErrGroupNameTaken) {
		t.Errorf("renamed onto another: %v", err)
	}

	// Deleting a group leaves what was in it in none.
	if err := s.DeleteGroup(ctx, a.ID, events.ID); err != nil {
		t.Fatal(err)
	}
	worlds, err := s.Grouped(ctx, a.ID, GroupWorld)
	if err != nil || len(worlds) != 0 {
		t.Errorf("worlds still grouped: %v, %v", worlds, err)
	}
	servers, err := s.Grouped(ctx, a.ID, GroupServer)
	if err != nil || len(servers) != 1 || servers["lobby"] != tests.ID {
		t.Errorf("servers: %v, %v", servers, err)
	}
	if err := s.SetGroupOf(ctx, a.ID, GroupServer, "lobby", ""); err != nil {
		t.Fatal(err)
	}
	if id, _ := s.GroupOf(ctx, a.ID, GroupServer, "lobby"); id != "" {
		t.Errorf("taken out: %q", id)
	}
	if err := s.DeleteGroup(ctx, a.ID, events.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}
}

// A world or template archived says when; taken out, or deleted, it is not.
func TestArchived(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	owner := user(t, s, "owner")
	org := &Org{Slug: "a", Name: "A"}
	if err := s.CreateOrg(ctx, org, owner.ID); err != nil {
		t.Fatal(err)
	}
	tpl := &Template{OrgID: org.ID, Name: "Survival"}
	if err := s.CreateTemplate(ctx, tpl); err != nil {
		t.Fatal(err)
	}
	if err := s.SetArchived(ctx, org.ID, GroupTemplate, tpl.ID, true); err != nil {
		t.Fatal(err)
	}
	got, err := s.Template(ctx, org.ID, tpl.ID)
	if err != nil || got.Archived.IsZero() {
		t.Fatalf("archived: %+v %v", got, err)
	}
	at := got.Archived
	// Archived again, it keeps when it first was.
	if err := s.SetArchived(ctx, org.ID, GroupTemplate, tpl.ID, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Template(ctx, org.ID, tpl.ID); !got.Archived.Equal(at) {
		t.Errorf("archived again at %v, first %v", got.Archived, at)
	}
	if err := s.SetArchived(ctx, org.ID, GroupTemplate, tpl.ID, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Template(ctx, org.ID, tpl.ID); !got.Archived.IsZero() {
		t.Error("still archived")
	}
	if err := s.SetArchived(ctx, org.ID, GroupTemplate, tpl.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTemplate(ctx, org.ID, tpl.ID); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM archived`).Scan(&left); err != nil || left != 0 {
		t.Errorf("a deleted template is still noted: %d %v", left, err)
	}
}

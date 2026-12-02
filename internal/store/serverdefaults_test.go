package store

import (
	"context"
	"testing"
)

// Each organization keeps its own defaults for new servers, replaced whole,
// gone when cleared and with the organization.
func TestServerDefaults(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	owner := user(t, s, "owner")
	a, b := &Org{Slug: "a", Name: "A"}, &Org{Slug: "b", Name: "B"}
	for _, o := range []*Org{a, b} {
		if err := s.CreateOrg(ctx, o, owner.ID); err != nil {
			t.Fatal(err)
		}
	}
	if d, err := s.ServerDefaults(ctx, a.ID); err != nil || d != "" {
		t.Fatalf("none yet: %q, %v", d, err)
	}
	if err := s.SetServerDefaults(ctx, a.ID, `{"memory":"6Gi"}`, owner.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetServerDefaults(ctx, b.ID, `{"loader":"paper"}`, owner.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.SetServerDefaults(ctx, a.ID, `{"memory":"8Gi"}`, owner.ID); err != nil {
		t.Fatal(err)
	}
	if d, err := s.ServerDefaults(ctx, a.ID); err != nil || d != `{"memory":"8Gi"}` {
		t.Errorf("replaced: %q, %v", d, err)
	}
	if d, _ := s.ServerDefaults(ctx, b.ID); d != `{"loader":"paper"}` {
		t.Errorf("the other organization's: %q", d)
	}
	if err := s.SetServerDefaults(ctx, a.ID, "", owner.ID); err != nil {
		t.Fatal(err)
	}
	if d, _ := s.ServerDefaults(ctx, a.ID); d != "" {
		t.Errorf("cleared: %q", d)
	}
	if err := s.DeleteOrg(ctx, b.ID); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM server_defaults`).Scan(&left); err != nil || left != 0 {
		t.Errorf("left after the organization went: %d, %v", left, err)
	}
}

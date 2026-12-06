package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Groups are what an organization's admins sort its servers, library worlds
// and templates into, to find them: one set for all three, so that one
// group can hold an event's server, its maps and its template. Each thing
// is in one group at most. Like notes, they are the panel's alone.

// ErrGroupNameTaken is returned for a group named as another of the same
// organization is, whatever their case.
var ErrGroupNameTaken = errors.New("another group has that name")

// What can be put in a group.
const (
	GroupServer   = "server"
	GroupWorld    = "world"
	GroupTemplate = "template"
)

// Group is one of an organization's groups.
type Group struct {
	ID        string
	OrgID     string
	Name      string
	Color     string
	CreatedAt time.Time
}

// Groups lists an organization's groups by name.
func (s *Store) Groups(ctx context.Context, orgID string) ([]Group, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, org_id, name, color, created_at FROM item_groups WHERE org_id = ? ORDER BY name`, orgID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		var g Group
		var at int64
		if err := rows.Scan(&g.ID, &g.OrgID, &g.Name, &g.Color, &at); err != nil {
			return nil, err
		}
		g.CreatedAt = unix(at)
		out = append(out, g)
	}
	return out, rows.Err()
}

// Group returns one of an organization's groups, or ErrNotFound.
func (s *Store) Group(ctx context.Context, orgID, id string) (*Group, error) {
	var g Group
	var at int64
	err := s.db.QueryRowContext(ctx, `SELECT id, org_id, name, color, created_at FROM item_groups WHERE org_id = ? AND id = ?`, orgID, id).Scan(&g.ID, &g.OrgID, &g.Name, &g.Color, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	g.CreatedAt = unix(at)
	return &g, err
}

// CreateGroup keeps a new group, giving it an ID.
func (s *Store) CreateGroup(ctx context.Context, g *Group) error {
	g.ID = NewID(8)
	g.CreatedAt = time.Now().Truncate(time.Second)
	_, err := s.db.ExecContext(ctx, `INSERT INTO item_groups (id, org_id, name, color, created_at) VALUES (?, ?, ?, ?, ?)`, g.ID, g.OrgID, g.Name, g.Color, g.CreatedAt.Unix())
	return groupNameTaken(err)
}

// UpdateGroup saves a group's name and colour.
func (s *Store) UpdateGroup(ctx context.Context, g *Group) error {
	res, err := s.db.ExecContext(ctx, `UPDATE item_groups SET name = ?, color = ? WHERE org_id = ? AND id = ?`, g.Name, g.Color, g.OrgID, g.ID)
	if err != nil {
		return groupNameTaken(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteGroup forgets a group. What was in it is in none.
func (s *Store) DeleteGroup(ctx context.Context, orgID, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM item_groups WHERE org_id = ? AND id = ?`, orgID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// GroupOf is the ID of the group a thing is in, "" for none.
func (s *Store) GroupOf(ctx context.Context, orgID, kind, item string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT group_id FROM grouped WHERE org_id = ? AND kind = ? AND item = ?`, orgID, kind, item).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// GroupOfIn is GroupOf of a thing by its organization's slug.
func (s *Store) GroupOfIn(ctx context.Context, orgSlug, kind, item string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT g.group_id FROM grouped g JOIN orgs o ON o.id = g.org_id WHERE o.slug = ? AND g.kind = ? AND g.item = ?`, orgSlug, kind, item).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// Grouped is the group each of an organization's things of a kind is in,
// for those in one.
func (s *Store) Grouped(ctx context.Context, orgID, kind string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT item, group_id FROM grouped WHERE org_id = ? AND kind = ?`, orgID, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var item, id string
		if err := rows.Scan(&item, &id); err != nil {
			return nil, err
		}
		out[item] = id
	}
	return out, rows.Err()
}

// SetGroupOf puts a thing in a group, out of any it was in; "" puts it in
// none. A group that is not the organization's is ErrNotFound.
func (s *Store) SetGroupOf(ctx context.Context, orgID, kind, item, groupID string) error {
	if groupID == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM grouped WHERE org_id = ? AND kind = ? AND item = ?`, orgID, kind, item)
		return err
	}
	// Only a group of the same organization: the one asked for may be gone,
	// or another's.
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO grouped (org_id, kind, item, group_id) SELECT ?, ?, ?, id FROM item_groups WHERE org_id = ? AND id = ?
		 ON CONFLICT(org_id, kind, item) DO UPDATE SET group_id = excluded.group_id`,
		orgID, kind, item, orgID, groupID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func groupNameTaken(err error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed: item_groups.org_id, item_groups.name") {
		return ErrGroupNameTaken
	}
	return err
}

// SetArchived archives a library world or template (kind GroupWorld or
// GroupTemplate), or takes it out of the archive. One archived already
// keeps the time it was.
func (s *Store) SetArchived(ctx context.Context, orgID, kind, item string, archived bool) error {
	if !archived {
		_, err := s.db.ExecContext(ctx, `DELETE FROM archived WHERE org_id = ? AND kind = ? AND item = ?`, orgID, kind, item)
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO archived (org_id, kind, item, at) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING`, orgID, kind, item, time.Now().Unix())
	return err
}

package store

import (
	"context"
	"database/sql"
	"errors"
)

// ServerDefaults is what an organization's New server form starts with, as
// the API keeps it: "" for nothing of its own.
func (s *Store) ServerDefaults(ctx context.Context, orgID string) (string, error) {
	var defaults string
	err := s.db.QueryRowContext(ctx, `SELECT defaults FROM server_defaults WHERE org_id = ?`, orgID).Scan(&defaults)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return defaults, err
}

// SetServerDefaults keeps an organization's defaults for new servers in
// place of what it had, set by the user given; "" keeps none.
func (s *Store) SetServerDefaults(ctx context.Context, orgID, defaults, by string) error {
	if defaults == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM server_defaults WHERE org_id = ?`, orgID)
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO server_defaults (org_id, defaults, by_user, updated_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT(org_id) DO UPDATE SET defaults = excluded.defaults, by_user = excluded.by_user, updated_at = excluded.updated_at`,
		orgID, defaults, by, now())
	return err
}

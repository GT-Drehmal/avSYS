package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// ErrLastAdmin is DeleteUser's answer for the panel's only administrator:
// a panel without one could not be looked after.
var ErrLastAdmin = errors.New("the panel's only administrator")

// OnlyOwnerError is DeleteUser's answer for someone who is the only owner
// of organizations: they hand them over first, or the organizations would
// be left with nobody who can do everything in them.
type OnlyOwnerError struct {
	// Orgs are the names of those organizations.
	Orgs []string
}

func (e *OnlyOwnerError) Error() string {
	return "the only owner of " + strings.Join(e.Orgs, ", ")
}

// ProviderAvatarSetting is the setting that keeps the picture a user's
// sign-in provider gave them, while they have one of their own instead.
func ProviderAvatarSetting(userID string) string { return "provider-avatar/" + userID }

// UserSummary is an account as the panel's administrator sees it in the
// list of everyone: who it is, and the organizations it is in.
type UserSummary struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"displayName"`
	AvatarURL   string    `json:"avatarUrl"`
	IsAdmin     bool      `json:"isAdmin"`
	CreatedAt   time.Time `json:"createdAt"`
	// Orgs are the organizations they are a member of, with their role.
	Orgs []UserOrg `json:"orgs"`
	// Minecraft are the names of the players they have linked, the main
	// one first.
	Minecraft []string `json:"minecraft"`
}

// UserOrg is an organization someone is in, and their role there.
type UserOrg struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
	Role Role   `json:"role"`
}

// Users lists every account, by username.
func (s *Store) Users(ctx context.Context) ([]UserSummary, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, username, display_name, avatar_url, is_admin, created_at FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	out := []UserSummary{}
	byID := map[string]int{}
	for rows.Next() {
		var u UserSummary
		var created int64
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.AvatarURL, &u.IsAdmin, &created); err != nil {
			rows.Close()
			return nil, err
		}
		u.CreatedAt = unix(created)
		u.Orgs, u.Minecraft = []UserOrg{}, []string{}
		byID[u.ID] = len(out)
		out = append(out, u)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT m.user_id, o.slug, o.name, m.role FROM memberships m JOIN orgs o ON o.id = m.org_id ORDER BY o.name`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var o UserOrg
		if err := rows.Scan(&id, &o.Slug, &o.Name, &o.Role); err != nil {
			rows.Close()
			return nil, err
		}
		if i, ok := byID[id]; ok {
			out[i].Orgs = append(out[i].Orgs, o)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT user_id, name FROM minecraft_links ORDER BY main DESC, linked_at, rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		if i, ok := byID[id]; ok {
			out[i].Minecraft = append(out[i].Minecraft, name)
		}
	}
	return out, rows.Err()
}

// DeleteUser removes an account and everything that is only theirs: their
// sign-in links, sessions, SSH keys, API tokens, two-factor and recovery
// codes, reset links, linked Minecraft accounts, picture and memberships,
// and the invite and reset links they made, which would otherwise go on
// letting people in on the word of someone no longer here. What they did
// stays: the activity log keeps its entries under the name they had, and
// what they made in organizations (servers, worlds, templates, lists,
// snapshots) stays where it is, with the name it was made by.
//
// byID is who deletes it, for the log, which notes it as user.delete in
// the same transaction. It refuses the panel's only administrator
// (ErrLastAdmin) and the only owner of an organization (*OnlyOwnerError).
// It returns the organizations they were in, whose servers' lists are to
// be put right.
func (s *Store) DeleteUser(ctx context.Context, id, byID string) ([]Org, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	u, err := scanUser(tx.QueryRowContext(ctx, `SELECT `+userColumns+` FROM users WHERE id = ?`, id))
	if err != nil {
		return nil, err
	}
	if u.IsAdmin {
		var admins int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE is_admin`).Scan(&admins); err != nil {
			return nil, err
		}
		if admins <= 1 {
			return nil, ErrLastAdmin
		}
	}
	// The organizations they own alone.
	alone, err := textColumn(tx.QueryContext(ctx, `SELECT o.name FROM memberships m JOIN orgs o ON o.id = m.org_id
		WHERE m.user_id = ? AND m.role = ?
		AND (SELECT COUNT(*) FROM memberships n WHERE n.org_id = m.org_id AND n.role = ?) = 1
		ORDER BY o.name`, id, RoleOwner, RoleOwner))
	if err != nil {
		return nil, err
	}
	if len(alone) > 0 {
		return nil, &OnlyOwnerError{Orgs: alone}
	}
	orgs, err := orgsOf(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	steps := []struct {
		query string
		args  []any
	}{
		{`INSERT INTO audit (at, user_id, org_id, action, target, detail) VALUES (?, ?, '', 'user.delete', ?, '')`, []any{now(), byID, u.Username}},
		// The log goes on saying who did what, though the account is gone.
		{`UPDATE audit SET user_name = ? WHERE user_id = ?`, []any{u.Username, id}},
		{`DELETE FROM invites WHERE created_by = ?`, []any{u.Username}},
		{`DELETE FROM reset_links WHERE created_by = ?`, []any{id}},
		{`DELETE FROM images WHERE key = ?`, []any{UserImage(id)}},
		{`DELETE FROM settings WHERE key = ?`, []any{ProviderAvatarSetting(id)}},
		// The rest of what is theirs goes with the account itself.
		{`DELETE FROM users WHERE id = ?`, []any{id}},
	}
	for _, step := range steps {
		if _, err := tx.ExecContext(ctx, step.query, step.args...); err != nil {
			return nil, err
		}
	}
	return orgs, tx.Commit()
}

// textColumn reads a column of text.
func textColumn(rows *sql.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out = append(out, name)
	}
	return out, rows.Err()
}

// orgsOf is the organizations a user is a member of.
func orgsOf(ctx context.Context, tx *sql.Tx, userID string) ([]Org, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+orgColumns+` FROM orgs o JOIN memberships m ON m.org_id = o.id WHERE m.user_id = ? ORDER BY o.name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Org
	for rows.Next() {
		o, err := scanOrg(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

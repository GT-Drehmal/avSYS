package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/GT-Drehmal/avSYS/internal/store"
)

// userRequests are the requests each user has under way, streams among
// them, so that deleting their account ends them at once rather than when
// they next ask for something.
type userRequests struct {
	mu sync.Mutex
	by map[string]map[*int]context.CancelFunc
	// ended are the users whose accounts are gone: a request of theirs that
	// got past signing in just before is ended as it starts. An ID is never
	// given to another account.
	ended map[string]bool
}

// add notes a request of a user's until the returned func is called, and
// gives the context it is to go on with.
func (q *userRequests) add(ctx context.Context, userID string) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ended[userID] {
		cancel()
		return ctx, func() {}
	}
	if q.by == nil {
		q.by = map[string]map[*int]context.CancelFunc{}
	}
	if q.by[userID] == nil {
		q.by[userID] = map[*int]context.CancelFunc{}
	}
	key := new(int)
	q.by[userID][key] = cancel
	return ctx, func() {
		cancel()
		q.mu.Lock()
		defer q.mu.Unlock()
		delete(q.by[userID], key)
		if len(q.by[userID]) == 0 {
			delete(q.by, userID)
		}
	}
}

// end ends every request a user has under way, and any they start after.
func (q *userRequests) end(userID string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ended == nil {
		q.ended = map[string]bool{}
	}
	q.ended[userID] = true
	for _, cancel := range q.by[userID] {
		cancel()
	}
	delete(q.by, userID)
}

// listUsers is every account on the panel, for its administrator.
func (s *Server) listUsers(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if !u.IsAdmin {
		return errForbidden
	}
	users, err := s.Store.Users(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, users)
	return nil
}

// deleteUser deletes someone else's account, for the panel's
// administrator. Their own is deleted from Account, with their password.
func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if !u.IsAdmin {
		return errForbidden
	}
	target := r.PathValue("user")
	if target == u.ID {
		return &Error{Status: http.StatusConflict, Code: "self", Message: "Delete your own account from Account."}
	}
	if err := s.removeAccount(r.Context(), target, u, false); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// deleteMe deletes the account of whoever asks, once they have shown it
// is them as for turning two-factor off: their password, or a sign-in a
// moment ago for someone without one.
func (s *Server) deleteMe(w http.ResponseWriter, r *http.Request, u *store.User) error {
	var in struct{ Password string }
	if err := decode(r, &in); err != nil {
		return err
	}
	if err := s.confirmIdentity(r, u, in.Password, true); err != nil {
		return err
	}
	if err := s.removeAccount(r.Context(), u.ID, u, true); err != nil {
		return err
	}
	s.clearSessionCookie(w)
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// removeAccount deletes an account, ends everything it has open, and puts
// the lists of the servers it was on right. self says whether it is the
// caller's own, which the refusals are worded for.
func (s *Server) removeAccount(ctx context.Context, id string, by *store.User, self bool) error {
	orgs, err := s.Store.DeleteUser(ctx, id, by.ID)
	var alone *store.OnlyOwnerError
	switch {
	case errors.As(err, &alone):
		who := "They are"
		if self {
			who = "You are"
		}
		return &Error{Status: http.StatusConflict, Code: "last_owner",
			Message: fmt.Sprintf("%s the only owner of %s. Make someone else an owner first.", who, strings.Join(alone.Orgs, ", "))}
	case errors.Is(err, store.ErrLastAdmin):
		return &Error{Status: http.StatusConflict, Code: "last_admin", Message: "The panel needs its administrator."}
	case err != nil:
		return err
	}
	// Signed out everywhere at once: their sessions and tokens are gone with
	// the account, and what they have open now is ended too.
	s.requests.end(id)
	if s.Gateway != nil {
		s.Gateway.EndUser(id)
	}
	// Their players come off every list they were on for being a member,
	// as when someone leaves.
	for i := range orgs {
		s.syncOpsSoon(&orgs[i])
	}
	s.Log.Info("account deleted", "user", id, "by", by.Username)
	return nil
}

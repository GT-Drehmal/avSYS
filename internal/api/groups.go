package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"

	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// Groups are an organization's own sorting of its servers, library worlds
// and templates: one set for all three, each thing in one at most. Like
// notes, they are the panel's alone, never in a server's settings, files or
// the game. A server's group is kept by its name, as its notes are, while
// the server or its snapshots are there to bring it back.

// maxGroupName is the most a group's name may be.
const maxGroupName = 40

// groupView is a group as it is shown.
type groupView struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color,omitempty"`
}

func groupOfStore(g *store.Group) groupView {
	return groupView{ID: g.ID, Name: g.Name, Color: g.Color}
}

func errNoSuchGroup() error {
	return &Error{Status: http.StatusNotFound, Code: "not_found", Message: "There is no such group."}
}

func errGroupNameTaken(name string) error {
	return &Error{Status: http.StatusConflict, Code: "conflict", Message: "There is already a group named " + name + "."}
}

// groupWords checks a group's name and colour, and gives the name back
// tidied.
func groupWords(name, color string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > maxGroupName {
		return "", errBadRequest("Give the group a name of up to %d characters.", maxGroupName)
	}
	for _, c := range name {
		if unicode.IsControl(c) {
			return "", errBadRequest("A group's name is one line, with no control characters.")
		}
	}
	if color != "" && !slices.Contains(snapshotColors, color) {
		return "", errBadRequest("A group's colour is one of %s, or \"\" for none.", strings.Join(snapshotColors, ", "))
	}
	return name, nil
}

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, err := s.org(r, u, store.RoleViewer)
	if err != nil {
		return err
	}
	list, err := s.Store.Groups(r.Context(), a.Org.ID)
	if err != nil {
		return err
	}
	out := make([]groupView, len(list))
	for i := range list {
		out[i] = groupOfStore(&list[i])
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, err := s.org(r, u, store.RoleAdmin)
	if err != nil {
		return err
	}
	var in struct{ Name, Color string }
	if err := decode(r, &in); err != nil {
		return err
	}
	name, err := groupWords(in.Name, in.Color)
	if err != nil {
		return err
	}
	g := &store.Group{OrgID: a.Org.ID, Name: name, Color: in.Color}
	if err := s.Store.CreateGroup(r.Context(), g); errors.Is(err, store.ErrGroupNameTaken) {
		return errGroupNameTaken(name)
	} else if err != nil {
		return err
	}
	s.audit(r.Context(), u, a.Org, "group.create", g.Name, "")
	writeJSON(w, http.StatusCreated, groupOfStore(g))
	return nil
}

func (s *Server) updateGroup(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, err := s.org(r, u, store.RoleAdmin)
	if err != nil {
		return err
	}
	var in struct{ Name, Color *string }
	if err := decode(r, &in); err != nil {
		return err
	}
	if in.Name == nil && in.Color == nil {
		return errBadRequest(`Nothing to change: send {"name": ..., "color": ...}.`)
	}
	g, err := s.Store.Group(r.Context(), a.Org.ID, r.PathValue("group"))
	if errors.Is(err, store.ErrNotFound) {
		return errNoSuchGroup()
	} else if err != nil {
		return err
	}
	was := g.Name
	if in.Name != nil {
		g.Name = *in.Name
	}
	if in.Color != nil {
		g.Color = *in.Color
	}
	if g.Name, err = groupWords(g.Name, g.Color); err != nil {
		return err
	}
	if err := s.Store.UpdateGroup(r.Context(), g); errors.Is(err, store.ErrGroupNameTaken) {
		return errGroupNameTaken(g.Name)
	} else if errors.Is(err, store.ErrNotFound) {
		return errNoSuchGroup()
	} else if err != nil {
		return err
	}
	detail := ""
	if was != g.Name {
		detail = "was " + was
	}
	s.audit(r.Context(), u, a.Org, "group.update", g.Name, detail)
	writeJSON(w, http.StatusOK, groupOfStore(g))
	return nil
}

// deleteGroup deletes a group. What was in it stays, in no group.
func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, err := s.org(r, u, store.RoleAdmin)
	if err != nil {
		return err
	}
	g, err := s.Store.Group(r.Context(), a.Org.ID, r.PathValue("group"))
	if errors.Is(err, store.ErrNotFound) {
		return errNoSuchGroup()
	} else if err != nil {
		return err
	}
	servers, err := s.Store.Grouped(r.Context(), a.Org.ID, store.GroupServer)
	if err != nil {
		return err
	}
	if err := s.Store.DeleteGroup(r.Context(), a.Org.ID, g.ID); errors.Is(err, store.ErrNotFound) {
		return errNoSuchGroup()
	} else if err != nil {
		return err
	}
	s.audit(r.Context(), u, a.Org, "group.delete", g.Name, "")
	// Its servers' pages elsewhere see them in none now.
	for name, id := range servers {
		if id == g.ID {
			s.publishServer(r.Context(), a, name)
		}
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// checkGroup tidies and checks the group something is to be put in: one of
// the organization's, or "" for none.
func (s *Server) checkGroup(ctx context.Context, a *access, id string) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", nil
	}
	if _, err := s.Store.Group(ctx, a.Org.ID, id); errors.Is(err, store.ErrNotFound) {
		return "", errBadRequest("There is no such group.")
	} else if err != nil {
		return "", err
	}
	return id, nil
}

// groupOfServer is the group a server is in, "" for none or when that
// cannot be read: as with notes, never worth failing an answer for.
func (s *Server) groupOfServer(ctx context.Context, mc *avsysv1.MinecraftServer) string {
	org, ok := s.orgOfNamespace(mc.Namespace)
	if !ok || s.Store == nil {
		return ""
	}
	id, err := s.Store.GroupOfIn(ctx, org, store.GroupServer, mc.Name)
	if err != nil {
		s.Log.Warn("could not read a server's group", "namespace", mc.Namespace, "server", mc.Name, "error", err)
	}
	return id
}

// serverGroupByName is the group a server of this name is in, or was in
// before it was deleted, "" for none.
func (s *Server) serverGroupByName(ctx context.Context, a *access, name string) string {
	id, err := s.Store.GroupOf(ctx, a.Org.ID, store.GroupServer, name)
	if err != nil {
		s.Log.Warn("could not read a server's group", "org", a.Org.Slug, "server", name, "error", err)
	}
	return id
}

// keepGroup puts a new thing in its group once it is made. Left out (nil),
// it is in the one given as the default: its original's, for a copy.
func (s *Server) keepGroup(ctx context.Context, a *access, kind, item string, group *string, otherwise string) {
	kept := otherwise
	if group != nil {
		kept = *group
	}
	// A default that has gone since is no group: SetGroupOf says so as
	// ErrNotFound.
	if err := s.Store.SetGroupOf(ctx, a.Org.ID, kind, item, kept); err != nil && !errors.Is(err, store.ErrNotFound) {
		s.Log.Error("could not keep a new thing's group", "org", a.Org.Slug, "kind", kind, "item", item, "error", err)
	}
}

// setGroupOf puts a thing in a group, already checked, and says so in the
// audit log.
func (s *Server) setGroupOf(ctx context.Context, u *store.User, a *access, kind, item, label, group string) error {
	if err := s.Store.SetGroupOf(ctx, a.Org.ID, kind, item, group); errors.Is(err, store.ErrNotFound) {
		return errBadRequest("There is no such group.")
	} else if err != nil {
		return err
	}
	detail := "none"
	if group != "" {
		if g, err := s.Store.Group(ctx, a.Org.ID, group); err == nil {
			detail = g.Name
		}
	}
	s.audit(ctx, u, a.Org, kind+".group", label, detail)
	return nil
}

// publishServer tells the server's pages elsewhere what it is now, for a
// change of the panel's own, such as its group, that the server itself
// does not hear of.
func (s *Server) publishServer(ctx context.Context, a *access, name string) {
	mc := &avsysv1.MinecraftServer{}
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: a.Namespace, Name: name}, mc); err != nil {
		return
	}
	s.Events.Publish(Event{Type: "server.updated", Namespace: mc.Namespace, Data: s.view(store.RoleOwner, mc)})
}

// archivedAt is when a library world or template was archived, nil for one
// that is not.
func archivedAt(at time.Time) *time.Time {
	if at.IsZero() {
		return nil
	}
	return &at
}

// setArchived archives a library world or template, or takes it out of the
// archive, and notes it in the audit log.
func (s *Server) setArchived(ctx context.Context, u *store.User, a *access, kind, item, label string, archived bool) error {
	if err := s.Store.SetArchived(ctx, a.Org.ID, kind, item, archived); err != nil {
		return err
	}
	action := kind + ".unarchive"
	if archived {
		action = kind + ".archive"
	}
	s.audit(ctx, u, a.Org, action, label, "")
	return nil
}

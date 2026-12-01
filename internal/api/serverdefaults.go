package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/api/resource"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// An organization's defaults for new servers are what its New server form
// starts with, in place of the panel's own, where they say. They only fill
// in the form: a server is made from what the form sends, and one made
// another way (from a template, another server, a snapshot or an archive,
// or by the API) takes nothing from them. Changing them changes no server.

// serverDefaults are an organization's defaults for new servers. Each left
// out is the panel's own.
type serverDefaults struct {
	Loader  avsysv1.Loader `json:"loader,omitempty"`
	Version string         `json:"version,omitempty"`
	// Memory and Storage are quantities, as a server's spec has them.
	Memory     string `json:"memory,omitempty"`
	Storage    string `json:"storage,omitempty"`
	Node       string `json:"node,omitempty"`
	AikarFlags *bool  `json:"aikarFlags,omitempty"`
	ExtraFlags string `json:"extraFlags,omitempty"`
	// Properties are server.properties entries: the message of the day,
	// game mode, difficulty, view distance and any other.
	Properties map[string]string `json:"properties,omitempty"`
	// Join is who can join: anyone, the members from a role up, or only
	// those on the whitelist ("list").
	Join             string             `json:"join,omitempty"`
	EnforceWhitelist *bool              `json:"enforceWhitelist,omitempty"`
	AutoOp           string             `json:"autoOp,omitempty"`
	WhitelistLists   []string           `json:"whitelistLists,omitempty"`
	OpLists          []string           `json:"opLists,omitempty"`
	Expose           avsysv1.ExposeType `json:"expose,omitempty"`
	Sleep            *bool              `json:"sleep,omitempty"`
	IdleMinutes      int32              `json:"idleMinutes,omitempty"`
}

var (
	// versionName is a game version as the catalog names one, or LATEST.
	versionName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._ +-]{0,63}$`)
	// nodeName is a Kubernetes node's name.
	nodeName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]{0,251}[a-z0-9])?$`)
)

// joins are who can join a new server, as the form says it.
var joins = []string{"anyone", "list", string(store.RoleViewer), string(store.RoleOperator), string(store.RoleAdmin), string(store.RoleOwner)}

// whitelistKeys are set by who can join, not as properties.
var whitelistKeys = []string{"white-list", "enforce-whitelist"}

// distance is a view or simulation distance the game takes, in chunks.
func distance(name, value string, least int) error {
	n, err := strconv.Atoi(value)
	if err != nil || n < least || n > 32 {
		return errBadRequest("%s is a number of chunks from %d to 32.", name, least)
	}
	return nil
}

// checkDefaults holds the defaults to what the New server form takes, and tidies
// them: what is set to nothing is left out, and saved lists the
// organization no longer has are dropped.
func (s *Server) checkDefaults(ctx context.Context, org *store.Org, d *serverDefaults) error {
	if _, known := loaderNames[string(d.Loader)]; d.Loader != "" && !known {
		return errBadRequest("%q is not a server type.", d.Loader)
	}
	d.Version = strings.TrimSpace(d.Version)
	if d.Version != "" && !versionName.MatchString(d.Version) {
		return errBadRequest("%q is not a game version.", d.Version)
	}
	quantity := func(what, value string, least resource.Quantity, message string) (string, error) {
		value = strings.TrimSpace(value)
		if value == "" {
			return "", nil
		}
		q, err := resource.ParseQuantity(value)
		if err != nil {
			return "", errBadRequest("%q is not an amount of %s.", value, what)
		}
		if q.Cmp(least) < 0 {
			return "", errBadRequest("%s", message)
		}
		// In whole MiB, as the form writes them, whatever unit it was given
		// in: the form reads Mi and Gi back, and Kubernetes would write a
		// round amount as Ti.
		return fmt.Sprintf("%dMi", (q.Value()+(1<<20)-1)>>20), nil
	}
	var err error
	if d.Memory, err = quantity("memory", d.Memory, minMemory, "A server needs at least 512Mi of memory."); err != nil {
		return err
	}
	if d.Storage, err = quantity("storage", d.Storage, minStorage, "A server needs at least 1Gi of storage."); err != nil {
		return err
	}
	d.Node = strings.TrimSpace(d.Node)
	if d.Node != "" && !nodeName.MatchString(d.Node) {
		return errBadRequest("%q is not a node's name.", d.Node)
	}
	// As a server's are: Java options, with no heap size, and no second
	// collector on top of Aikar's.
	jvm := avsysv1.JVMSpec{AikarFlags: d.AikarFlags, ExtraFlags: d.ExtraFlags}
	if jvm.AikarFlags == nil {
		on := true
		jvm.AikarFlags = &on
	}
	if err := checkJVM(&jvm); err != nil {
		return err
	}
	d.ExtraFlags = jvm.ExtraFlags
	if err := validateProperties(d.Properties); err != nil {
		return err
	}
	for name, value := range d.Properties {
		if slices.Contains(whitelistKeys, name) {
			return errBadRequest("Set who can join instead of %s.", name)
		}
		value = strings.TrimSpace(value)
		if value == "" {
			delete(d.Properties, name)
			continue
		}
		d.Properties[name] = value
		switch name {
		case "gamemode":
			if !slices.Contains([]string{"survival", "creative", "adventure", "spectator"}, value) {
				return errBadRequest("%q is not a game mode.", value)
			}
		case "difficulty":
			if !slices.Contains([]string{"peaceful", "easy", "normal", "hard"}, value) {
				return errBadRequest("%q is not a difficulty.", value)
			}
		case "view-distance":
			if err := distance("View distance", value, 3); err != nil {
				return err
			}
		case "simulation-distance":
			if err := distance("Simulation distance", value, 5); err != nil {
				return err
			}
		case "max-players":
			if n, err := strconv.Atoi(value); err != nil || n < 1 {
				return errBadRequest("The player limit is a number from 1.")
			}
		case "pvp":
			if value != "true" && value != "false" {
				return errBadRequest("PvP is true or false.")
			}
		}
	}
	if len(d.Properties) == 0 {
		d.Properties = nil
	}
	if d.Join != "" && !slices.Contains(joins, d.Join) {
		return errBadRequest("Who can join is anyone, list, or a role: viewer, operator, admin or owner. %q is none of those.", d.Join)
	}
	switch d.AutoOp {
	case "", "off", string(store.RoleOperator), string(store.RoleAdmin), string(store.RoleOwner):
	default:
		return errBadRequest("Operators in game go by role: operator, admin, owner, or off. %q is none of those.", d.AutoOp)
	}
	switch d.Expose {
	case "", avsysv1.ExposeRouter, avsysv1.ExposeLoadBalancer, avsysv1.ExposeNodePort, avsysv1.ExposeNone:
	default:
		return errBadRequest("The connection is Router, LoadBalancer, NodePort or None. %q is none of those.", d.Expose)
	}
	if d.IdleMinutes < 0 || d.IdleMinutes > 24*60 {
		return errBadRequest("A server sleeps after 1 to 1440 minutes with no players.")
	}
	if len(d.WhitelistLists) > maxSavedLists || len(d.OpLists) > maxSavedLists {
		return errBadRequest("A server can use up to %d saved lists for each.", maxSavedLists)
	}
	return s.keepSavedLists(ctx, org, d)
}

// keepSavedLists drops the saved lists the organization no longer has from
// its defaults, each kept once, as for a server.
func (s *Server) keepSavedLists(ctx context.Context, org *store.Org, d *serverDefaults) error {
	if len(d.WhitelistLists) == 0 && len(d.OpLists) == 0 {
		d.WhitelistLists, d.OpLists = nil, nil
		return nil
	}
	saved, err := s.savedLists(ctx, org.ID)
	if err != nil {
		return err
	}
	keep := func(ids []string) []string {
		var out []string
		for _, id := range ids {
			if saved[id] != nil && !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
		return out
	}
	d.WhitelistLists, d.OpLists = keep(d.WhitelistLists), keep(d.OpLists)
	return nil
}

// defaultsOf reads an organization's defaults, without saved lists it no
// longer has.
func (s *Server) defaultsOf(ctx context.Context, org *store.Org) (serverDefaults, error) {
	var d serverDefaults
	raw, err := s.Store.ServerDefaults(ctx, org.ID)
	if err != nil || raw == "" {
		return d, err
	}
	if err := json.Unmarshal([]byte(raw), &d); err != nil {
		return serverDefaults{}, err
	}
	return d, s.keepSavedLists(ctx, org, &d)
}

// getServerDefaults says what the organization's new servers start with.
func (s *Server) getServerDefaults(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, err := s.org(r, u, store.RoleAdmin)
	if err != nil {
		return err
	}
	d, err := s.defaultsOf(r.Context(), a.Org)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, d)
	return nil
}

// putServerDefaults replaces the organization's defaults for new servers
// whole: {} is the panel's own for everything.
func (s *Server) putServerDefaults(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, err := s.org(r, u, store.RoleAdmin)
	if err != nil {
		return err
	}
	var d serverDefaults
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return errBadRequest("Malformed defaults: %v.", err)
	}
	if err := s.checkDefaults(r.Context(), a.Org, &d); err != nil {
		return err
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	kept := string(raw)
	if kept == "{}" {
		kept = ""
	}
	if err := s.Store.SetServerDefaults(r.Context(), a.Org.ID, kept, u.ID); err != nil {
		return err
	}
	s.audit(r.Context(), u, a.Org, "org.server-defaults", a.Org.Slug, kept)
	writeJSON(w, http.StatusOK, d)
	return nil
}

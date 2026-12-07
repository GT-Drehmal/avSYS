package api

import (
	"context"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/pkg/sftp"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/controller"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// The players a server's own settings name, in Ops and Whitelist, are
// kept with the UUID of their account (PlayerUUIDs), so that an entry is
// the same player after they change their name: the server is given them
// by UUID, and the names are brought up to date a few times a day. The
// old name may come to be someone else's, who would otherwise be let in or
// made an operator in their place.

// checkPlayerUUIDs checks the accounts a request gives for the players a
// server's lists name, and writes them as the panel keeps them: by the
// name lowercased, the UUID with dashes.
func checkPlayerUUIDs(spec *avsysv1.MinecraftServerSpec) error {
	if len(spec.PlayerUUIDs) == 0 {
		spec.PlayerUUIDs = nil
		return nil
	}
	if len(spec.PlayerUUIDs) > maxPlayerUUIDs {
		return errBadRequest("playerUUIDs can have at most %d players.", maxPlayerUUIDs)
	}
	out := make(map[string]string, len(spec.PlayerUUIDs))
	for name, uuid := range spec.PlayerUUIDs {
		if !minecraftNamePattern.MatchString(name) {
			return errBadRequest("%q in playerUUIDs is not a player's name.", name)
		}
		if !javaUUID(uuid) {
			return errBadRequest("%q in playerUUIDs is not a player's UUID.", uuid)
		}
		out[strings.ToLower(name)] = dashedUUID(strings.ToLower(uuid))
	}
	spec.PlayerUUIDs = out
	return nil
}

// maxPlayerUUIDs is as many accounts as a server's settings keep: one for
// each name its two lists can have, and as many again for those taken off
// them that the panel has yet to take off in game.
const maxPlayerUUIDs = 4000

// javaUUID is whether a UUID can be a Java account's: not one Floodgate
// gives a Bedrock player, nor all zeros.
func javaUUID(uuid string) bool {
	bare := bareUUID(uuid)
	return bare != "" && xuidOf(bare) == "" && strings.Trim(bare, "0") != ""
}

// keptNames is the Java players a server's own lists name, by name, each
// once.
func keptNames(spec *avsysv1.MinecraftServerSpec) []string {
	var out []string
	for _, name := range slices.Concat(spec.Ops, spec.Whitelist) {
		if minecraftNamePattern.MatchString(name) && !hasName(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// tidyPlayerUUIDs drops the accounts of players a server's lists no longer
// name, but for those in also: the panel's notes of whom it put on them,
// who it takes off by UUID.
func tidyPlayerUUIDs(spec *avsysv1.MinecraftServerSpec, also []string) bool {
	keep := slices.Concat(keptNames(spec), also)
	before := len(spec.PlayerUUIDs)
	for name := range spec.PlayerUUIDs {
		if !hasName(keep, name) {
			delete(spec.PlayerUUIDs, name)
		}
	}
	// Past what the settings can keep, those still to be taken off in game
	// go: they are taken off by name.
	if len(spec.PlayerUUIDs) > maxPlayerUUIDs {
		for name := range spec.PlayerUUIDs {
			if !hasName(keptNames(spec), name) {
				delete(spec.PlayerUUIDs, name)
			}
		}
	}
	if len(spec.PlayerUUIDs) == 0 {
		spec.PlayerUUIDs = nil
	}
	return len(spec.PlayerUUIDs) != before
}

// notedNames is who the panel notes it put on a server's lists.
func notedNames(mc *avsysv1.MinecraftServer) []string {
	var out []string
	for _, list := range roleLists {
		out = append(out, splitNames(mc.Annotations[list.note])...)
	}
	return out
}

// setPlayerUUID notes a player's account in a server's settings.
func setPlayerUUID(spec *avsysv1.MinecraftServerSpec, name, uuid string) {
	if spec.PlayerUUIDs == nil {
		spec.PlayerUUIDs = map[string]string{}
	}
	spec.PlayerUUIDs[strings.ToLower(name)] = dashedUUID(strings.ToLower(uuid))
}

// fillPlayerUUIDs finds the accounts of the players a server's lists name
// that it has none for: from what the game has of them in its files (files,
// the server whose files those are, where they can be reached now), from
// the accounts the panel knows, and for a name not in previous, as one
// just added, from Mojang (unless lookUp is false). One not found is left
// to the game's files, which the panel reads as it runs. Those the lists no
// longer name are dropped, but for any the panel notes it put on them
// (files' notes); a name new to them goes by its own account, never one
// left from before. A server whose game does not go by account has none.
func (s *Server) fillPlayerUUIDs(ctx context.Context, a *access, spec, previous *avsysv1.MinecraftServerSpec, files *avsysv1.MinecraftServer, lookUp bool) {
	var also []string
	if files != nil {
		also = notedNames(files)
	}
	var before []string
	if previous != nil {
		before = keptNames(previous)
	}
	// One left from before for a name just added is no account of the
	// player now named; one the request gives with the name is.
	now := keptNames(spec)
	for name, uuid := range spec.PlayerUUIDs {
		if previous != nil && hasName(now, name) && !hasName(before, name) && previous.PlayerUUIDs[name] == uuid {
			delete(spec.PlayerUUIDs, name)
		}
	}
	tidyPlayerUUIDs(spec, also)
	if !spec.ByAccount() {
		return
	}
	missing := func() []string {
		var out []string
		for _, name := range keptNames(spec) {
			if spec.PlayerUUIDs[strings.ToLower(name)] == "" {
				out = append(out, name)
			}
		}
		return out
	}
	if len(missing()) == 0 {
		return
	}
	if files != nil {
		if value, ok := s.gameProperty(ctx, files, "online-mode"); ok && strings.EqualFold(value, "false") {
			return
		}
		for _, list := range roleLists {
			players, err := s.readListFile(ctx, files, list)
			if err != nil {
				continue
			}
			fillFromGame(spec, players)
		}
	}
	if len(missing()) > 0 {
		if members, err := s.Store.Members(ctx, a.Org.ID); err == nil {
			saved, _ := s.savedLists(ctx, a.Org.ID)
			known := knownUUIDs(members, saved, defaultFloodgate)
			for _, name := range missing() {
				if uuid := known[strings.ToLower(name)]; javaUUID(uuid) {
					setPlayerUUID(spec, name, uuid)
				}
			}
		}
	}
	if !lookUp {
		return
	}
	var ask []string
	for _, name := range missing() {
		if !hasName(before, name) {
			ask = append(ask, name)
		}
	}
	if len(ask) == 0 {
		return
	}
	lookup, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	found, _, _ := s.minecraftProfiles(lookup, ask)
	for _, name := range ask {
		if acc, ok := found[strings.ToLower(name)]; ok && javaUUID(acc.UUID) {
			setPlayerUUID(spec, name, acc.UUID)
		}
	}
	tidyPlayerUUIDs(spec, also)
}

// fillFromGame takes the accounts of players a server's lists name, that
// it has none for, from one of the game's lists: the one the game put
// there by that name.
func fillFromGame(spec *avsysv1.MinecraftServerSpec, players []listedPlayer) map[string]string {
	filled := map[string]string{}
	for _, name := range keptNames(spec) {
		if spec.PlayerUUIDs[strings.ToLower(name)] != "" {
			continue
		}
		for _, p := range players {
			if strings.EqualFold(p.Name, name) && javaUUID(p.UUID) {
				setPlayerUUID(spec, name, p.UUID)
				filled[name] = p.UUID
				break
			}
		}
	}
	return filled
}

// followRenames gives players on one of the game's lists whose account a
// server's settings name the name they have there: the game keeps the name
// it had for them when they were put on, and the panel the one they have
// now. names are those the settings may name them by: their lists, and
// the notes of whom the panel put on them.
func followRenames(spec *avsysv1.MinecraftServerSpec, names []string, players []listedPlayer) []listedPlayer {
	if !spec.ByAccount() || len(spec.PlayerUUIDs) == 0 {
		return players
	}
	byUUID := map[string]string{}
	// The lists' own first: a note may still have a name from before.
	for _, name := range slices.Concat(keptNames(spec), names) {
		if uuid := bareUUID(spec.PlayerUUIDs[strings.ToLower(name)]); uuid != "" && byUUID[uuid] == "" {
			byUUID[uuid] = name
		}
	}
	out := slices.Clone(players)
	for i, p := range out {
		if name := byUUID[bareUUID(p.UUID)]; name != "" && !p.Bedrock {
			out[i].Name = name
		}
	}
	return out
}

// gameProperty is what a server's server.properties says of key, where its
// files can be reached now.
func (s *Server) gameProperty(ctx context.Context, mc *avsysv1.MinecraftServer, key string) (string, bool) {
	sc, err := s.workspaces.getNow(ctx, mc.Namespace, mc.Name)
	if err != nil {
		return "", false
	}
	f, err := sc.Open(path.Join(dataRoot, "server.properties"))
	if err != nil {
		return "", false
	}
	defer f.Close()
	return propertyIn(f, key)
}

// offlineFiles is whether a server's server.properties, in its files,
// turns online-mode off.
func offlineFiles(sc *sftp.Client) bool {
	f, err := sc.Open(path.Join(dataRoot, "server.properties"))
	if err != nil {
		return false
	}
	defer f.Close()
	value, ok := propertyIn(f, "online-mode")
	return ok && strings.EqualFold(value, "false")
}

// byAccount is whether a server's game goes by account, as its settings
// and its server.properties say.
func (s *Server) byAccount(ctx context.Context, mc *avsysv1.MinecraftServer) bool {
	if !mc.Spec.ByAccount() {
		return false
	}
	value, ok := s.gameProperty(ctx, mc, "online-mode")
	return !ok || !strings.EqualFold(value, "false")
}

// renameKept gives players a server's settings name by account the names
// their accounts have now (by UUID), in its lists and in the notes of whom
// the panel put on them. A name that another player in its lists has is
// left until that one is renamed too.
func renameKept(mc *avsysv1.MinecraftServer, names map[string]string) bool {
	spec := &mc.Spec
	changed := false
	for old, uuid := range spec.PlayerUUIDs {
		now := names[bareUUID(uuid)]
		if now == "" || strings.EqualFold(now, old) {
			continue
		}
		if other := spec.PlayerUUIDs[strings.ToLower(now)]; other != "" && bareUUID(other) != bareUUID(uuid) {
			continue
		}
		rename := func(list []string) []string {
			out := make([]string, 0, len(list))
			for _, n := range list {
				if strings.EqualFold(n, old) {
					n = now
				}
				if !slices.Contains(out, n) {
					out = append(out, n)
				}
			}
			return out
		}
		spec.Ops, spec.Whitelist = rename(spec.Ops), rename(spec.Whitelist)
		for _, list := range roleLists {
			if note := mc.Annotations[list.note]; note != "" {
				made := rename(splitNames(note))
				slices.Sort(made)
				mc.Annotations[list.note] = strings.Join(made, ",")
			}
		}
		delete(spec.PlayerUUIDs, old)
		spec.PlayerUUIDs[strings.ToLower(now)] = uuid
		changed = true
	}
	return changed
}

// refreshKeptNames brings players named in servers' own lists up to their
// current names, as refreshListNames does for saved lists, and out of the
// same budget: those not looked up for a while. Servers that are not
// running too: their names are given to them as they start.
func (s *Server) refreshKeptNames(ctx context.Context, servers []avsysv1.MinecraftServer, budget *int) {
	for i := range servers {
		mc := &servers[i]
		if !mc.Spec.ByAccount() || len(mc.Spec.PlayerUUIDs) == 0 {
			continue
		}
		renamed := map[string]string{}
		for _, name := range keptNames(&mc.Spec) {
			uuid := bareUUID(mc.Spec.PlayerUUIDs[strings.ToLower(name)])
			if uuid == "" {
				continue
			}
			// Looked up lately, for this server or another: by what was found.
			if v, ok := s.keptNameChecks.Load(uuid); ok && time.Since(v.(nameCheck).at) < listNamesEvery {
				if now := v.(nameCheck).name; now != "" && !strings.EqualFold(now, name) {
					renamed[uuid] = now
				}
				continue
			}
			if *budget <= 0 {
				continue
			}
			*budget--
			now, err := s.currentName(ctx, uuid)
			// One Mojang did not answer for is tried again in a few hours,
			// as the others.
			s.keptNameChecks.Store(uuid, nameCheck{at: time.Now(), name: now})
			if err != nil || strings.EqualFold(now, name) {
				continue
			}
			renamed[uuid] = now
		}
		if len(renamed) > 0 {
			if err := s.renameKeptOn(ctx, client.ObjectKeyFromObject(mc), renamed); err != nil {
				// Looked up again in a few hours.
				s.Log.Warn("could not rename players in a server's settings", "server", mc.Namespace+"/"+mc.Name, "error", err)
			}
		}
	}
}

// keptFillsPerLook is how many servers are looked at in one look for
// players their lists name with no account noted, and keptFillRetry how
// soon one whose files could not be reached is looked at again. One whose
// files were read is looked at again with the names (listNamesEvery).
const (
	keptFillsPerLook = 20
	keptFillRetry    = 10 * time.Minute
)

// missingUUIDs is the players a server's lists name by account that it has
// no account noted for.
func missingUUIDs(spec *avsysv1.MinecraftServerSpec) []string {
	if !spec.ByAccount() {
		return nil
	}
	var out []string
	for _, name := range keptNames(spec) {
		if spec.PlayerUUIDs[strings.ToLower(name)] == "" {
			out = append(out, name)
		}
	}
	return out
}

// fillKeptUUIDs gives players servers' lists name with no account noted,
// as on a server made before the panel noted them, their accounts, whether
// the server runs or not: from the game's own lists in its files, and from
// the accounts the panel knows. Never from Mojang by name: the name may be
// someone else's by now. One found nowhere is looked for again later.
// servers is updated with what is written, for the names to be followed.
func (s *Server) fillKeptUUIDs(ctx context.Context, servers []avsysv1.MinecraftServer) {
	budget := keptFillsPerLook
	for i := range servers {
		mc := &servers[i]
		// An archived server has no files to read until it is brought back.
		if len(missingUUIDs(&mc.Spec)) == 0 || controller.Archived(mc) {
			continue
		}
		key := client.ObjectKeyFromObject(mc)
		if next, ok := s.keptFills.Load(key.String()); ok && time.Now().Before(next.(time.Time)) {
			continue
		}
		if budget <= 0 {
			return
		}
		budget--
		// Whether the game goes by account is in its files too: without
		// them, nothing is filled.
		if _, err := s.workspaces.getNow(ctx, mc.Namespace, mc.Name); err != nil {
			s.keptFills.Store(key.String(), time.Now().Add(keptFillRetry))
			continue
		}
		s.keptFills.Store(key.String(), time.Now().Add(listNamesEvery))
		slug, ok := s.orgOfNamespace(mc.Namespace)
		if !ok {
			continue
		}
		org, err := s.Store.OrgBySlug(ctx, slug)
		if err != nil {
			continue
		}
		filled, err := s.fillKeptOn(ctx, key, org)
		if err != nil {
			s.Log.Warn("could not note the accounts of players in a server's settings", "server", key.String(), "error", err)
			continue
		}
		if filled != nil {
			servers[i] = *filled
		}
	}
}

// fillKeptOn fills one server's accounts, as fillKeptUUIDs does, over the
// server as it is now: a name taken off or added meanwhile stays so. It is
// the server as written, or nil where nothing was.
func (s *Server) fillKeptOn(ctx context.Context, key client.ObjectKey, org *store.Org) (*avsysv1.MinecraftServer, error) {
	lock := s.autoOps.lock(key)
	lock.Lock()
	defer lock.Unlock()
	for attempt := 1; ; attempt++ {
		mc := &avsysv1.MinecraftServer{}
		if err := s.readServer(ctx, key, mc); err != nil {
			return nil, client.IgnoreNotFound(err)
		}
		missing := missingUUIDs(&mc.Spec)
		if len(missing) == 0 {
			return nil, nil
		}
		found := mc.Spec.DeepCopy()
		s.fillPlayerUUIDs(ctx, &access{Org: org}, found, nil, mc, false)
		orig := mc.DeepCopy()
		filled := map[string]string{}
		for _, name := range missing {
			if uuid := found.PlayerUUIDs[strings.ToLower(name)]; uuid != "" {
				setPlayerUUID(&mc.Spec, name, uuid)
				filled[name] = mc.Spec.PlayerUUIDs[strings.ToLower(name)]
			}
		}
		if len(filled) == 0 {
			return nil, nil
		}
		err := s.Client.Patch(ctx, mc, client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{}))
		if apierrors.IsConflict(err) && attempt < 3 {
			continue
		}
		if err != nil {
			return nil, err
		}
		s.Log.Info("players in a server's settings were given their accounts", "server", key.String(), "players", filled, "still without", len(missing)-len(filled))
		return mc, nil
	}
}

// nameCheck is the name an account was found to have, and when: "" where
// Mojang could not say.
type nameCheck struct {
	at   time.Time
	name string
}

// readServer reads a server as the cluster has it now, not as the cache
// last saw it.
func (s *Server) readServer(ctx context.Context, key client.ObjectKey, mc *avsysv1.MinecraftServer) error {
	if s.Reader != nil {
		return s.Reader.Get(ctx, key, mc)
	}
	return s.Client.Get(ctx, key, mc)
}

// renameKeptOn renames players in a server's settings, by UUID, as
// renameKept does: with the server as it is now, not as it was read.
func (s *Server) renameKeptOn(ctx context.Context, key client.ObjectKey, names map[string]string) error {
	lock := s.autoOps.lock(key)
	lock.Lock()
	defer lock.Unlock()
	for attempt := 1; ; attempt++ {
		mc := &avsysv1.MinecraftServer{}
		if err := s.readServer(ctx, key, mc); err != nil {
			return client.IgnoreNotFound(err)
		}
		orig := mc.DeepCopy()
		if mc.Annotations == nil {
			mc.Annotations = map[string]string{}
		}
		before := slices.Concat(mc.Spec.Ops, mc.Spec.Whitelist)
		if !renameKept(mc, names) {
			return nil
		}
		err := s.Client.Patch(ctx, mc, client.MergeFromWithOptions(orig, client.MergeFromWithOptimisticLock{}))
		if apierrors.IsConflict(err) && attempt < 3 {
			continue
		}
		if err == nil {
			s.Log.Info("players in a server's settings were renamed", "server", key.String(), "before", before, "now", slices.Concat(mc.Spec.Ops, mc.Spec.Whitelist))
		}
		return err
	}
}

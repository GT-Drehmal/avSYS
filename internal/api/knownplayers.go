package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// The players an organization knows, offered as a player's name is typed:
// its members' Minecraft accounts, the players on its saved lists, and
// everyone who has joined any of its servers. Mojang has no search over
// every player, only a lookup of one exact name, which is made for a name
// none of these is.

// knownPlayer is a player an organization knows. A Bedrock player's name is
// their gamertag, as far as it is known, without Floodgate's prefix.
type knownPlayer struct {
	Name    string `json:"name"`
	UUID    string `json:"uuid,omitempty"`
	Bedrock bool   `json:"bedrock,omitempty"`
	// Lists are those of one server's lists they are on, where one was
	// asked about: "whitelist", "ops" and "banned".
	Lists []string `json:"lists,omitempty"`
}

// serverLists are the lists of players a server's game keeps that the
// console offers names from, by what the API calls each, and their files.
var serverLists = []struct{ key, file string }{
	{"whitelist", "whitelist.json"},
	{"ops", "ops.json"},
	{"banned", "banned-players.json"},
}

const (
	// joinedFor is how long who has joined a server is taken as read.
	joinedFor = 2 * time.Minute
	// joinedWait is how long a list of known players waits on a server
	// whose players have not been read yet; joinedRead bounds one read.
	joinedWait = 3 * time.Second
	joinedRead = 15 * time.Second
	// joinedRetry is how soon a server whose players could not be read is
	// tried again.
	joinedRetry = 20 * time.Second
	// userCache is the game's file of the players it has seen.
	userCache = "usercache.json"
)

// joinedPlayers remembers who has joined each server, as its usercache.json
// says, by namespace/name. One remembered for longer than joinedFor is still
// answered at once, and read again behind the answer.
type joinedPlayers struct {
	mu      sync.Mutex
	servers map[string]*joinedOn
}

type joinedOn struct {
	players []knownPlayer
	// at is when it was last read, or tried.
	at time.Time
	// reading is closed when the read under way is over; nil when none is.
	reading chan struct{}
}

// load is who has joined a server, reading them with read when what is
// remembered is old. A server never read is waited for, until ctx ends.
func (j *joinedPlayers) load(ctx context.Context, key string, read func(context.Context) ([]knownPlayer, error)) []knownPlayer {
	j.mu.Lock()
	if j.servers == nil {
		j.servers = map[string]*joinedOn{}
	}
	e := j.servers[key]
	if e == nil {
		e = &joinedOn{}
		j.servers[key] = e
	}
	if e.reading == nil && time.Since(e.at) >= joinedFor {
		done := make(chan struct{})
		e.reading = done
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), joinedRead)
			defer cancel()
			players, err := read(ctx)
			j.mu.Lock()
			defer j.mu.Unlock()
			// A read that failed keeps what was read before, and is tried
			// again sooner.
			e.at, e.reading = time.Now(), nil
			if err == nil {
				e.players = players
			} else {
				e.at = e.at.Add(joinedRetry - joinedFor)
			}
			close(done)
		}()
	}
	players, wait, never := e.players, e.reading, e.at.IsZero()
	j.mu.Unlock()
	if wait == nil || !never {
		return players
	}
	select {
	case <-wait:
	case <-ctx.Done():
		return nil
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	return e.players
}

// readJoined reads who has joined a server from its usercache.json. A
// workspace whose pod is not up is not waited for.
func (s *Server) readJoined(ctx context.Context, mc *avsysv1.MinecraftServer) ([]knownPlayer, error) {
	type result struct {
		players []knownPlayer
		err     error
	}
	done := make(chan result, 1)
	go func() {
		sc, err := s.workspaces.getNow(ctx, mc.Namespace, mc.Name)
		if err != nil {
			done <- result{err: err}
			return
		}
		f, err := sc.Open(path.Join(dataRoot, userCache))
		if errors.Is(err, fs.ErrNotExist) {
			done <- result{}
			return
		} else if err != nil {
			done <- result{err: err}
			return
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, 4<<20))
		if err != nil {
			done <- result{err: err}
			return
		}
		done <- result{players: parseUserCache(data)}
	}()
	// Reading a file there cannot be called off: it is not waited for past ctx.
	select {
	case r := <-done:
		return r.players, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// parseUserCache reads the players in a usercache.json, the latest first, as
// the game keeps them. What is not a player the game could have seen is left
// out: anyone with a shell on the server can write anything there.
func parseUserCache(data []byte) []knownPlayer {
	var entries []struct {
		Name string `json:"name"`
		UUID string `json:"uuid"`
	}
	if json.Unmarshal(data, &entries) != nil {
		return nil
	}
	out := make([]knownPlayer, 0, len(entries))
	for _, e := range entries {
		if p, ok := knownListed(listedPlayer{Name: e.Name, UUID: e.UUID}); ok {
			out = append(out, p)
		}
	}
	return out
}

// knownListed is a player on a server's list or in its files as the panel
// offers them: a Bedrock player by their gamertag.
func knownListed(p listedPlayer) (knownPlayer, bool) {
	if !listedNamePattern.MatchString(p.Name) || bareUUID(p.UUID) == "" {
		return knownPlayer{}, false
	}
	if bedrockListed(p) {
		return knownPlayer{Name: floodgate{}.gamertag(p.Name), UUID: p.UUID, Bedrock: true}, true
	}
	if !minecraftNamePattern.MatchString(p.Name) {
		return knownPlayer{}, false
	}
	return knownPlayer{Name: p.Name, UUID: p.UUID}, true
}

// knownPlayers is every player an organization knows, each once, by name:
// as its members and saved lists have them, whose names the panel keeps up
// with, and otherwise as its servers last saw them.
func (s *Server) knownPlayers(ctx context.Context, a *access) ([]knownPlayer, error) {
	members, err := s.Store.Members(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	lists, err := s.Store.PlayerLists(ctx, a.Org.ID)
	if err != nil {
		return nil, err
	}
	var servers avsysv1.MinecraftServerList
	if err := s.Client.List(ctx, &servers, client.InNamespace(a.Namespace)); err != nil {
		return nil, err
	}

	var out []knownPlayer
	seen := map[string]bool{}
	add := func(p knownPlayer) {
		key := bareUUID(p.UUID)
		if key == "" {
			key = "name:" + strings.ToLower(p.Name)
		}
		if p.Name == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, p)
	}
	for _, m := range members {
		for _, acc := range m.Minecraft {
			add(knownPlayer{Name: acc.Name, UUID: acc.UUID})
		}
		if len(m.Minecraft) == 0 && minecraftNamePattern.MatchString(m.MinecraftName) {
			add(knownPlayer{Name: m.MinecraftName, UUID: m.MinecraftUUID})
		}
	}
	for _, l := range lists {
		for _, p := range l.Players {
			add(knownPlayer{Name: p.Name, UUID: p.UUID, Bedrock: p.Bedrock()})
		}
	}
	// Those servers' own lists name by account, by the names the panel
	// keeps up with: the game's files have the names they had when added.
	for i := range servers.Items {
		spec := &servers.Items[i].Spec
		for _, name := range keptNames(spec) {
			if uuid := spec.PlayerUUID(name); uuid != "" {
				add(knownPlayer{Name: name, UUID: uuid})
			}
		}
	}
	// Who is on now, then who has joined: read from every server at once.
	joined := make([][]knownPlayer, len(servers.Items))
	ctx, cancel := context.WithTimeout(ctx, joinedWait)
	defer cancel()
	var wg sync.WaitGroup
	for i := range servers.Items {
		mc := &servers.Items[i]
		if mc.Status.Players != nil {
			for _, on := range mc.Status.Players.Sample {
				if p, ok := knownListed(listedPlayer{Name: on.Name, UUID: on.ID}); ok {
					add(p)
				}
			}
		}
		wg.Go(func() {
			joined[i] = s.joined.load(ctx, mc.Namespace+"/"+mc.Name, func(ctx context.Context) ([]knownPlayer, error) {
				return s.readJoined(ctx, mc)
			})
		})
	}
	wg.Wait()
	for _, players := range joined {
		for _, p := range players {
			add(p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	if out == nil {
		out = []knownPlayer{}
	}
	return out, nil
}

func (s *Server) listKnownPlayers(w http.ResponseWriter, r *http.Request, u *store.User) error {
	server := r.URL.Query().Get("server")
	min := store.RoleViewer
	if server != "" {
		// For the console, which operators have.
		min = store.RoleOperator
	}
	a, err := s.org(r, u, min)
	if err != nil {
		return err
	}
	players, err := s.knownPlayers(r.Context(), a)
	if err != nil {
		return err
	}
	if server != "" {
		mc := &avsysv1.MinecraftServer{}
		if err := s.Client.Get(r.Context(), client.ObjectKey{Namespace: a.Namespace, Name: server}, mc); err != nil {
			return err
		}
		players = withLists(players, s.readServerLists(r.Context(), mc))
	}
	writeJSON(w, http.StatusOK, players)
	return nil
}

// readServerLists reads who is on each of a server's lists from its files,
// which the game writes at each change: what cannot be read now is left
// out. A workspace whose pod is not up is not waited for.
func (s *Server) readServerLists(ctx context.Context, mc *avsysv1.MinecraftServer) map[string][]listedPlayer {
	ctx, cancel := context.WithTimeout(ctx, joinedWait)
	defer cancel()
	done := make(chan map[string][]listedPlayer, 1)
	go func() {
		out := map[string][]listedPlayer{}
		defer func() { done <- out }()
		sc, err := s.workspaces.getNow(ctx, mc.Namespace, mc.Name)
		if err != nil {
			return
		}
		for _, l := range serverLists {
			if players, err := listFile(sc, path.Join(dataRoot, l.file)); err == nil {
				out[l.key] = players
			}
		}
	}()
	// Reading a file there cannot be called off: it is not waited for past ctx.
	select {
	case out := <-done:
		return out
	case <-ctx.Done():
		return nil
	}
}

// withLists marks the players on each of a server's lists, by UUID or
// name, adding those on one who are not known otherwise.
func withLists(players []knownPlayer, lists map[string][]listedPlayer) []knownPlayer {
	for _, l := range serverLists {
		for _, lp := range lists[l.key] {
			p, ok := knownListed(lp)
			if !ok {
				// A list can have a name with no UUID, as the game's whitelist
				// of an offline server does: known by name.
				if !minecraftNamePattern.MatchString(lp.Name) {
					continue
				}
				p = knownPlayer{Name: lp.Name}
			}
			i := slices.IndexFunc(players, func(k knownPlayer) bool {
				if b := bareUUID(p.UUID); b != "" && bareUUID(k.UUID) == b {
					return true
				}
				return k.Bedrock == p.Bedrock && strings.EqualFold(k.Name, p.Name)
			})
			if i < 0 {
				players = append(players, p)
				i = len(players) - 1
			}
			if !slices.Contains(players[i].Lists, l.key) {
				players[i].Lists = append(players[i].Lists, l.key)
			}
		}
	}
	sort.SliceStable(players, func(i, j int) bool { return strings.ToLower(players[i].Name) < strings.ToLower(players[j].Name) })
	return players
}

// checkPlayerName says who has a Java name: a player the organization
// knows, or otherwise whoever Mojang says has it now.
func (s *Server) checkPlayerName(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, err := s.org(r, u, store.RoleViewer)
	if err != nil {
		return err
	}
	name := r.PathValue("name")
	if !minecraftNamePattern.MatchString(name) {
		return errBadRequest("%q is not a Minecraft username.", name)
	}
	known, err := s.knownPlayers(r.Context(), a)
	if err != nil {
		return err
	}
	for _, p := range known {
		if !p.Bedrock && strings.EqualFold(p.Name, name) {
			writeJSON(w, http.StatusOK, p)
			return nil
		}
	}
	account, err := s.minecraftProfile(r.Context(), name)
	var e *Error
	if errors.As(err, &e) && e.Code == "no_such_player" {
		return err
	} else if err != nil {
		return &Error{Status: http.StatusBadGateway, Code: "upstream", Message: "Mojang didn't answer."}
	}
	writeJSON(w, http.StatusOK, knownPlayer{Name: account.Name, UUID: account.UUID})
	return nil
}

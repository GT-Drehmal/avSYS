package backup

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestSnapshotFromResticJSON(t *testing.T) {
	const listed = `[{"time":"2026-10-12T01:11:04.5Z","hostname":"survival","id":"a8878ae3ffff",
	  "tags":["avsys","by=steve","loader=paper","trigger=manual","version=1.21.4","stray"],
	  "summary":{"total_bytes_processed":7000,"total_files_processed":12,"data_added_packed":1402}},
	 {"time":"2020-01-01T00:00:00Z","hostname":"old","id":"00000000aaaa","original":"11111111bbbb"}]`
	var raw []resticSnapshot
	if err := json.Unmarshal([]byte(listed), &raw); err != nil {
		t.Fatal(err)
	}
	got := raw[0].snapshot()
	want := Snapshot{
		ID: "a8878ae3ffff", Time: time.Date(2026, 10, 12, 1, 11, 4, 500000000, time.UTC),
		Server: "survival", Trigger: "manual", By: "steve", Version: "1.21.4", Loader: "paper",
		Size: 7000, Added: 1402, Files: 12,
		// One that was taken here is the first of its line.
		Lineage: "a8878ae3ffff",
	}
	if got != want {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	// A snapshot made by hand with plain restic still lists.
	plain := raw[1].snapshot()
	if plain.Server != "old" || plain.Trigger != TriggerManual || plain.Size != 0 {
		t.Errorf("snapshot without tags or summary: %+v", plain)
	}
	// A copy keeps the line of the one it was copied from.
	if plain.Lineage != "11111111bbbb" {
		t.Errorf("a copied snapshot's lineage is %q, want that of its original", plain.Lineage)
	}
	if plain.Whole || got.Whole {
		t.Error("a snapshot without the tag is taken as whole")
	}
	whole := resticSnapshot{ID: "b", Tags: []string{"avsys", "trigger=archive", "whole=yes"}}.snapshot()
	if !whole.Whole || !whole.KeepsHome() {
		t.Errorf("a whole snapshot's tag is not read: %+v", whole)
	}
}

func TestFollowReadsProgressAndErrors(t *testing.T) {
	var seen []Progress
	f := &follow{progress: func(p Progress) { seen = append(seen, p) }}
	for _, line := range []string{
		`{"message_type":"status","percent_done":0.25,"bytes_done":250,"total_bytes":1000}`,
		`{"message_type":"error","error":{"message":"permission denied"},"item":"/data/world/x"}`,
		`not json at all`,
		`{"message_type":"status","percent_done":0.5,"bytes_restored":500,"total_bytes":1000}`,
		`{"message_type":"summary","snapshot_id":"abc123"}`,
	} {
		f.line([]byte(line))
	}
	if len(seen) != 2 || seen[0] != (Progress{Percent: 25, Bytes: 250, Total: 1000}) || seen[1] != (Progress{Percent: 50, Bytes: 500, Total: 1000}) {
		t.Errorf("progress: %+v", seen)
	}
	if f.snapshotID != "abc123" {
		t.Errorf("snapshot id: %q", f.snapshotID)
	}
	err := f.failure("ignored stderr", errors.New("exit 1"))
	if err == nil || !strings.Contains(err.Error(), "/data/world/x: permission denied") {
		t.Errorf("failure: %v", err)
	}
}

func TestQuote(t *testing.T) {
	for in, want := range map[string]string{
		"plain":       `'plain'`,
		"two words":   `'two words'`,
		"it's":        `'it'\''s'`,
		"$(rm -rf /)": `'$(rm -rf /)'`,
	} {
		if got := quote(in); got != want {
			t.Errorf("quote(%q) = %s, want %s", in, got, want)
		}
	}
}

// workspace starts a real workspace container and connects to it the way the
// panel does. The test is skipped without Docker, restic, or the image named
// by AVSYS_TEST_WORKSPACE_IMAGE.
func workspace(t *testing.T) (*ssh.Client, *Manager) {
	t.Helper()
	image := os.Getenv("AVSYS_TEST_WORKSPACE_IMAGE")
	if image == "" {
		t.Skip("set AVSYS_TEST_WORKSPACE_IMAGE to a workspace image to run this")
	}
	for _, tool := range []string{"docker", "restic"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	keys := t.TempDir()
	if err := os.WriteFile(filepath.Join(keys, "authorized_keys"), ssh.MarshalAuthorizedKey(signer.PublicKey()), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(keys, 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("docker", "run", "-d", "--rm", "-u", "1000:1000",
		"-e", "AVSYS_SERVER=probe",
		"-v", keys+":/etc/avsys/keys:ro",
		"--tmpfs", "/data:uid=1000,gid=1000,exec",
		"-p", "127.0.0.1::2222", image).CombinedOutput()
	if err != nil {
		t.Fatalf("starting the workspace: %v: %s", err, out)
	}
	id := strings.TrimSpace(string(out))
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", id).Run() })

	port, err := exec.Command("docker", "port", id, "2222/tcp").Output()
	if err != nil {
		t.Fatal(err)
	}
	addr := strings.TrimSpace(strings.Split(string(port), "\n")[0])
	cfg := &ssh.ClientConfig{
		User: "mc", Auth: []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second,
	}
	var client *ssh.Client
	for attempt := 0; attempt < 40; attempt++ {
		if client, err = ssh.Dial("tcp", addr, cfg); err == nil {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("connecting to the workspace: %v", err)
	}
	t.Cleanup(func() { client.Close() })
	return client, &Manager{Dir: t.TempDir(), Restic: "restic", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

func sh(t *testing.T, ws *ssh.Client, command string) string {
	t.Helper()
	var out bytes.Buffer
	stderr, err := run(ws, command, nil, func(line []byte) { out.Write(line); out.WriteByte('\n') })
	if err != nil {
		t.Fatalf("%s: %v: %s", command, err, stderr)
	}
	return strings.TrimSpace(out.String())
}

func TestSnapshotAndRestoreThroughAWorkspace(t *testing.T) {
	ws, m := workspace(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	sh(t, ws, `mkdir -p /data/world /data/mods /data/.workspace /data/.cache /data/.avsys/import &&
		echo one > /data/world/level.dat && echo jar > /data/mods/a.jar &&
		echo history > /data/.workspace/.bash_history && echo cached > /data/.cache/x &&
		echo archive > /data/.avsys/import.archive && echo half > /data/.avsys/import/x &&
		echo parts > /data/.avsys/import.upload && echo id > /data/.avsys/import.upload.id`)

	if list, err := m.List(ctx, "alpha"); err != nil || len(list) != 0 {
		t.Fatalf("an organization with no repository: %v, %v", list, err)
	}

	var reported int
	record := map[string]any{"name": "probe", "spec": map[string]any{"version": "1.21.4"}}
	first, err := m.Snapshot(ctx, "alpha", ws, Meta{Server: "probe", Trigger: TriggerManual, By: "steve", Version: "1.21.4", Loader: "paper", Record: record},
		func(Progress) { reported++ })
	if err != nil {
		t.Fatalf("first snapshot: %v", err)
	}
	if first.Server != "probe" || first.Trigger != TriggerManual || first.By != "steve" || first.Version != "1.21.4" || first.Loader != "paper" || first.Files < 3 {
		t.Errorf("first snapshot: %+v", first)
	}

	// The record of the server is in the snapshot, readable without the workspace.
	stored, err := m.Record(ctx, "alpha", first.ID)
	if err != nil || !strings.Contains(string(stored), `"version": "1.21.4"`) {
		t.Errorf("stored record: %s, %v", stored, err)
	}
	// A prefix of the ID is enough, as long as it names one snapshot.
	if short, err := m.Get(ctx, "alpha", first.ID[:8]); err != nil || short.ID != first.ID {
		t.Errorf("lookup by prefix: %+v, %v", short, err)
	}
	if _, err := m.Get(ctx, "alpha", "deadbeef"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown snapshot: %v", err)
	}
	if _, err := m.Get(ctx, "alpha", "latest; rm -rf /"); !errors.Is(err, ErrNotFound) {
		t.Errorf("an ID that is not one: %v", err)
	}
	// Nothing is left listening in the workspace afterwards.
	if left := sh(t, ws, "ls /tmp/avsys | grep -c sock || true"); left != "0" {
		t.Errorf("%s sockets left behind", left)
	}

	// The world moves on, things appear and disappear, then a second snapshot.
	sh(t, ws, `echo two > /data/world/level.dat && echo stray > /data/world/stray.txt &&
		rm /data/mods/a.jar && mkdir /data/new && echo x > /data/new/f &&
		echo more >> /data/.workspace/.bash_history && echo outside > /tmp/outside.txt`)
	second, err := m.Snapshot(ctx, "alpha", ws, Meta{Server: "probe", Trigger: TriggerPreRestore, Record: record}, nil)
	if err != nil {
		t.Fatalf("second snapshot: %v", err)
	}
	list, err := m.List(ctx, "alpha")
	if err != nil || len(list) != 2 || list[0].ID != second.ID || list[1].ID != first.ID {
		t.Fatalf("list after two snapshots: %+v, %v", list, err)
	}
	if list[0].Trigger != TriggerPreRestore || list[0].By != "" {
		t.Errorf("second snapshot: %+v", list[0])
	}

	// Another organization sees none of this.
	if other, err := m.List(ctx, "beta"); err != nil || len(other) != 0 {
		t.Errorf("another organization's list: %v, %v", other, err)
	}

	if err := m.Restore(ctx, "alpha", ws, first.ID, nil); err != nil {
		t.Fatalf("restore: %v", err)
	}
	state := sh(t, ws, `cat /data/world/level.dat; cat /data/mods/a.jar;
		test -e /data/world/stray.txt && echo STRAY; test -e /data/new && echo NEWDIR;
		wc -l < /data/.workspace/.bash_history; cat /data/.cache/x; cat /tmp/outside.txt; test -x /bin/sh && echo shell;
		test -e /data/.avsys/import.archive && echo IMPORT; test -e /data/.avsys/import && echo STAGING;
		test -e /data/.avsys/import.upload && echo PARTS; test -e /data/.avsys/import.upload.id && echo PARTSID; true`)
	// An import's archive and staging are not saved, and a restore takes
	// them away: they are of an import the restore undoes.
	want := "one\njar\n2\ncached\noutside\nshell"
	if state != want {
		t.Errorf("after restore:\n%s\nwant:\n%s", state, want)
	}

	// Usage counts both snapshots and is not empty.
	usage, err := m.Usage(ctx, "alpha")
	if err != nil || usage.Snapshots != 2 || usage.Bytes == 0 {
		t.Errorf("usage: %+v, %v", usage, err)
	}

	// Only the panel removes a snapshot.
	if err := m.Delete(ctx, "alpha", second.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if list, _ := m.List(ctx, "alpha"); len(list) != 1 || list[0].ID != first.ID {
		t.Errorf("list after delete: %+v", list)
	}

	// Several go at once, or none does: one that is not there stops all of it.
	var more []string
	for _, line := range []string{"three", "four"} {
		sh(t, ws, `echo `+line+` > /data/world/level.dat`)
		snap, err := m.Snapshot(ctx, "alpha", ws, Meta{Server: "probe", Trigger: TriggerManual, Record: record}, nil)
		if err != nil {
			t.Fatalf("snapshot %s: %v", line, err)
		}
		more = append(more, snap.ID)
	}
	if err := m.DeleteMany(ctx, "alpha", append([]string{strings.Repeat("0", 64)}, more...)); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleting several with an unknown one among them: %v", err)
	}
	if list, _ := m.List(ctx, "alpha"); len(list) != 3 {
		t.Errorf("a refused delete removed something: %d snapshots left, want 3", len(list))
	}
	// One named twice is deleted once.
	if err := m.DeleteMany(ctx, "alpha", append(more, more[0])); err != nil {
		t.Fatalf("deleting several: %v", err)
	}
	if list, _ := m.List(ctx, "alpha"); len(list) != 1 || list[0].ID != first.ID {
		t.Errorf("list after deleting several: %+v", list)
	}
}

// A snapshot of one server can be put into another, which is how a deleted
// server is brought back and how a server is copied. The other server ends up
// with the snapshot's files and none of the first one's later changes, and
// the first is not touched.
func TestRestoreIntoAnotherServer(t *testing.T) {
	first, m := workspace(t)
	second, _ := workspace(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	sh(t, first, `mkdir -p /data/world /data/plugins /data/.workspace &&
		echo one > /data/world/level.dat && echo jar > /data/plugins/a.jar && chmod 600 /data/plugins/a.jar &&
		echo first > /data/.workspace/.bash_history`)
	snap, err := m.Snapshot(ctx, "alpha", first, Meta{Server: "probe", Trigger: TriggerManual, Record: map[string]any{"name": "probe"}}, nil)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	sh(t, first, `echo two > /data/world/level.dat`)

	// The new server's workspace has made itself at home before any files arrive.
	sh(t, second, `mkdir -p /data/.workspace && echo second > /data/.workspace/.bash_history`)
	var reported int
	if err := m.Restore(ctx, "alpha", second, snap.ID, func(Progress) { reported++ }); err != nil {
		t.Fatalf("restore into another server: %v", err)
	}
	got := sh(t, second, `cat /data/world/level.dat /data/plugins/a.jar; stat -c %a /data/plugins/a.jar;
		cat /data/.workspace/.bash_history; test -s /data/.avsys/snapshot.json && echo record`)
	if want := "one\njar\n600\nsecond\nrecord"; got != want {
		t.Errorf("the other server after the restore:\n%s\nwant:\n%s", got, want)
	}
	if still := sh(t, first, `cat /data/world/level.dat`); still != "two" {
		t.Errorf("the server the snapshot was taken of changed: %q", still)
	}
}

// state is everything a restore puts back of a server's files: each one's
// kind, size, modification time, permissions, owner, link target and
// contents.
const state = `cd /data && find . \( -path ./.workspace -o -path ./.cache \) -prune -o -printf '%p %y %s %T@ %m %U:%G %l\n' | sort &&
	find . \( -path ./.workspace -o -path ./.cache \) -prune -o -type f -print0 | sort -z | xargs -0 sha256sum`

// A server is put back to one snapshot again and again, as between rounds
// of an event, with a snapshot of each round taken first. Restores read and
// write only what changed, and snapshots after a restore read only what
// changed since: each restore is exact all the same, and so is each
// snapshot taken first.
func TestRestoreAgainAndAgain(t *testing.T) {
	ws, m := workspace(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	sh(t, ws, `mkdir -p /data/world/region /data/world/data /data/plugins /data/logs &&
		head -c 300000 /dev/urandom > /data/world/region/r.0.0.mca && head -c 200000 /dev/urandom > /data/world/region/r.1.0.mca &&
		echo level > /data/world/level.dat && echo map > /data/world/data/map_0.dat &&
		echo jar > /data/plugins/a.jar && echo other > /data/plugins/b.jar && chmod 600 /data/plugins/b.jar &&
		chmod 750 /data/plugins && echo kept > /data/keep.txt && echo old > /data/logs/latest.log`)
	start, err := m.Snapshot(ctx, "alpha", ws, Meta{Server: "probe", Trigger: TriggerManual}, nil)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	want := sh(t, ws, state)

	for round := 1; round <= 3; round++ {
		// A round of play. A region file is written over in place at the
		// same size, a file only has its permissions changed, one only its
		// time, and things appear, disappear and change kind.
		sh(t, ws, fmt.Sprintf(`cd /data &&
			dd if=/dev/urandom of=world/region/r.0.0.mca bs=1k count=8 seek=%d conv=notrunc status=none &&
			echo round %d >> world/level.dat && head -c 100000 /dev/urandom > world/region/r.%d.9.mca &&
			rm plugins/a.jar && chmod 644 plugins/b.jar && touch -d '2001-02-0%d 04:05:06' keep.txt &&
			rm -r world/data && echo now a file > world/data && mkdir -p world/new && echo x > world/new/f &&
			ln -sf level.dat world/link && echo round %d > logs/latest.log`, round*10, round, round, round, round))
		played := sh(t, ws, state)
		if played == want {
			t.Fatalf("round %d changed nothing", round)
		}
		before, err := m.Snapshot(ctx, "alpha", ws, Meta{Server: "probe", Trigger: TriggerPreRestore}, nil)
		if err != nil {
			t.Fatalf("round %d: snapshot first: %v", round, err)
		}
		// The region file nobody played in, the plugin whose permissions
		// alone changed and the record were not read again, although the
		// restore before set all of their times.
		out, err := m.restic(ctx, "alpha", "snapshots", "--json", "--no-lock", before.ID)
		var summary []struct {
			Summary struct {
				Unmodified int `json:"files_unmodified"`
			} `json:"summary"`
		}
		if err != nil || json.Unmarshal(out, &summary) != nil || len(summary) != 1 {
			t.Fatalf("round %d: reading the snapshot: %v: %s", round, err, out)
		}
		if summary[0].Summary.Unmodified != 3 {
			t.Errorf("round %d: %d files were taken as unchanged, want 3", round, summary[0].Summary.Unmodified)
		}
		if err := m.Restore(ctx, "alpha", ws, start.ID, nil); err != nil {
			t.Fatalf("round %d: restore: %v", round, err)
		}
		if got := sh(t, ws, state); got != want {
			t.Fatalf("round %d: after the restore:\n%s\nwant:\n%s", round, got, want)
		}
		// The snapshot taken first has the round as it was: putting it
		// back undoes the restore exactly.
		if err := m.Restore(ctx, "alpha", ws, before.ID, nil); err != nil {
			t.Fatalf("round %d: undo: %v", round, err)
		}
		if got := sh(t, ws, state); got != played {
			t.Fatalf("round %d: after undoing the restore:\n%s\nwant:\n%s", round, got, played)
		}
		if err := m.Restore(ctx, "alpha", ws, start.ID, nil); err != nil {
			t.Fatalf("round %d: restore again: %v", round, err)
		}
		if got := sh(t, ws, state); got != want {
			t.Fatalf("round %d: after restoring again:\n%s\nwant:\n%s", round, got, want)
		}
	}
}

// A world kept as its own files by the panel is put back in a server's
// workspace, in a folder of its own emptied first, its files the
// workspace's own, and nothing else of the server's touched.
func TestRestoreFoldersIntoAWorkspace(t *testing.T) {
	ws, m := workspace(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"data/world/level.dat":              "a world\n",
		"data/world/region/r.0.0.mca":       "land\n",
		"data/world_nether/DIM-1/r.0.0.mca": "fire\n",
	})
	kept, err := m.KeepFolders(ctx, "alpha", dir, []string{"data/world", "data/world_nether"}, "world-w1", "owner")
	if err != nil {
		t.Fatalf("keep: %v", err)
	}
	sh(t, ws, `mkdir -p /data/world /data/.avsys/import/old && echo mine > /data/world/level.dat && echo stale > /data/.avsys/import/old/f`)
	var reported int
	if err := m.RestoreFolders(ctx, "alpha", ws, kept.ID, "/data", "/data/.avsys/import", func(Progress) { reported++ }); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got := sh(t, ws, `cat /data/.avsys/import/world/level.dat /data/.avsys/import/world/region/r.0.0.mca /data/.avsys/import/world_nether/DIM-1/r.0.0.mca;
		test -e /data/.avsys/import/old && echo STALE; cat /data/world/level.dat; stat -c %u /data/.avsys/import/world/level.dat; true`)
	if want := "a world\nland\nfire\nmine\n1000"; got != want {
		t.Errorf("after putting it back:\n%s\nwant:\n%s", got, want)
	}
	for _, target := range []string{"/tmp/elsewhere", "/data", "/data/../etc"} {
		if err := m.RestoreFolders(ctx, "alpha", ws, kept.ID, "/data", target, nil); err == nil {
			t.Errorf("put back into %s", target)
		}
	}
}

// What a workspace is given can be added to and read, never deleted from,
// even by someone who has the repository password.
func TestAWorkspaceCannotDeleteSnapshots(t *testing.T) {
	ws, m := workspace(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	sh(t, ws, "mkdir -p /data/world && echo one > /data/world/level.dat")
	snap, err := m.Snapshot(ctx, "alpha", ws, Meta{Server: "probe", Trigger: TriggerManual, Record: map[string]any{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := m.password("alpha")
	if err != nil {
		t.Fatal(err)
	}
	socket, stop, err := m.serve(ws, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	for _, attempt := range [][]string{
		{"forget", snap.ID},
		{"forget", "--prune", snap.ID},
	} {
		stderr, err := run(ws, resticIn(socket, attempt...), strings.NewReader(secret+"\n"), nil)
		if err == nil {
			t.Errorf("restic %s through the workspace succeeded: %s", strings.Join(attempt, " "), stderr)
		}
	}
	// Nor by speaking to the repository directly, without restic: neither
	// removing a snapshot nor writing over one.
	for _, request := range []string{"-X DELETE", "-X POST --data-binary junk"} {
		code := sh(t, ws, "curl -s -o /dev/null -w '%{http_code}' --unix-socket "+quote(socket)+" "+request+" http://repository/snapshots/"+snap.ID)
		if code != "403" {
			t.Errorf("curl %s on a snapshot: HTTP %s, want 403", request, code)
		}
	}
	// Reading still works, which is what a restore needs.
	if _, err := run(ws, resticIn(socket, "snapshots", "--json"), strings.NewReader(secret+"\n"), nil); err != nil {
		t.Errorf("listing through the workspace: %v", err)
	}
	if list, err := m.List(ctx, "alpha"); err != nil || len(list) != 1 || list[0].ID != snap.ID {
		t.Errorf("the snapshot did not survive: %+v, %v", list, err)
	}
	// Whatever those attempts left locked must not get in the panel's way.
	if _, err := m.Usage(ctx, "alpha"); err != nil {
		t.Errorf("usage after the attempts: %v", err)
	}
}

// A snapshot that finishes while a delete is waiting for the repository must
// not wait on that delete, which is itself waiting on the snapshot.
func TestSnapshotFinishesWhileADeleteWaits(t *testing.T) {
	ws, m := workspace(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	sh(t, ws, "mkdir -p /data/world && echo one > /data/world/level.dat")
	old, err := m.Snapshot(ctx, "alpha", ws, Meta{Server: "probe", Trigger: TriggerManual, Record: map[string]any{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Enough new data that restic reports progress along the way.
	sh(t, ws, "head -c 60000000 /dev/urandom > /data/world/region.bin")

	type result struct {
		what string
		err  error
	}
	done := make(chan result, 2)
	started := make(chan struct{})
	go func() {
		var once sync.Once
		_, err := m.Snapshot(ctx, "alpha", ws, Meta{Server: "probe", Trigger: TriggerManual, Record: map[string]any{}}, func(Progress) {
			// Holding up the first report holds the snapshot open, with the
			// repository in use, for long enough that the delete below is
			// certainly waiting for it by the time the snapshot wraps up.
			once.Do(func() {
				close(started)
				time.Sleep(4 * time.Second)
			})
		})
		done <- result{"snapshot", err}
	}()
	select {
	case <-started:
	case <-time.After(time.Minute):
		t.Fatal("the snapshot never reported progress")
	}
	go func() { done <- result{"delete", m.Delete(ctx, "alpha", old.ID)} }()

	for range 2 {
		select {
		case r := <-done:
			if r.err != nil {
				t.Errorf("%s: %v", r.what, r.err)
			}
		case <-time.After(45 * time.Second):
			t.Fatal("the snapshot and the delete are waiting on each other")
		}
	}
	if list, err := m.List(ctx, "alpha"); err != nil || len(list) != 1 || list[0].ID == old.ID {
		t.Errorf("after both: %+v, %v", list, err)
	}
}

// An incomplete snapshot whose removal failed is never listed, as if it were
// a good one, and is removed after the next snapshot.
func TestARejectedSnapshotIsHiddenAndRemovedLater(t *testing.T) {
	ws, m := workspace(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	sh(t, ws, `mkdir -p /data/world && echo fine > /data/world/level.dat`)
	bad, err := m.Snapshot(ctx, "alpha", ws, Meta{Server: "probe", Trigger: TriggerManual, Record: map[string]any{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// As when it was found incomplete and its removal failed.
	if err := m.reject("alpha", bad.ID, false); err != nil {
		t.Fatal(err)
	}
	if list, err := m.List(ctx, "alpha"); err != nil || len(list) != 0 {
		t.Errorf("a rejected snapshot is listed: %+v, %v", list, err)
	}
	if _, err := m.Get(ctx, "alpha", bad.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a rejected snapshot is found: %v", err)
	}
	good, err := m.Snapshot(ctx, "alpha", ws, Meta{Server: "probe", Trigger: TriggerManual, Record: map[string]any{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	all, err := m.listAll(ctx, "alpha")
	if err != nil || len(all) != 1 || all[0].ID != good.ID {
		t.Errorf("after the next snapshot: %+v, %v; want only %s", all, err, good.ID)
	}
	if _, err := os.Stat(m.rejectedFile("alpha")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the rejected snapshot is still noted: %v", err)
	}
}

// Retention never weighs a rejected snapshot with the good ones, where it
// could be kept in place of one: it is removed first.
func TestRetentionRemovesRejectedFirst(t *testing.T) {
	ws, m := workspace(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	sh(t, ws, `mkdir -p /data/world && echo one > /data/world/level.dat`)
	bad, err := m.Snapshot(ctx, "alpha", ws, Meta{Server: "probe", Trigger: TriggerScheduled, Record: map[string]any{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sh(t, ws, `echo two > /data/world/level.dat`)
	good, err := m.Snapshot(ctx, "alpha", ws, Meta{Server: "probe", Trigger: TriggerScheduled, Record: map[string]any{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// As when the first was found incomplete and its removal failed.
	if err := m.reject("alpha", bad.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Forget(ctx, "alpha", "probe", Keep{Daily: 1}, nil); err != nil {
		t.Fatal(err)
	}
	all, err := m.listAll(ctx, "alpha")
	if err != nil || len(all) != 1 || all[0].ID != good.ID {
		t.Errorf("after retention: %+v, %v; want only %s", all, err, good.ID)
	}
	if left, err := m.rejected("alpha"); err != nil || len(left) != 0 {
		t.Errorf("the rejected snapshot is still noted: %v %v", left, err)
	}
}

// A list of rejected snapshots that cannot be read is not taken for an empty
// one: nothing is listed from it, and it is not written over.
func TestRejectedFileUnreadable(t *testing.T) {
	m := &Manager{Dir: t.TempDir()}
	// A directory where the file would be cannot be read as one.
	if err := os.Mkdir(m.rejectedFile("alpha"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := m.rejected("alpha"); err == nil {
		t.Errorf("read as %v", got)
	}
	if err := m.reject("alpha", "aaaa1111", false); err == nil {
		t.Error("written over")
	}
	if fi, err := os.Stat(m.rejectedFile("alpha")); err != nil || !fi.IsDir() {
		t.Errorf("what was there is gone: %v", err)
	}
}

func TestRejectedFile(t *testing.T) {
	m := &Manager{Dir: t.TempDir()}
	for _, id := range []string{"aaaa1111", "bbbb2222", "aaaa1111"} {
		if err := m.reject("alpha", id, false); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := m.rejected("alpha"); err != nil || len(got) != 2 || !got["aaaa1111"] || !got["bbbb2222"] {
		t.Errorf("rejected: %v %v", got, err)
	}
	if got, err := m.rejected("beta"); err != nil || len(got) != 0 {
		t.Errorf("another organization's: %v %v", got, err)
	}
	for _, id := range []string{"aaaa1111", "bbbb2222"} {
		if err := m.reject("alpha", id, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(m.rejectedFile("alpha")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("an empty list is left as a file: %v", err)
	}
}

// A snapshot that could not read every file is not kept. Restoring one would
// delete the files it had missed.
func TestAnIncompleteSnapshotIsDiscarded(t *testing.T) {
	ws, m := workspace(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	sh(t, ws, `mkdir -p /data/world && echo fine > /data/world/level.dat &&
		echo secret > /data/world/unreadable.dat && chmod 000 /data/world/unreadable.dat`)
	snap, err := m.Snapshot(ctx, "alpha", ws, Meta{Server: "probe", Trigger: TriggerManual, Record: map[string]any{}}, nil)
	if !errors.Is(err, ErrIncomplete) {
		t.Fatalf("snapshot with an unreadable file: %+v, %v; want ErrIncomplete", snap, err)
	}
	if !strings.Contains(err.Error(), "unreadable.dat") {
		t.Errorf("the error does not name the file: %v", err)
	}
	if list, err := m.List(ctx, "alpha"); err != nil || len(list) != 0 {
		t.Errorf("an incomplete snapshot was kept: %+v, %v", list, err)
	}

	// Once the file can be read, the snapshot is taken and holds it.
	sh(t, ws, "chmod 600 /data/world/unreadable.dat")
	whole, err := m.Snapshot(ctx, "alpha", ws, Meta{Server: "probe", Trigger: TriggerManual, Record: map[string]any{}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sh(t, ws, "rm /data/world/unreadable.dat")
	if err := m.Restore(ctx, "alpha", ws, whole.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := sh(t, ws, "cat /data/world/unreadable.dat"); got != "secret" {
		t.Errorf("after restoring the whole snapshot: %q", got)
	}
}

// Whether an organization has snapshots is "unknown", not "none", whenever
// something is there that cannot be read.
func TestHolds(t *testing.T) {
	ctx := context.Background()
	m := &Manager{Dir: t.TempDir(), Restic: "restic-is-not-installed", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	check := func(org string, wantCount int, wantKnown bool) {
		t.Helper()
		if count, known := m.Holds(ctx, org); count != wantCount || known != wantKnown {
			t.Errorf("Holds(%s) = %d, %v; want %d, %v", org, count, known, wantCount, wantKnown)
		}
	}
	write := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	check("nothing-there", 0, true)

	if err := os.MkdirAll(filepath.Join(m.Dir, "empty-directory"), 0o700); err != nil {
		t.Fatal(err)
	}
	check("empty-directory", 0, true)

	// A repository this panel has no restic to read.
	write(filepath.Join(m.Dir, "unreadable", "config"))
	check("unreadable", 0, false)

	// One that lost its configuration but still has data in it.
	write(filepath.Join(m.Dir, "damaged", "data", "ab", "abcdef"))
	check("damaged", 0, false)

	// A password with no repository beside it.
	write(filepath.Join(m.Dir, "key-only.key"))
	check("key-only", 0, false)
}

// A scheduled snapshot of a server whose files are as its newest snapshot
// has them is not taken, so a server that is not being played on does not
// collect a copy a day. One asked for by hand always is.
func TestScheduledSnapshotsSkipWhatHasNotChanged(t *testing.T) {
	ws, m := workspace(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	sh(t, ws, `mkdir -p /data/world && echo one > /data/world/level.dat`)

	record := map[string]any{"server": "probe", "spec": map[string]any{"version": "1.21.4"}}
	scheduled := Meta{Server: "probe", Trigger: TriggerScheduled, Record: record, SkipUnchanged: true}
	count := func() int {
		t.Helper()
		list, err := m.List(ctx, "alpha")
		if err != nil {
			t.Fatal(err)
		}
		return len(list)
	}

	if _, err := m.Snapshot(ctx, "alpha", ws, scheduled, nil); err != nil {
		t.Fatalf("the first scheduled snapshot: %v", err)
	}
	written := sh(t, ws, `stat -c %Y /data/.avsys/snapshot.json`)
	time.Sleep(1100 * time.Millisecond)
	if _, err := m.Snapshot(ctx, "alpha", ws, scheduled, nil); !errors.Is(err, ErrUnchanged) {
		t.Fatalf("a second scheduled snapshot of the same files: %v, want ErrUnchanged", err)
	}
	if count() != 1 {
		t.Errorf("%d snapshots after one that was skipped, want 1", count())
	}
	if again := sh(t, ws, `stat -c %Y /data/.avsys/snapshot.json; ls /data/.avsys`); again != written+"\nsnapshot.json" {
		t.Errorf("the record was written again although it says nothing new: %q, first written at %s", again, written)
	}

	// Asked for by hand, there is a snapshot whether anything changed or not.
	if _, err := m.Snapshot(ctx, "alpha", ws, Meta{Server: "probe", Trigger: TriggerManual, Record: record}, nil); err != nil {
		t.Fatalf("a manual snapshot of unchanged files: %v", err)
	}
	// And the scheduled one is measured against that, the newest of any kind.
	if _, err := m.Snapshot(ctx, "alpha", ws, scheduled, nil); !errors.Is(err, ErrUnchanged) {
		t.Errorf("a scheduled snapshot straight after a manual one: %v, want ErrUnchanged", err)
	}

	sh(t, ws, `echo two > /data/world/level.dat`)
	changed, err := m.Snapshot(ctx, "alpha", ws, scheduled, nil)
	if err != nil || changed.Trigger != TriggerScheduled {
		t.Fatalf("a scheduled snapshot after a file changed: %+v, %v", changed, err)
	}
	// A changed setting is a change too: it is in the record.
	scheduled.Record = map[string]any{"server": "probe", "spec": map[string]any{"version": "1.21.5"}}
	if _, err := m.Snapshot(ctx, "alpha", ws, scheduled, nil); err != nil {
		t.Errorf("a scheduled snapshot after a setting changed: %v", err)
	}
	if count() != 4 {
		t.Errorf("%d snapshots in all, want 4", count())
	}
}

// A snapshot in the bin is not one anyone has: the files are measured against
// the newest that is not, and with all of them in the bin a snapshot is taken
// whatever changed. Otherwise emptying the bin would leave nothing of the
// files as they are, or a copy made from an older state.
func TestUnchangedLooksPastTheBin(t *testing.T) {
	ws, m := workspace(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	sh(t, ws, `mkdir -p /data/world && echo one > /data/world/level.dat`)
	record := map[string]any{"server": "probe"}
	scheduled := Meta{Server: "probe", Trigger: TriggerScheduled, Record: record, SkipUnchanged: true}
	one, err := m.Snapshot(ctx, "alpha", ws, scheduled, nil)
	if err != nil {
		t.Fatal(err)
	}
	sh(t, ws, `echo two > /data/world/level.dat`)
	two, err := m.Snapshot(ctx, "alpha", ws, scheduled, nil)
	if err != nil {
		t.Fatal(err)
	}
	// The files are as the second has them, which someone deleted.
	if _, err := m.Bin(ctx, "alpha", []string{two.ID}, "steve", time.Now()); err != nil {
		t.Fatal(err)
	}
	three, err := m.Snapshot(ctx, "alpha", ws, scheduled, nil)
	if err != nil {
		t.Fatalf("with the newest in the bin and the files as it has them: %v, want a snapshot", err)
	}
	if _, err := m.Snapshot(ctx, "alpha", ws, scheduled, nil); !errors.Is(err, ErrUnchanged) {
		t.Errorf("straight after: %v, want ErrUnchanged", err)
	}
	// All of them in the bin: one is taken, unchanged or not.
	if _, err := m.Bin(ctx, "alpha", []string{one.ID, three.ID}, "steve", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Snapshot(ctx, "alpha", ws, scheduled, nil); err != nil {
		t.Errorf("with every one in the bin: %v, want a snapshot", err)
	}
}

// Retention removes scheduled snapshots of one server that have outlived the
// policy, and nothing else: not what someone took by hand, not an undo point,
// not another server's.
func TestForgetKeepsWhatThePolicySays(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	m := &Manager{Dir: t.TempDir(), Restic: "restic", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := m.ensure(ctx, "alpha"); err != nil {
		t.Fatal(err)
	}
	files := t.TempDir()
	take := func(server, trigger, when string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(files, "level.dat"), []byte(server+trigger+when), 0o644); err != nil {
			t.Fatal(err)
		}
		out, err := exec.Command("restic", "--repo", m.repoDir("alpha"), "--password-file", m.keyFile("alpha"),
			"backup", files, "--host", server, "--tag", "avsys", "--tag", "trigger="+trigger, "--time", when).CombinedOutput()
		if err != nil {
			t.Fatalf("taking a snapshot dated %s: %v: %s", when, err, out)
		}
	}
	for day := 1; day <= 10; day++ {
		take("probe", TriggerScheduled, time.Date(2026, 9, day, 4, 0, 0, 0, time.UTC).Format("2006-01-02 15:04:05"))
	}
	take("probe", TriggerManual, "2026-09-02 12:00:00")
	take("probe", TriggerPreRestore, "2026-09-03 12:00:00")
	take("other", TriggerScheduled, "2026-09-01 04:00:00")

	if _, err := m.Forget(ctx, "alpha", "probe", Keep{}, nil); err == nil {
		t.Fatal("a policy that keeps nothing was carried out")
	}
	// Asking which rule keeps what changes nothing, and names only the
	// scheduled snapshots of that server that the policy keeps.
	before, err := m.List(ctx, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	rulesFor, err := m.Kept(ctx, "alpha", "probe", Keep{Daily: 3, Monthly: 1})
	if err != nil {
		t.Fatalf("which rules keep what: %v", err)
	}
	var why []string
	for _, snap := range before {
		if rules, ok := rulesFor[snap.ID]; ok {
			why = append(why, snap.Server+" "+snap.Trigger+" "+snap.Time.UTC().Format("01-02")+" "+strings.Join(rules, "+"))
		}
	}
	if want := []string{"probe scheduled 09-10 daily+monthly", "probe scheduled 09-09 daily", "probe scheduled 09-08 daily"}; !reflect.DeepEqual(why, want) {
		t.Errorf("kept by the policy:\n%v\nwant:\n%v", why, want)
	}
	if after, _ := m.List(ctx, "alpha"); len(after) != len(before) {
		t.Errorf("asking removed something: %d snapshots, then %d", len(before), len(after))
	}
	if _, err := m.Kept(ctx, "alpha", "probe", Keep{}); err == nil {
		t.Error("a policy that keeps nothing was answered for")
	}

	// One spared, as a named one is, is kept besides what the policy keeps.
	spared := map[string]bool{}
	for _, snap := range before {
		if snap.Server == "probe" && snap.Trigger == TriggerScheduled && snap.Time.UTC().Day() == 5 {
			spared[snap.ID] = true
		}
	}
	if len(spared) != 1 {
		t.Fatalf("spared: %v", spared)
	}
	spare := func() (map[string]bool, error) { return spared, nil }
	// Which are spared not known, nothing goes.
	if removed, err := m.Forget(ctx, "alpha", "probe", Keep{Daily: 3}, func() (map[string]bool, error) { return nil, errors.New("unreadable") }); err == nil || removed != 0 {
		t.Fatalf("forget without knowing what is spared: removed %d, %v", removed, err)
	}
	removed, err := m.Forget(ctx, "alpha", "probe", Keep{Daily: 3}, spare)
	if err != nil || removed != 6 {
		t.Fatalf("forget keeping three days: removed %d, %v; want 6", removed, err)
	}
	if err := m.Prune(ctx, "alpha"); err != nil {
		t.Fatalf("prune: %v", err)
	}
	list, err := m.List(ctx, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, snap := range list {
		kept = append(kept, snap.Server+" "+snap.Trigger+" "+snap.Time.UTC().Format("01-02"))
	}
	want := []string{
		"probe scheduled 09-10", "probe scheduled 09-09", "probe scheduled 09-08",
		"probe scheduled 09-05", "probe pre-restore 09-03", "probe manual 09-02", "other scheduled 09-01",
	}
	if strings.Join(kept, ", ") != strings.Join(want, ", ") {
		t.Errorf("kept:\n %s\nwant:\n %s", strings.Join(kept, "\n "), strings.Join(want, "\n "))
	}
	// Nothing more to remove the second time.
	if removed, err := m.Forget(ctx, "alpha", "probe", Keep{Daily: 3, Weekly: 4, Monthly: 12, Yearly: 2}, spare); err != nil || removed != 0 {
		t.Errorf("forget again: removed %d, %v; want 0", removed, err)
	}
	// Spared while it is held, as a snapshot is named, a forget waiting
	// meanwhile sees it spared.
	var mu sync.Mutex
	later := map[string]bool{}
	var id string
	for k := range spared {
		id = k
	}
	done := make(chan int)
	err = m.Held(ctx, "alpha", id[:8], func(snap *Snapshot) error {
		go func() {
			n, _ := m.Forget(ctx, "alpha", "probe", Keep{Daily: 3}, func() (map[string]bool, error) {
				mu.Lock()
				defer mu.Unlock()
				return maps.Clone(later), nil
			})
			done <- n
		}()
		select {
		case <-done:
			t.Error("a forget ran while a snapshot was held")
		case <-time.After(500 * time.Millisecond):
		}
		mu.Lock()
		later[snap.ID] = true
		mu.Unlock()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := <-done; n != 0 {
		t.Errorf("spared while held, removed: %d", n)
	}
	if err := m.Held(ctx, "alpha", "ffffffff", func(*Snapshot) error { return nil }); !errors.Is(err, ErrNotFound) {
		t.Errorf("holding one that is not there: %v", err)
	}
	// No longer spared, it goes as the policy says.
	if removed, err := m.Forget(ctx, "alpha", "probe", Keep{Daily: 3}, nil); err != nil || removed != 1 {
		t.Errorf("forget once it is no longer spared: removed %d, %v; want 1", removed, err)
	}
	// A server with no snapshots, or an organization with no repository, is nothing to do.
	if removed, err := m.Forget(ctx, "alpha", "nobody", Keep{Daily: 1}, nil); err != nil || removed != 0 {
		t.Errorf("forget for a server with no snapshots: %d, %v", removed, err)
	}
	if removed, err := m.Forget(ctx, "beta", "probe", Keep{Daily: 1}, nil); err != nil || removed != 0 {
		t.Errorf("forget in an organization with no repository: %d, %v", removed, err)
	}
}

// One file can be read out of a snapshot; one it does not have is nothing,
// and one larger than asked for is refused.
func TestFile(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	m := &Manager{Dir: t.TempDir(), Restic: "restic", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := m.ensure(ctx, "alpha"); err != nil {
		t.Fatal(err)
	}
	files := t.TempDir()
	if err := os.WriteFile(filepath.Join(files, "server-icon.png"), []byte("a picture"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("restic", "--repo", m.repoDir("alpha"), "--password-file", m.keyFile("alpha"),
		"backup", files, "--host", "probe", "--tag", "avsys", "--tag", "trigger=manual").CombinedOutput(); err != nil {
		t.Fatalf("taking a snapshot: %v: %s", err, out)
	}
	list, err := m.List(ctx, "alpha")
	if err != nil || len(list) != 1 {
		t.Fatalf("listing: %v %v", list, err)
	}
	id := list[0].ID

	if got, err := m.File(ctx, "alpha", id, filepath.Join(files, "server-icon.png"), 100); err != nil || string(got) != "a picture" {
		t.Errorf("a file it has: %q %v", got, err)
	}
	if got, err := m.File(ctx, "alpha", id, filepath.Join(files, "nothing.png"), 100); err != nil || got != nil {
		t.Errorf("a file it does not have: %q %v", got, err)
	}
	if _, err := m.File(ctx, "alpha", id, filepath.Join(files, "server-icon.png"), 4); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a file larger than asked for: %v", err)
	}
	if _, err := m.File(ctx, "alpha", "deadbeef", filepath.Join(files, "server-icon.png"), 100); !errors.Is(err, ErrNotFound) {
		t.Errorf("a snapshot that is not there: %v", err)
	}
}

// A whole snapshot, which carries a server to another node, takes the
// workspace's home along, leaving out only caches.
func TestWholeKeepsTheWorkspaceHome(t *testing.T) {
	for _, path := range exclusions(true) {
		if path == "/.workspace" {
			t.Error("a whole snapshot leaves out the workspace's home")
		}
	}
	found := false
	for _, path := range exclusions(false) {
		found = found || path == "/.workspace"
	}
	if !found {
		t.Error("an ordinary snapshot takes the workspace's home")
	}
}

// A copy made for a template refers to the same files under the template's
// host, as a template's version, dated now. It has a lineage of its own: the
// original's removal is not noted as its, and the other way round.
func TestCopyAs(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	m := &Manager{Dir: t.TempDir(), Restic: "restic", Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Offsite: &Offsite{Repository: filepath.Join(t.TempDir(), "far"), Password: "kept-by-the-operator"}}
	if err := m.ensure(ctx, "alpha"); err != nil {
		t.Fatal(err)
	}
	files := t.TempDir()
	if err := os.WriteFile(filepath.Join(files, "level.dat"), []byte("a world"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("restic", "--repo", m.repoDir("alpha"), "--password-file", m.keyFile("alpha"),
		"backup", files, "--host", "survival", "--tag", "avsys", "--tag", "trigger=manual", "--tag", "by=alex", "--tag", "version=1.21.4", "--time", "2026-09-01 04:00:00").CombinedOutput()
	if err != nil {
		t.Fatalf("taking a snapshot: %v: %s", err, out)
	}
	list, err := m.List(ctx, "alpha")
	if err != nil || len(list) != 1 {
		t.Fatalf("snapshots: %v, %v", list, err)
	}
	src := list[0]

	before := time.Now().Add(-time.Second)
	made, err := m.CopyAs(ctx, "alpha", src.ID, "template-t1", "owner")
	if err != nil {
		t.Fatalf("copy: %v", err)
	}
	if made.Server != "template-t1" || made.Trigger != TriggerTemplate || made.By != "owner" || made.Version != "1.21.4" || made.Size != src.Size {
		t.Errorf("the copy is %+v", made)
	}
	if made.Time.Before(before) {
		t.Errorf("the copy is dated %v, before it was made", made.Time)
	}
	if made.Lineage == src.Lineage || made.Lineage == "" {
		t.Errorf("the copy's lineage is %q, the original's %q", made.Lineage, src.Lineage)
	}
	// Offsite, there is something new to copy.
	if !m.Changed("alpha").After(before) {
		t.Errorf("the repository is not noted as changed: %v", m.Changed("alpha"))
	}
	// A second copy of the same, as another version, is one of its own too.
	again, err := m.CopyAs(ctx, "alpha", src.ID, "template-t1", "owner")
	if err != nil {
		t.Fatalf("copy again: %v", err)
	}
	if again.ID == made.ID || again.Lineage == made.Lineage {
		t.Errorf("the second copy is the first: %+v", again)
	}
	// A version copied as another of the same template, which is under
	// that host already, is told apart from it.
	same, err := m.CopyAs(ctx, "alpha", made.ID, "template-t1", "owner")
	if err != nil {
		t.Fatalf("copy under its own host: %v", err)
	}
	if same.ID == made.ID || same.Lineage == made.Lineage || same.Server != "template-t1" {
		t.Errorf("the copy under its own host is %+v", same)
	}
	if err := m.Delete(ctx, "alpha", same.ID); err != nil {
		t.Fatal(err)
	}
	// A copy of a copy is one of its own as well.
	twice, err := m.CopyAs(ctx, "alpha", made.ID, "template-t2", "owner")
	if err != nil {
		t.Fatalf("copy of a copy: %v", err)
	}
	if twice.Server != "template-t2" || twice.Trigger != TriggerTemplate || twice.By != "owner" || twice.Lineage == made.Lineage || twice.Lineage == src.Lineage {
		t.Errorf("the copy of a copy is %+v", twice)
	}
	// The original is as it was.
	if got, err := m.Get(ctx, "alpha", src.ID); err != nil || got.Server != "survival" || got.Trigger != TriggerManual || got.By != "alex" {
		t.Errorf("the original is now %+v, %v", got, err)
	}
	// Its files are the original's.
	data, err := m.File(ctx, "alpha", made.ID, filepath.Join(files, "level.dat"), 1<<10)
	if err != nil || string(data) != "a world" {
		t.Errorf("the copy's file: %q, %v", data, err)
	}
	// Offsite, each is copied, and removing the original there leaves the copies.
	if res, err := m.SyncOffsite(ctx, "alpha"); err != nil || res.Snapshots != 4 {
		t.Fatalf("offsite: %+v, %v", res, err)
	}
	if err := m.Delete(ctx, "alpha", src.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get(ctx, "alpha", made.ID); err != nil {
		t.Errorf("the copy went with the original: %v", err)
	}
	if res, err := m.SyncOffsite(ctx, "alpha"); err != nil || res.Removed != 1 || res.Snapshots != 3 {
		t.Fatalf("offsite once the original is gone: %+v, %v", res, err)
	}
	there, err := m.Recoverable(ctx, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	var lineages []string
	for _, s := range there {
		lineages = append(lineages, s.Lineage)
	}
	slices.Sort(lineages)
	want := []string{made.Lineage, again.Lineage, twice.Lineage}
	slices.Sort(want)
	if !slices.Equal(lineages, want) {
		t.Errorf("offsite holds %v, want the copies %v", lineages, want)
	}
}

// A file kept as a snapshot of its own comes back out as it went in, under
// the host it was kept for, as a template's.
func TestKeepFile(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	m := &Manager{Dir: t.TempDir(), Restic: "restic", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	archive := bytes.Repeat([]byte("a world, zipped "), 1<<12)
	before := time.Now().Add(-time.Second)
	kept, err := m.KeepFile(ctx, "alpha", "template-t1-world", "world.archive", "owner", bytes.NewReader(archive))
	if err != nil {
		t.Fatalf("keep: %v", err)
	}
	if !m.Changed("alpha").After(before) {
		t.Errorf("the repository is not noted as changed: %v", m.Changed("alpha"))
	}
	if kept.Server != "template-t1-world" || kept.Trigger != TriggerTemplate || kept.By != "owner" || kept.Size != int64(len(archive)) {
		t.Errorf("kept as %+v", kept)
	}
	var out bytes.Buffer
	if err := m.Stream(ctx, "alpha", kept.ID, "/world.archive", &out); err != nil {
		t.Fatalf("stream: %v", err)
	}
	if !bytes.Equal(out.Bytes(), archive) {
		t.Errorf("came back as %d bytes, went in as %d", out.Len(), len(archive))
	}
	if err := m.Stream(ctx, "alpha", kept.ID, "/other", io.Discard); !errors.Is(err, ErrNotFound) {
		t.Errorf("a file it does not have: %v", err)
	}
	// Copied for another template, as a template's version is.
	copied, err := m.CopyAs(ctx, "alpha", kept.ID, "template-t2-world", "admin")
	if err != nil {
		t.Fatalf("copy: %v", err)
	}
	out.Reset()
	if err := m.Stream(ctx, "alpha", copied.ID, "/world.archive", &out); err != nil || !bytes.Equal(out.Bytes(), archive) {
		t.Errorf("the copy: %d bytes, %v", out.Len(), err)
	}
}

// Someone else reading the repository with restic holds a lock on it while
// they do. One taken just as the panel removes snapshots, after it cleared
// what was left, is waited for: the removal still happens. So it is for
// giving back the space, and for emptying the bin.
func TestRemovingWaitsForSomeoneReading(t *testing.T) {
	real, err := exec.LookPath("restic")
	if err != nil {
		t.Skip("restic is not installed")
	}
	for _, step := range []string{"forget", "prune", "empty"} {
		t.Run(step, func(t *testing.T) {
			// Emptying the bin is a forget.
			word := step
			if step == "empty" {
				word = "forget"
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			m := &Manager{Dir: t.TempDir(), Restic: "restic", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
			kept, err := m.KeepFile(ctx, "alpha", "world-w1", "world.archive", "", strings.NewReader("a world"))
			if err != nil {
				t.Fatal(err)
			}
			// restic as the panel runs it, but the first time it is asked to
			// forget or prune, someone else starts reading first, for three
			// seconds, and holds the repository's lock until done.
			held := filepath.Join(t.TempDir(), "held")
			stand := filepath.Join(t.TempDir(), "restic")
			script := `#!/bin/sh
case " $* " in
*" ` + word + ` "*)
  if mkdir ` + quote(held) + ` 2>/dev/null; then
    { sleep 3; } </dev/null 2>/dev/null | ` + quote(real) + ` --repo "$2" --password-file "$4" --no-cache backup --stdin --stdin-filename read --host someone-else >/dev/null 2>&1 &
    for _ in $(seq 1 100); do [ -n "$(ls "$2/locks")" ] && break; sleep 0.1; done
  fi ;;
esac
exec ` + quote(real) + ` "$@"
`
			if err := os.WriteFile(stand, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			m.Restic = stand
			switch step {
			case "forget":
				err = m.Delete(ctx, "alpha", kept.ID)
			case "prune":
				err = m.Prune(ctx, "alpha")
			case "empty":
				if _, err = m.Bin(ctx, "alpha", []string{kept.ID}, "steve", time.Now()); err == nil {
					_, err = m.EmptyBin(ctx, "alpha", []string{kept.ID}, nil)
				}
			}
			if err != nil {
				t.Fatalf("%s with someone reading: %v", step, err)
			}
			if _, err := os.Stat(held); err != nil {
				t.Fatalf("no one was reading: %v", err)
			}
			if step != "prune" {
				// The reader's own is there; the one removed is not.
				if all, err := m.listAll(ctx, "alpha"); err != nil || slices.ContainsFunc(all, func(s Snapshot) bool { return s.ID == kept.ID }) {
					t.Errorf("the snapshot is still there: %+v, %v", all, err)
				}
			}
		})
	}
}

// A snapshot's world folders come out as one archive, under the names they
// are given, without the rest of the server's files.
func TestArchive(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	m := &Manager{Dir: t.TempDir(), Restic: "restic", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := m.ensure(ctx, "alpha"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for name, content := range map[string]string{
		"data/server.properties":            "motd=hi",
		"data/lobby/level.dat":              "a world",
		"data/lobby/region/r.0.0.mca":       "land",
		"data/lobby_nether/DIM-1/r.0.0.mca": "fire",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	backup := exec.Command("restic", "--repo", m.repoDir("alpha"), "--password-file", m.keyFile("alpha"), "backup", "data", "--host", "survival", "--tag", "avsys", "--tag", "trigger=manual")
	backup.Dir = root
	if out, err := backup.CombinedOutput(); err != nil {
		t.Fatalf("backup: %v: %s", err, out)
	}
	list, err := m.List(ctx, "alpha")
	if err != nil || len(list) != 1 {
		t.Fatalf("snapshots: %v, %v", list, err)
	}
	var out bytes.Buffer
	folders := []Folder{{"/data/lobby", "world"}, {"/data/lobby_nether", "world_nether"}, {"/data/lobby_the_end", "world_the_end"}}
	if err := m.Archive(ctx, "alpha", list[0].ID, folders, &out); err != nil {
		t.Fatalf("archive: %v", err)
	}
	got := map[string]string{}
	tr := tar.NewReader(&out)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(tr)
		got[h.Name] = string(data)
	}
	want := map[string]string{"world/level.dat": "a world", "world/region/": "", "world/region/r.0.0.mca": "land", "world_nether/DIM-1/": "", "world_nether/DIM-1/r.0.0.mca": "fire"}
	if !maps.Equal(got, want) {
		t.Errorf("the archive holds %v, want %v", got, want)
	}
	// None of them there is nothing.
	if err := m.Archive(ctx, "alpha", list[0].ID, []Folder{{"/data/elsewhere", "world"}}, io.Discard); !errors.Is(err, ErrNotFound) {
		t.Errorf("no such folder: %v", err)
	}
}

// writeTree writes files, by their paths under root.
func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// tarFiles are the files and folders of a tar, by name, with what each has.
func tarFiles(t *testing.T, r io.Reader) map[string]string {
	t.Helper()
	got := map[string]string{}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return got
		} else if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(tr)
		got[h.Name] = string(data)
	}
}

// A server's world, copied out of its snapshot as a world kept as its own
// files: its world's folders alone, where they were, with nothing copied.
// One of a folder it does not have is nothing.
func TestCopyFolders(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	m := &Manager{Dir: t.TempDir(), Restic: "restic", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := m.ensure(ctx, "alpha"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeTree(t, root, map[string]string{
		"data/server.properties":            "motd=hi",
		"data/lobby/level.dat":              "a world",
		"data/lobby/region/r.0.0.mca":       "land",
		"data/lobby_nether/DIM-1/r.0.0.mca": "fire",
		"data/lobbyist/level.dat":           "another world",
		"data/l[o]bby*/level.dat":           "a world whose name is a pattern",
	})
	backup := exec.Command("restic", "--repo", m.repoDir("alpha"), "--password-file", m.keyFile("alpha"), "backup", "data", "--host", "survival", "--tag", "avsys", "--tag", "trigger=manual", "--tag", "by=alex")
	backup.Dir = root
	if out, err := backup.CombinedOutput(); err != nil {
		t.Fatalf("backup: %v: %s", err, out)
	}
	list, err := m.List(ctx, "alpha")
	if err != nil || len(list) != 1 {
		t.Fatalf("snapshots: %v, %v", list, err)
	}
	src := list[0]
	kept, err := m.CopyFolders(ctx, "alpha", src.ID, []string{"/data/lobby", "/data/lobby_nether", "/data/lobby_the_end"}, "world-w1", "owner")
	if err != nil {
		t.Fatalf("copy: %v", err)
	}
	if kept.Server != "world-w1" || kept.Trigger != TriggerTemplate || kept.By != "owner" || kept.Form != FormFolders || kept.Files != 3 || kept.Size != int64(len("a world")+len("land")+len("fire")) || kept.Lineage == src.Lineage {
		t.Errorf("kept as %+v", kept)
	}
	var out bytes.Buffer
	if err := m.Archive(ctx, "alpha", kept.ID, []Folder{{"/data", "data"}}, &out); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"data/lobby/": "", "data/lobby/level.dat": "a world", "data/lobby/region/": "", "data/lobby/region/r.0.0.mca": "land",
		"data/lobby_nether/": "", "data/lobby_nether/DIM-1/": "", "data/lobby_nether/DIM-1/r.0.0.mca": "fire"}
	if got := tarFiles(t, &out); !maps.Equal(got, want) {
		t.Errorf("it holds %v, want %v", got, want)
	}
	// A name restic would take for a pattern is taken as it is.
	odd, err := m.CopyFolders(ctx, "alpha", src.ID, []string{"/data/l[o]bby*"}, "world-w2", "owner")
	if err != nil || odd.Files != 1 {
		t.Fatalf("copy of an odd name: %+v, %v", odd, err)
	}
	if level, err := m.File(ctx, "alpha", odd.ID, "/data/l[o]bby*/level.dat", 1<<10); err != nil || string(level) != "a world whose name is a pattern" {
		t.Errorf("its level.dat: %q, %v", level, err)
	}
	if _, err := m.CopyFolders(ctx, "alpha", src.ID, []string{"/data/elsewhere"}, "world-w3", "owner"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a copy of no such folder: %v", err)
	}
	if _, err := m.CopyFolders(ctx, "alpha", src.ID, []string{"data/lobby"}, "world-w3", "owner"); err == nil {
		t.Error("a folder named from no top was copied")
	}
	// The server's snapshot is as it was, and nothing else was made.
	if got, err := m.Get(ctx, "alpha", src.ID); err != nil || got.Server != "survival" || got.Form != "" || got.By != "alex" {
		t.Errorf("the original is now %+v, %v", got, err)
	}
	if list, _ := m.List(ctx, "alpha"); len(list) != 3 {
		t.Errorf("%d snapshots, want 3", len(list))
	}
}

// Folders of the panel's own kept as a world's own files: under their names
// from the folder's top, as a template's, and checked. A snapshot of a
// server with the same world in it adds next to nothing to the repository.
func TestKeepFolders(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	m := &Manager{Dir: t.TempDir(), Restic: "restic", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	dir := t.TempDir()
	// Land no compression makes smaller: 8 MB of it.
	land := make([]byte, 8<<20)
	if _, err := rand.Read(land); err != nil {
		t.Fatal(err)
	}
	writeTree(t, dir, map[string]string{
		"data/world/level.dat":                "a world",
		"data/world/region/r.0.0.mca":         string(land),
		"data/world_nether/DIM-1/r.0.0.mca":   "fire",
		"data/elsewhere/not-of-the-world.txt": "left out",
	})
	before := time.Now().Add(-time.Second)
	kept, err := m.KeepFolders(ctx, "alpha", dir, []string{"data/world", "data/world_nether"}, "world-w1", "owner")
	if err != nil {
		t.Fatalf("keep: %v", err)
	}
	if !m.Changed("alpha").After(before) {
		t.Errorf("the repository is not noted as changed")
	}
	if kept.Server != "world-w1" || kept.Trigger != TriggerTemplate || kept.By != "owner" || kept.Form != FormFolders || kept.Files != 3 || kept.Size != int64(len(land)+len("a world")+len("fire")) {
		t.Errorf("kept as %+v", kept)
	}
	if level, err := m.File(ctx, "alpha", kept.ID, "/data/world/level.dat", 1<<10); err != nil || string(level) != "a world" {
		t.Errorf("its level.dat: %q, %v", level, err)
	}
	if other, err := m.File(ctx, "alpha", kept.ID, "/data/elsewhere/not-of-the-world.txt", 1<<10); err != nil || other != nil {
		t.Errorf("what is not of the world was kept: %q, %v", other, err)
	}
	// A server given the world, and snapshotted: what it adds is what it
	// has besides the world.
	server := t.TempDir()
	writeTree(t, server, map[string]string{
		"data/server.properties":      "motd=hi",
		"data/world/level.dat":        "a world, opened",
		"data/world/region/r.0.0.mca": string(land),
		"data/world/DIM-1/r.0.0.mca":  "fire",
		"data/.avsys/snapshot.json":   "{}",
	})
	backup := exec.Command("restic", "--repo", m.repoDir("alpha"), "--password-file", m.keyFile("alpha"), "--json", "backup", "data", "--host", "survival", "--tag", "avsys", "--tag", "trigger=manual")
	backup.Dir = server
	if out, err := backup.CombinedOutput(); err != nil {
		t.Fatalf("backup: %v: %s", err, out)
	}
	list, err := m.List(ctx, "alpha")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if s.Server == "survival" && (s.Added > 64<<10 || s.Added <= 0) {
			t.Errorf("the server's snapshot added %d bytes of a world of %d it shares", s.Added, len(land))
		}
	}
	// None to keep, or one outside the folder, is refused.
	if _, err := m.KeepFolders(ctx, "alpha", dir, nil, "world-w2", "owner"); !errors.Is(err, ErrNotFound) {
		t.Errorf("none: %v", err)
	}
	if _, err := m.KeepFolders(ctx, "alpha", dir, []string{"../elsewhere"}, "world-w2", "owner"); err == nil {
		t.Error("a folder outside was kept")
	}
	// One whose files cannot all be read keeps nothing.
	if os.Geteuid() != 0 {
		if err := os.Chmod(filepath.Join(dir, "data", "world_nether", "DIM-1", "r.0.0.mca"), 0); err != nil {
			t.Fatal(err)
		}
		if _, err := m.KeepFolders(ctx, "alpha", dir, []string{"data/world", "data/world_nether"}, "world-w3", "owner"); err == nil {
			t.Error("a world missing a file was kept")
		}
		list, _ := m.List(ctx, "alpha")
		for _, s := range list {
			if s.Server == "world-w3" {
				t.Errorf("what was kept of it is left: %+v", s)
			}
		}
	}
}

// What restic said of a repository is kept for as long as the snapshots in it
// are the same, and no longer, whatever changed them.
func TestListKeptUntilTheRepositoryChanges(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	m := &Manager{Dir: t.TempDir(), Restic: "restic", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := m.ensure(ctx, "alpha"); err != nil {
		t.Fatal(err)
	}
	files := t.TempDir()
	if err := os.WriteFile(filepath.Join(files, "level.dat"), []byte("a world"), 0o644); err != nil {
		t.Fatal(err)
	}
	take := func(host string) {
		t.Helper()
		if out, err := exec.Command("restic", "--repo", m.repoDir("alpha"), "--password-file", m.keyFile("alpha"),
			"backup", files, "--host", host, "--tag", "avsys", "--tag", "trigger=manual").CombinedOutput(); err != nil {
			t.Fatalf("taking a snapshot: %v: %s", err, out)
		}
	}
	take("survival")
	first, err := m.List(ctx, "alpha")
	if err != nil || len(first) != 1 {
		t.Fatalf("snapshots: %v, %v", first, err)
	}
	used, err := m.Usage(ctx, "alpha")
	if err != nil || used.Snapshots != 1 {
		t.Fatalf("usage: %+v, %v", used, err)
	}
	// With no restic to ask, the same answers.
	m.Restic = "restic-is-not-here"
	again, err := m.List(ctx, "alpha")
	if err != nil || len(again) != 1 || again[0].ID != first[0].ID {
		t.Fatalf("not kept: %v, %v", again, err)
	}
	if got, err := m.Usage(ctx, "alpha"); err != nil || got != used {
		t.Fatalf("usage not kept: %+v, %v", got, err)
	}
	// What a caller does to its list is its own.
	again[0].Server = "changed"
	if third, err := m.List(ctx, "alpha"); err != nil || third[0].Server != "survival" {
		t.Errorf("the list kept was changed: %v, %v", third, err)
	}
	// Changed by anything at all, here restic run by hand, it is read again.
	take("creative")
	if _, err := m.List(ctx, "alpha"); err == nil {
		t.Error("a repository that changed was not read again")
	}
	m.Restic = "restic"
	if list, err := m.List(ctx, "alpha"); err != nil || len(list) != 2 {
		t.Errorf("after a snapshot: %v, %v", list, err)
	}
	if got, err := m.Usage(ctx, "alpha"); err != nil || got.Snapshots != 2 {
		t.Errorf("usage after a snapshot: %+v, %v", got, err)
	}
	// A tag changed is a change too, as is a deletion.
	list, _ := m.List(ctx, "alpha")
	made, err := m.CopyAs(ctx, "alpha", list[0].ID, "template-t1", "owner")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(ctx, "alpha", made.ID); err != nil {
		t.Fatal(err)
	}
	if list, err := m.List(ctx, "alpha"); err != nil || len(list) != 2 {
		t.Errorf("after a copy and its deletion: %v, %v", list, err)
	}
}

// Which snapshots a repository has is told from its folder, without restic;
// and the record of one named in full is read without listing them all, or
// once read, without restic at all, for as long as it is there.
func TestPresentAndARecordNamedInFull(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	m := &Manager{Dir: t.TempDir(), Restic: "restic", Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if ids, known := m.Present("alpha"); !known || len(ids) != 0 {
		t.Errorf("with no repository: %v %v", ids, known)
	}
	if err := m.ensure(ctx, "alpha"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "data", ".avsys"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data", ".avsys", "snapshot.json"), []byte(`{"format":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	take := func(host string) {
		t.Helper()
		cmd := exec.Command("restic", "--repo", m.repoDir("alpha"), "--password-file", m.keyFile("alpha"),
			"backup", "data", "--host", host, "--tag", "avsys", "--tag", "trigger=manual")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("taking a snapshot: %v: %s", err, out)
		}
	}
	take("survival")
	list, err := m.List(ctx, "alpha")
	if err != nil || len(list) != 1 {
		t.Fatalf("snapshots: %v, %v", list, err)
	}
	id := list[0].ID
	if ids, known := m.Present("alpha"); !known || len(ids) != 1 || !ids[id] {
		t.Errorf("present: %v %v", ids, known)
	}
	// The repository changed: listing it would need restic.
	take("creative")
	// Read straight away: restic is asked for the record, and nothing else.
	runs := filepath.Join(t.TempDir(), "runs")
	stand := filepath.Join(t.TempDir(), "restic")
	real, _ := exec.LookPath("restic")
	if err := os.WriteFile(stand, []byte("#!/bin/sh\necho \"$*\" >> "+runs+"\nexec "+real+" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	m.Restic = stand
	if got, err := m.Record(ctx, "alpha", id); err != nil || string(got) != `{"format":1}` {
		t.Fatalf("record: %q %v", got, err)
	}
	if ran, _ := os.ReadFile(runs); strings.Count(string(ran), "\n") != 1 || !strings.Contains(string(ran), " dump ") {
		t.Errorf("restic ran for the record: %s", ran)
	}
	// Once read, not again.
	m.Restic = "restic-is-not-here"
	if got, err := m.Record(ctx, "alpha", id); err != nil || string(got) != `{"format":1}` {
		t.Errorf("record kept: %q %v", got, err)
	}
	// One rejected is not there, nor is one that is gone.
	m.Restic = "restic"
	if err := m.reject("alpha", id, false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Record(ctx, "alpha", id); !errors.Is(err, ErrNotFound) {
		t.Errorf("the record of a rejected snapshot: %v", err)
	}
	if err := m.reject("alpha", id, true); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(ctx, "alpha", id); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Record(ctx, "alpha", id); !errors.Is(err, ErrNotFound) {
		t.Errorf("the record of one deleted: %v", err)
	}
	if ids, _ := m.Present("alpha"); len(ids) != 1 || ids[id] {
		t.Errorf("present after a deletion: %v", ids)
	}
}

// A whole snapshot that is not a move's, as an archive that frees a
// server's space takes, says so, and puts the workspace's home back onto a
// new volume: nothing of it is lost with the old one.
func TestAWholeSnapshotPutsTheHomeBack(t *testing.T) {
	first, m := workspace(t)
	second, _ := workspace(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	sh(t, first, `mkdir -p /data/world /data/.workspace/bin /data/.workspace/.cache &&
		echo one > /data/world/level.dat && echo tool > /data/.workspace/bin/tool &&
		echo history > /data/.workspace/.mc_history && echo cached > /data/.workspace/.cache/x`)
	snap, err := m.Snapshot(ctx, "alpha", first, Meta{Server: "probe", Trigger: TriggerArchive, Whole: true, Record: map[string]any{"name": "probe"}}, nil)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	listed, err := m.Get(ctx, "alpha", snap.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !listed.Whole || !listed.KeepsHome() {
		t.Fatalf("the whole snapshot is listed as %+v", listed)
	}
	if err := m.RestoreWhole(ctx, "alpha", second, snap.ID, nil); err != nil {
		t.Fatalf("restoring it whole: %v", err)
	}
	got := sh(t, second, `cat /data/world/level.dat /data/.workspace/bin/tool /data/.workspace/.mc_history; test -e /data/.workspace/.cache/x && echo cache || echo no cache`)
	if want := "one\ntool\nhistory\nno cache"; got != want {
		t.Errorf("the new volume:\n%s\nwant:\n%s", got, want)
	}
}

package console

import (
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeGz(t *testing.T, path string, lines ...string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	z := gzip.NewWriter(f)
	z.Write([]byte(strings.Join(lines, "\n") + "\n"))
	z.Close()
	f.Close()
}

// A game started yesterday evening, whose log began again after midnight.
func rotatedDir(t *testing.T) string {
	dir := t.TempDir()
	writeGz(t, filepath.Join(dir, "2026-12-06-6.log.gz"),
		"[16:00:00] [main/INFO]: Loading Minecraft 1.20.1 with Fabric Loader 0.16.9",
		"[16:00:05] [Server thread/INFO]: Starting minecraft server version 1.20.1",
		"[16:30:00] [Server thread/INFO]: Stopping the server")
	writeGz(t, filepath.Join(dir, "2026-12-06-7.log.gz"),
		"[23:26:20] [main/INFO]: Loading Minecraft 1.20.1 with Fabric Loader 0.16.9",
		"[23:26:25] [Server thread/INFO]: Starting minecraft server version 1.20.1",
		"[23:26:40] [Server thread/INFO]: Done (3.2s)! For help, type \"help\"",
		"[23:59:59] [Server thread/INFO]: Steve joined the game")
	os.WriteFile(filepath.Join(dir, "latest.log"), []byte(
		"[00:14:31] [Server thread/INFO]: Steve left the game\n"), 0o644)
	return dir
}

func TestRunStartAfterTheLogBeganAgain(t *testing.T) {
	dir := rotatedDir(t)
	now := time.Date(2026, 12, 7, 0, 15, 0, 0, time.Local)
	at, software, ok := RunStart(dir, now)
	if !ok || !at.Equal(time.Date(2026, 12, 6, 23, 26, 25, 0, time.Local)) || software != "Fabric 1.20.1" {
		t.Fatalf("started %v, %q, %v", at, software, ok)
	}
	// Started again today: from today's log.
	os.WriteFile(filepath.Join(dir, "latest.log"), []byte(
		"[00:20:00] [main/INFO]: This server is running Paper version 1.21.4-232-main@abc (MC: 1.21.4)\n"+
			"[00:20:01] [Server thread/INFO]: Starting minecraft server version 1.21.4\n"), 0o644)
	at, software, ok = RunStart(dir, now.Add(10*time.Minute))
	if !ok || !at.Equal(time.Date(2026, 12, 7, 0, 20, 1, 0, time.Local)) || software != "Paper 1.21.4" {
		t.Fatalf("started again %v, %q, %v", at, software, ok)
	}
	// No log says it started: not known, rather than wrong.
	empty := t.TempDir()
	os.WriteFile(filepath.Join(empty, "latest.log"), []byte("[00:14:31] [Server thread/INFO]: hello\n"), 0o644)
	if _, _, ok := RunStart(empty, now); ok {
		t.Fatal("a start is made up")
	}
}

// A log that began before midnight, in which the game started after it.
func TestRunStartPastMidnight(t *testing.T) {
	dir := t.TempDir()
	writeGz(t, filepath.Join(dir, "2026-12-06-1.log.gz"),
		"[23:59:50] [main/INFO]: Loading Minecraft 1.20.1 with Fabric Loader 0.16.9",
		"[00:00:05] [Server thread/INFO]: Starting minecraft server version 1.20.1")
	os.WriteFile(filepath.Join(dir, "latest.log"), []byte("[00:30:00] [Server thread/INFO]: hello\n"), 0o644)
	at, _, ok := RunStart(dir, time.Date(2026, 12, 8, 1, 0, 0, 0, time.Local))
	if !ok || !at.Equal(time.Date(2026, 12, 7, 0, 0, 5, 0, time.Local)) {
		t.Fatalf("started %v", at)
	}
}

// A short log is made up to what was asked for from the logs before it,
// oldest first, each after the day it is from.
func TestTailBeginsWithTheLogsBefore(t *testing.T) {
	dir := rotatedDir(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan []string)
	go Tail(ctx, filepath.Join(dir, "latest.log"), 6, 20*time.Millisecond, out)
	got := <-out
	today := time.Now()
	if at, ok := At("00:14:31", today); ok {
		today = at
	}
	want := []string{
		DayMark + "2026-12-06",
		"[16:30:00] [Server thread/INFO]: Stopping the server",
		DayMark + "2026-12-06",
		"[23:26:20] [main/INFO]: Loading Minecraft 1.20.1 with Fabric Loader 0.16.9",
		"[23:26:25] [Server thread/INFO]: Starting minecraft server version 1.20.1",
		"[23:26:40] [Server thread/INFO]: Done (3.2s)! For help, type \"help\"",
		"[23:59:59] [Server thread/INFO]: Steve joined the game",
		DayMark + today.Format("2006-01-02"),
		"[00:14:31] [Server thread/INFO]: Steve left the game",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("sent\n%s\nnot\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

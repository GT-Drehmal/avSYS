package api

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// sharedOutput answers commands as a vanilla game does over RCON: what a
// command prints is gathered in one place for every connection, emptied as
// a command starts and read once it has run. Each command takes a moment
// on the game's thread, so that two at once on two connections overlap.
func sharedOutput(output func(command string) string) func(string) string {
	var mu sync.Mutex
	var buf strings.Builder
	return func(command string) string {
		mu.Lock()
		buf.Reset()
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		buf.WriteString(output(command))
		mu.Unlock()
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		return buf.String()
	}
}

// Commands the panel sends a game at once, on the console's connection,
// the one kept for its lists and how fast it ticks, and the one that reads
// its help, each get their own output alone: the game would mix them.
func TestRCONCommandsTakeTurns(t *testing.T) {
	g := newStoppingGame(t)
	s := g.p.srv
	g.game.answer = sharedOutput(func(command string) string {
		switch command {
		case "whitelist list":
			return "There are 2 whitelisted player(s): Olive, Keeper"
		case "seed":
			return "Seed: [-4172144997902289642]"
		case "help":
			return "/advancement (grant|revoke)\n/seed"
		}
		return "Unknown or incomplete command"
	})
	ctx := context.Background()
	run, hangUp, err := s.gameSession(ctx, g.world)
	if err != nil {
		t.Fatal(err)
	}
	defer hangUp()
	for round := range 5 {
		var wg sync.WaitGroup
		check := func(how, command, want string, ask func() (string, error)) {
			defer wg.Done()
			got, err := ask()
			if err != nil || got != want {
				t.Errorf("round %d, %s %q: %q, %v; want %q", round, how, command, got, err, want)
			}
		}
		wg.Add(4)
		go check("console", "seed", "Seed: [-4172144997902289642]", func() (string, error) { return s.rcon(ctx, g.world, "seed") })
		go check("console", "seed", "Seed: [-4172144997902289642]", func() (string, error) { return s.rcon(ctx, g.world, "seed") })
		go check("lists", "whitelist list", "There are 2 whitelisted player(s): Olive, Keeper", func() (string, error) {
			return s.listCommand(ctx, g.world, "whitelist list")
		})
		go check("help", "help", "/advancement (grant|revoke)\n/seed", func() (string, error) { return run("help") })
		wg.Wait()
	}
}

// A command waiting its turn gives up when its time is up, and the one
// before it is not held up.
func TestRCONTurnWaitsWithinItsTime(t *testing.T) {
	g := newStoppingGame(t)
	s := g.p.srv
	release := make(chan struct{})
	g.game.answer = func(command string) string {
		if command == "save-all flush" {
			<-release
			return "Saved the game"
		}
		return "Seed: [1]"
	}
	done := make(chan error, 1)
	go func() {
		_, err := s.rconFor(context.Background(), g.world, "save-all flush", time.Minute)
		done <- err
	}()
	// The save is before the game before the seed is asked for.
	for end := time.Now().Add(2 * time.Second); g.game.connections() == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the save did not reach the game")
		}
	}
	time.Sleep(50 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if out, err := s.listCommand(ctx, g.world, "seed"); err == nil {
		t.Errorf("asked while the game runs another command past its time: %q, no error", out)
	}
	close(release)
	if err := <-done; err != nil {
		t.Errorf("the save: %v", err)
	}
	if out, err := s.rcon(context.Background(), g.world, "seed"); err != nil || out != "Seed: [1]" {
		t.Errorf("after the save: %q, %v", out, err)
	}
}

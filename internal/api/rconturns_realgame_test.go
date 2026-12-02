//go:build realgame

package api

import (
	"context"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/GT-Drehmal/avSYS/internal/rcon"
)

// Against a real game's RCON, at AVSYS_TEST_RCON (host:port) with the
// password AVSYS_TEST_RCON_PASSWORD: a vanilla game in plain Docker will do.
//
//	docker run -d --name rcon-test -e EULA=TRUE -e VERSION=1.21.1 -e RCON_PASSWORD=secret itzg/minecraft-server
//	AVSYS_TEST_RCON=<its address>:25575 AVSYS_TEST_RCON_PASSWORD=secret go test -tags realgame -run RealGame ./internal/api/
//
// Several connections ask the game at once. Asked as they come, the game
// mixes their outputs (counted, as it is a matter of timing); taken in
// turn, as the panel takes them, each gets its own alone.
func TestRealGameRCONTurns(t *testing.T) {
	addr := os.Getenv("AVSYS_TEST_RCON")
	if addr == "" {
		t.Skip("AVSYS_TEST_RCON is not set")
	}
	password := os.Getenv("AVSYS_TEST_RCON_PASSWORD")
	clients := make([]*rcon.Client, 4)
	for i := range clients {
		conn, err := net.DialTimeout("tcp", addr, 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		if clients[i], err = rcon.Login(conn, password); err != nil {
			t.Fatal(err)
		}
	}
	// Each connection asks one thing, whose answer is always the same.
	commands := []string{"seed", "whitelist list", "difficulty", "list"}
	want := make([]string, len(commands))
	for i, command := range commands {
		out, err := clients[0].Command(command)
		if err != nil || out == "" {
			t.Fatalf("%s: %q, %v", command, out, err)
		}
		want[i] = out
	}
	// list says who is online, which a player joining would change.
	ask := func(run func(i int, command string) (string, error)) (mixed int) {
		var mu sync.Mutex
		var wg sync.WaitGroup
		for i := range clients {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 100 {
					out, err := run(i, commands[i])
					if err != nil {
						t.Errorf("%s: %v", commands[i], err)
						return
					}
					if out != want[i] {
						mu.Lock()
						mixed++
						if mixed <= 3 {
							t.Logf("%s: %q", commands[i], strings.TrimSpace(out))
						}
						mu.Unlock()
					}
				}
			}()
		}
		wg.Wait()
		return mixed
	}
	asCome := ask(func(i int, command string) (string, error) { return clients[i].Command(command) })
	t.Logf("asked as they come: %d of %d answers were not the command's own", asCome, 100*len(clients))
	var lines rconLines
	inTurn := ask(func(i int, command string) (string, error) {
		return lines.command(context.Background(), "game", clients[i], command)
	})
	if inTurn != 0 {
		t.Errorf("taken in turn: %d of %d answers were not the command's own", inTurn, 100*len(clients))
	}
}

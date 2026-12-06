package api

import (
	"bytes"
	"context"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// While a terminal is open on a server, the panel keeps the server's
// command tree in its workspace for mc console to complete from: the same
// tree the panel's Console gets, put there once and again when it changes.
func TestTheTreeIsKeptInTheWorkspaceWhileATerminalIsOpen(t *testing.T) {
	p := newPanel(t)
	p.srv.Config.CommandsDir = t.TempDir()
	raw := commandsFixture(t)
	p.srv.CommandTree = func(context.Context, string) ([]byte, error) { return raw, nil }

	c, end := net.Pipe()
	server := sftp.NewRequestServer(end, sftp.InMemHandler())
	go func() { _ = server.Serve() }()
	sc, err := sftp.NewClientPipe(c, c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(); end.Close() })
	if err := sc.MkdirAll("/tmp/avsys"); err != nil {
		t.Fatal(err)
	}
	used := &atomic.Int64{}
	used.Store(time.Now().UnixNano())
	ns := p.srv.Namespace("alpha")
	p.srv.workspaces.mu.Lock()
	p.srv.workspaces.conns[ns+"/world"] = &pooledSFTP{sftp: sc, lastUsed: used}
	p.srv.workspaces.mu.Unlock()

	read := func(name string) []byte {
		t.Helper()
		f, err := sc.Open(name)
		if err != nil {
			return nil
		}
		defer f.Close()
		data, _ := io.ReadAll(f)
		return data
	}

	was, wasLater := terminalCommandsSoon, terminalCommandsLater
	terminalCommandsSoon, terminalCommandsLater = 10*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { terminalCommandsSoon, terminalCommandsLater = was, wasLater })
	ctx, closeTerminal := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { p.srv.WorkspaceOpened(ctx, ns, "world"); close(done) }()

	// Made first, while the terminal is open, then put there.
	deadline := time.Now().Add(10 * time.Second)
	for read(TerminalCommandsTag) == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	tree, _, pending := p.srv.commandsOf(t.Context(), p.server("world"))
	if pending || tree == nil {
		t.Fatal("the panel has no tree")
	}
	if got := read(TerminalCommands); !bytes.Equal(got, tree.gz) {
		t.Fatalf("kept %d bytes, not the tree's %d", len(got), len(tree.gz))
	}
	if got := string(read(TerminalCommandsTag)); got != tree.etag {
		t.Fatalf("kept as %q, not %q", got, tree.etag)
	}

	// Put there again when what is there is not it: here, an older one.
	_ = putFile(sc, TerminalCommandsTag, []byte(`"older"`))
	_ = putFile(sc, TerminalCommands, []byte("older"))
	for string(read(TerminalCommandsTag)) != tree.etag && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := read(TerminalCommands); !bytes.Equal(got, tree.gz) {
		t.Fatal("an older tree was not replaced")
	}

	closeTerminal()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("kept on after the terminal closed")
	}
}

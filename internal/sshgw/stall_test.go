package sshgw

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"
)

// panelGateway is a gateway as the panel holds one for its own connections
// to workspaces: not serving anyone, only dialling.
func panelGateway(t *testing.T, dialer *workspace, waits timing) *Gateway {
	t.Helper()
	return &Gateway{Dialer: dialer, WorkspaceKey: dialer.key, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), WorkspaceTries: 1, timing: &waits}
}

// A transfer of the panel's own to a workspace that stops sending partway,
// as one over a tunnel that stalls does, fails within the time a workspace
// may be silent, rather than waiting for ever; its connection is closed.
// While it moves, however long, it is not cut off.
func TestPanelTransferToAWorkspaceGoneSilentFails(t *testing.T) {
	ws := &workspace{key: signer(t), seen: make(chan string, 100)}
	g := panelGateway(t, ws, quick)
	c, err := g.DialWorkspace(t.Context(), "mc-alpha", "world")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ch := start(t, c, "echo")
	defer ch.Close()

	// Longer than the workspace may be silent: it keeps moving.
	chunk := bytes.Repeat([]byte("x"), 32<<10)
	got := make([]byte, len(chunk))
	moving := time.Now().Add(2 * quick.quietMost)
	for time.Now().Before(moving) {
		if _, err := ch.Write(chunk); err != nil {
			t.Fatalf("a transfer that moves was cut off: %v", err)
		}
		if _, err := io.ReadFull(ch, got); err != nil {
			t.Fatalf("a transfer that moves was cut off: %v", err)
		}
		time.Sleep(50 * time.Millisecond)
	}

	ws.mu.Lock()
	cut := ws.conns[0]
	close(cut.cut)
	ws.mu.Unlock()
	started := time.Now()
	within(t, 5*time.Second, "the transfer to fail", func() {
		go func() {
			for {
				if _, err := ch.Write(chunk); err != nil {
					return
				}
			}
		}()
		_, _ = io.Copy(io.Discard, ch)
	})
	if took := time.Since(started); took < quick.quietMost/2 {
		t.Errorf("failed after %s, before the workspace had been silent for long", took)
	}
	within(t, 5*time.Second, "the connection to end", func() { _ = c.Wait() })
	select {
	case <-cut.closed:
	case <-time.After(5 * time.Second):
		t.Error("the connection to the workspace was left open")
	}
}

// never is a pod whose workspace takes the connection and never says
// anything: an SSH handshake with it would wait for ever.
type never struct {
	workspace
	conns chan net.Conn
}

func (n *never) DialPod(context.Context, string, string, int) (net.Conn, error) {
	ours, theirs := net.Pipe()
	n.conns <- theirs
	return ours, nil
}

// A workspace that never answers a connection is given up on, and the
// connection to it closed.
func TestDialGivesUpOnAWorkspaceThatNeverAnswers(t *testing.T) {
	was := answerWait
	answerWait = 300 * time.Millisecond
	t.Cleanup(func() { answerWait = was })
	n := &never{workspace: workspace{key: signer(t)}, conns: make(chan net.Conn, 4)}
	g := &Gateway{Dialer: n, WorkspaceKey: n.key, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), WorkspaceTries: 1}
	started := time.Now()
	within(t, 5*time.Second, "the dial to give up", func() {
		if _, err := g.DialWorkspace(t.Context(), "mc-alpha", "world"); err == nil {
			t.Error("reached a workspace that never answered")
		}
	})
	if took := time.Since(started); took < answerWait {
		t.Errorf("gave up after %s", took)
	}
	theirs := <-n.conns
	// Their end sees ours closed: reading what was sent until it ends.
	within(t, 5*time.Second, "the connection to be closed", func() { _, _ = io.Copy(io.Discard, theirs) })
}

package api

import (
	"context"
	"io"
	"time"

	"github.com/pkg/sftp"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
)

// The console in a server's terminal (mc console, cmd/mc) completes from
// the same tree as the panel's Console. The workspace cannot ask the panel
// for it: it has no account of its own there, and a key put in it would be
// open to everyone with a shell on the server. So while someone has a
// terminal open on a server, over SSH or in the browser, the panel keeps
// the tree there, and puts it there again when it changes: when the game's
// own is made, or the server's mods and plugins are read again after a
// restart. It is in the workspace's /tmp, which is not the server's files
// and is gone with the pod; the next terminal brings it back.
const (
	// TerminalCommands is where the tree is kept in a workspace, gzipped;
	// TerminalCommandsTag is what it is known by, its ETag.
	TerminalCommands    = "/tmp/avsys/commands.json.gz"
	TerminalCommandsTag = "/tmp/avsys/commands.etag"
)

// How often the tree is looked at again while a terminal is open: soon
// while it is being made, now and then after.
var (
	terminalCommandsSoon  = 3 * time.Second
	terminalCommandsLater = 15 * time.Second
)

// WorkspaceOpened keeps a server's command tree in its workspace until ctx
// ends, which is when the terminal opened on it is closed. The SSH gateway
// calls it for each connection, as the browser's terminal does.
func (s *Server) WorkspaceOpened(ctx context.Context, namespace, server string) {
	for {
		wait := s.keepTerminalCommands(ctx, namespace, server)
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// keepTerminalCommands puts the tree in the workspace where what is there is
// not it, and says how long to wait before looking again.
func (s *Server) keepTerminalCommands(ctx context.Context, namespace, server string) time.Duration {
	var mc avsysv1.MinecraftServer
	if err := s.Client.Get(ctx, client.ObjectKey{Namespace: namespace, Name: server}, &mc); err != nil {
		return terminalCommandsLater
	}
	tree, _, pending := s.commandsOf(ctx, &mc)
	if pending {
		return terminalCommandsSoon
	}
	if tree == nil || s.workspaces == nil {
		return terminalCommandsLater
	}
	sc, err := s.workspaces.getNow(ctx, namespace, server)
	if err != nil {
		return terminalCommandsLater
	}
	if tag, err := readTag(sc, TerminalCommandsTag); err == nil && tag == tree.etag {
		return terminalCommandsLater
	}
	if err := putFile(sc, TerminalCommands, tree.gz); err != nil {
		s.Log.Debug("could not keep the list of commands in a workspace", "server", server, "error", err)
		return terminalCommandsLater
	}
	if err := putFile(sc, TerminalCommandsTag, []byte(tree.etag)); err != nil {
		s.Log.Debug("could not keep the list of commands in a workspace", "server", server, "error", err)
	}
	return terminalCommandsLater
}

func readTag(sc *sftp.Client, name string) (string, error) {
	f, err := sc.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 256))
	return string(data), err
}

// putFile writes a file whole: to another name beside it first, which is
// then put in its place, so that it is never read half written.
func putFile(sc *sftp.Client, name string, data []byte) error {
	tmp := name + ".part"
	f, err := sc.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := sc.PosixRename(tmp, name); err != nil {
		_ = sc.Remove(tmp)
		return err
	}
	return nil
}

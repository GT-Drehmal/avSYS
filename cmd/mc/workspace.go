package main

import (
	"os"
	"time"

	"github.com/GT-Drehmal/avSYS/internal/console"
)

// workspace is the console's backend in a server's workspace.
type workspace struct{}

// send types a line at the console by its pipe; where the pipe is not
// there (a game started before the panel made it), over RCON, whose
// answer comes back here and not in the log.
func (workspace) send(line string) (string, error) {
	if console.IsPipe(pipe) {
		return "", console.Send(pipe, line, 5*time.Second)
	}
	out, err := rconRun(line)
	if err != nil {
		return "", console.ErrNotRunning
	}
	return out, nil
}

func (workspace) state(since time.Time) status {
	var st status
	if o, err := ping(); err == nil {
		st.running, st.online = true, o
	} else {
		st.starting = console.IsPipe(pipe)
	}
	st.players = console.KnownPlayers(dataDir, st.online.Names)
	if info, err := os.Stat(treeFile); err == nil && info.ModTime().After(since) {
		if tree, err := console.LoadTree(treeFile); err == nil {
			st.tree, st.treeAt = tree, info.ModTime()
		}
	}
	return st
}

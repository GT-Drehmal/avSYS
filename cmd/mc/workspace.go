package main

import (
	"bufio"
	"io"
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
	// What runs, and since when: from the first lines of this run's log.
	if head := logHead(400); len(head) > 0 && (st.running || st.starting) {
		st.software = console.Software(head)
		if l, ok := console.ParseLog(head[0]); ok {
			st.started, _ = console.At(l.Time, time.Now())
		}
	}
	if info, err := os.Stat(treeFile); err == nil && info.ModTime().After(since) {
		if tree, err := console.LoadTree(treeFile); err == nil {
			st.tree, st.treeAt = tree, info.ModTime()
		}
	}
	return st
}

// logHead is the first lines of the log, up to n.
func logHead(n int) []string {
	f, err := os.Open(logFile)
	if err != nil {
		return nil
	}
	defer f.Close()
	var lines []string
	s := bufio.NewScanner(io.LimitReader(f, 256*1024))
	s.Buffer(make([]byte, 64*1024), 256*1024)
	for s.Scan() && len(lines) < n {
		lines = append(lines, s.Text())
	}
	return lines
}

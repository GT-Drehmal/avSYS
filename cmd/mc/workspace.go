package main

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/GT-Drehmal/avSYS/internal/console"
)

// workspace is the console's backend in a server's workspace.
type workspace struct {
	// run is what was read of the game's start, for the logs as they were.
	run     runInfo
	runFrom string
}

type runInfo struct {
	started  time.Time
	software string
}

// send types a line at the console by its pipe; where the pipe is not
// there (a game started before the panel made it), over RCON, whose
// answer comes back here and not in the log.
func (*workspace) send(line string) (string, error) {
	if console.IsPipe(pipe) {
		return "", console.Send(pipe, line, 5*time.Second)
	}
	out, err := rconRun(line)
	if err != nil {
		return "", console.ErrNotRunning
	}
	return out, nil
}

func (w *workspace) state(since time.Time) status {
	var st status
	if o, err := ping(); err == nil {
		st.running, st.online = true, o
	} else {
		st.starting = console.IsPipe(pipe)
	}
	st.players = console.KnownPlayers(dataDir, st.online.Names)
	// What runs, and since when: from the log it started in, read again
	// only when the logs have changed.
	if st.running || st.starting {
		run := w.runStart()
		st.software, st.started = run.software, run.started
	}
	if info, err := os.Stat(treeFile); err == nil && info.ModTime().After(since) {
		if tree, err := console.LoadTree(treeFile); err == nil {
			st.tree, st.treeAt = tree, info.ModTime()
		}
	}
	return st
}

// runStart is when the game started and what it is, from its logs. It is
// read again when a new log is begun, or the one it started in goes.
func (w *workspace) runStart() runInfo {
	dir := filepath.Dir(logFile)
	key := firstLine(logFile)
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			key += "|" + e.Name()
		}
	}
	if key != w.runFrom {
		w.runFrom, w.run = key, runInfo{}
		if at, software, ok := console.RunStart(dir, time.Now()); ok {
			w.run = runInfo{at, software}
		}
	}
	return w.run
}

// firstLine is the first line of a file, or "".
func firstLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	s := bufio.NewScanner(io.LimitReader(f, 64*1024))
	s.Scan()
	return s.Text()
}

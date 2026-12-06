package console

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
)

// History is the commands typed at a server's console, oldest first, kept
// in a file in the workspace's home, which is on the server's storage: each
// server has its own, and it is there the next time.
type History struct {
	Path  string
	Lines []string
}

// historyMax is how many commands are kept.
const historyMax = 1000

// HistoryPath is where a server's console history is kept: under
// $XDG_STATE_HOME, or ~/.local/state.
func HistoryPath() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(dir, "avsys", "console_history")
}

// LoadHistory reads the history kept at path; none where there is none.
func LoadHistory(path string) *History {
	h := &History{Path: path}
	if path == "" {
		return h
	}
	f, err := os.Open(path)
	if err != nil {
		return h
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	s.Buffer(make([]byte, 64*1024), 1<<20)
	for s.Scan() {
		if line := s.Text(); line != "" {
			h.Lines = append(h.Lines, line)
		}
	}
	if len(h.Lines) > historyMax {
		h.Lines = h.Lines[len(h.Lines)-historyMax:]
	}
	return h
}

// Add puts a command at the end, unless it is the one before, and keeps it.
func (h *History) Add(line string) {
	line = strings.TrimSpace(strings.ReplaceAll(line, "\n", " "))
	if line == "" || len(h.Lines) > 0 && h.Lines[len(h.Lines)-1] == line {
		return
	}
	h.Lines = append(h.Lines, line)
	if h.Path == "" {
		return
	}
	if len(h.Lines) > historyMax {
		// Written again whole now and then, so the file stays small.
		h.Lines = h.Lines[len(h.Lines)-historyMax*3/4:]
		_ = h.rewrite()
		return
	}
	_ = os.MkdirAll(filepath.Dir(h.Path), 0o700)
	f, err := os.OpenFile(h.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line + "\n")
}

func (h *History) rewrite() error {
	if err := os.MkdirAll(filepath.Dir(h.Path), 0o700); err != nil {
		return err
	}
	tmp := h.Path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(h.Lines, "\n")+"\n"), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, h.Path)
}

// Search is the newest command before index before (len(Lines) for the
// newest of all) that has query in it, in any case, and its index; -1
// where none has.
func (h *History) Search(query string, before int) (string, int) {
	q := strings.ToLower(query)
	for i := min(before, len(h.Lines)) - 1; i >= 0; i-- {
		if strings.Contains(strings.ToLower(h.Lines[i]), q) {
			return h.Lines[i], i
		}
	}
	return "", -1
}

package console

import (
	"bufio"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"time"
)

// The game starts a new log, latest.log, each time it starts and each day,
// and keeps the ones before as logs/2026-12-06-3.log.gz. What came before
// today's log, and when this run of the game began, are read from those.

// DayMark starts a line Tail sends that is not the log's: the day the
// lines after it were written on, as 2026-12-07.
const DayMark = "\x1eday "

// Day is the day a line from Tail marks, for one that marks one.
func Day(line string) (string, bool) {
	if len(line) > len(DayMark) && line[:len(DayMark)] == DayMark {
		return line[len(DayMark):], true
	}
	return "", false
}

type rotatedLog struct {
	path string
	day  time.Time
	n    int
}

var rotatedName = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2})-(\d+)\.log\.gz$`)

// rotatedLogs are the logs kept in dir, newest first.
func rotatedLogs(dir string) []rotatedLog {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var logs []rotatedLog
	for _, e := range entries {
		m := rotatedName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		day, err := time.ParseInLocation("2006-01-02", m[1], time.Local)
		if err != nil {
			continue
		}
		n, _ := strconv.Atoi(m[2])
		logs = append(logs, rotatedLog{filepath.Join(dir, e.Name()), day, n})
	}
	sort.Slice(logs, func(i, j int) bool {
		if !logs[i].day.Equal(logs[j].day) {
			return logs[i].day.After(logs[j].day)
		}
		return logs[i].n > logs[j].n
	})
	return logs
}

// readLines is up to max lines of a log, from its start, gzipped or not,
// reading no more than 64 MiB of it.
func readLines(path string, max int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var r io.Reader = f
	if filepath.Ext(path) == ".gz" {
		z, err := gzip.NewReader(f)
		if err != nil {
			return nil
		}
		defer z.Close()
		r = z
	}
	s := bufio.NewScanner(io.LimitReader(r, 64<<20))
	s.Buffer(make([]byte, 64*1024), 1<<20)
	var lines []string
	for s.Scan() && (max <= 0 || len(lines) < max) {
		lines = append(lines, s.Text())
	}
	return lines
}

// Backlog is up to n lines from before latest.log in dir, from the logs
// kept, oldest first: each log's after a DayMark with its day.
func Backlog(dir string, n int) []string {
	var parts [][]string
	for _, l := range rotatedLogs(dir) {
		if n <= 0 || len(parts) >= 20 {
			break
		}
		lines := readLines(l.path, 0)
		if len(lines) > n {
			lines = lines[len(lines)-n:]
		}
		n -= len(lines)
		parts = append(parts, append([]string{DayMark + l.day.Format("2006-01-02")}, lines...))
	}
	var out []string
	for i := len(parts) - 1; i >= 0; i-- {
		out = append(out, parts[i]...)
	}
	return out
}

var startLine = regexp.MustCompile(`Starting minecraft server version`)

// RunStart is when the game running now started, and what it is ("Fabric
// 1.21.1"), from the log it started in: latest.log in dir, or the newest of
// those kept that says it started, as the game starts a new log each time
// it starts. false where none says so.
func RunStart(dir string, now time.Time) (time.Time, string, bool) {
	const head = 5000
	if lines := readLines(filepath.Join(dir, "latest.log"), head); len(lines) > 0 {
		if clock, ok := startedAt(lines); ok {
			if at, ok := At(clock, now); ok {
				return at, Software(lines), true
			}
		}
	}
	for i, l := range rotatedLogs(dir) {
		if i >= 20 {
			break
		}
		lines := readLines(l.path, head)
		clock, ok := startedAt(lines)
		if !ok {
			continue
		}
		at, err := time.ParseInLocation("2006-01-02 15:04:05", l.day.Format("2006-01-02")+" "+clock, now.Location())
		if err != nil {
			return time.Time{}, "", false
		}
		// The log began the day before the game started in it: past midnight.
		if first, ok := firstClock(lines); ok && clock < first {
			at = at.AddDate(0, 0, 1)
		}
		return at, Software(lines), true
	}
	return time.Time{}, "", false
}

// startedAt is the time of the last line of lines that says the game
// started.
func startedAt(lines []string) (string, bool) {
	for i := len(lines) - 1; i >= 0; i-- {
		if startLine.MatchString(lines[i]) {
			if l, ok := ParseLog(lines[i]); ok {
				return l.Time, true
			}
		}
	}
	return "", false
}

func firstClock(lines []string) (string, bool) {
	for _, line := range lines {
		if l, ok := ParseLog(line); ok {
			return l.Time, true
		}
	}
	return "", false
}

package console

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Tail follows a log as tail -F does: the last lines of it first, then each
// line as it is written, from the start of a new file when the game starts
// a new log, and once the file is there where it is not yet. Lines are sent
// in batches, as they come.
func Tail(ctx context.Context, path string, last int, every time.Duration, out chan<- []string) {
	var (
		f       *os.File
		info    os.FileInfo
		partial []byte
		first   = true
	)
	defer func() {
		if f != nil {
			f.Close()
		}
	}()
	buf := make([]byte, 64*1024)
	for {
		if f == nil {
			if nf, err := os.Open(path); err == nil {
				f = nf
				info, _ = f.Stat()
				partial = nil
				if first && info != nil {
					lines, at := lastLines(f, info.Size(), last)
					_, _ = f.Seek(at, io.SeekStart)
					// Short, as just after the game or the day began: the
					// logs before it make up the rest.
					if len(lines) < last {
						back := Backlog(filepath.Dir(path), last-len(lines))
						if len(back) > 0 {
							day := time.Now()
							if clock, ok := firstClock(lines); ok {
								day, _ = At(clock, time.Now())
							}
							lines = append(append(back, DayMark+day.Format("2006-01-02")), lines...)
						}
					}
					if len(lines) > 0 && !send(ctx, out, lines) {
						return
					}
				}
			}
			first = false
		}
		if f != nil {
			var lines []string
			for {
				n, err := f.Read(buf)
				if n > 0 {
					partial = append(partial, buf[:n]...)
					for {
						i := bytes.IndexByte(partial, '\n')
						if i < 0 {
							break
						}
						lines = append(lines, string(bytes.TrimSuffix(partial[:i], []byte("\r"))))
						partial = partial[i+1:]
					}
				}
				if err != nil || n == 0 {
					break
				}
			}
			if len(lines) > 0 && !send(ctx, out, lines) {
				return
			}
			// A new log in its place, or this one cut short: read from the
			// start of what is there now.
			now, err := os.Stat(path)
			pos, _ := f.Seek(0, io.SeekCurrent)
			if err != nil || !os.SameFile(now, info) || now.Size() < pos {
				f.Close()
				f = nil
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func send(ctx context.Context, out chan<- []string, lines []string) bool {
	select {
	case out <- lines:
		return true
	case <-ctx.Done():
		return false
	}
}

// lastLines are the last n whole lines of a file of a size, and where what
// follows them starts.
func lastLines(f *os.File, size int64, n int) ([]string, int64) {
	if n <= 0 {
		return nil, size
	}
	const block = 64 * 1024
	var data []byte
	start := size
	for start > 0 && bytes.Count(data, []byte("\n")) <= n {
		step := min(block, start)
		start -= step
		chunk := make([]byte, step)
		if _, err := f.ReadAt(chunk, start); err != nil && !errors.Is(err, io.EOF) {
			break
		}
		data = append(chunk, data...)
	}
	// Up to the last newline: a line still being written is read with what
	// follows it.
	end := bytes.LastIndexByte(data, '\n')
	if end < 0 {
		return nil, start
	}
	lines := bytes.Split(data[:end], []byte("\n"))
	if start > 0 && len(lines) > 0 {
		lines = lines[1:] // cut short at the front
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = string(bytes.TrimSuffix(l, []byte("\r")))
	}
	return out, start + int64(end) + 1
}

// Message is an error as it is shown to the person at the console.
type Message string

func (m Message) Error() string { return string(m) }

// ErrNotTaken is a command the game did not take: it is not running, or is
// between two runs.
const ErrNotTaken = Message("The server did not take that: it may be restarting.")

// ErrNotRunning is a command sent while the game is not running.
const ErrNotRunning = Message("The server is not running.")

// Send types a line at the game's console, by its pipe. It waits a few
// seconds for the game to be reading it, which is what happens while the
// game is between two runs, and then gives up.
func Send(pipe, line string, wait time.Duration) error {
	deadline := time.Now().Add(wait)
	for {
		f, err := os.OpenFile(pipe, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			defer f.Close()
			// A game that is not reading what is already there is not
			// waited on for ever.
			_ = f.SetWriteDeadline(time.Now().Add(max(time.Until(deadline), time.Second)))
			if _, err := f.Write([]byte(line + "\n")); err != nil {
				return ErrNotTaken
			}
			return nil
		}
		// No one reading it yet.
		if !errors.Is(err, syscall.ENXIO) || time.Now().After(deadline) {
			return ErrNotTaken
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// IsPipe says whether the game's console pipe is there.
func IsPipe(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode()&os.ModeNamedPipe != 0
}

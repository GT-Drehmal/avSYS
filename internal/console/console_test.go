package console

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestCodes(t *testing.T) {
	for in, want := range map[string]string{
		"plain":                    "plain",
		"§cred":                    "\x1b[0m\x1b[91mred\x1b[0m",
		"§4dark §lbold§r again":    "\x1b[0m\x1b[31mdark \x1b[1mbold\x1b[0m again\x1b[0m",
		"§Aupper":                  "\x1b[0m\x1b[92mupper\x1b[0m",
		"§zgone":                   "gone",
		"end§":                     "end",
		"§x§f§f§a§a§0§0own":        "\x1b[0m\x1b[38;2;255;170;0mown\x1b[0m",
		"§x§fnot":                  "§fnot",
		"§kscrambled is as it is":  "scrambled is as it is",
		"§l§lbold once":            "\x1b[1mbold once\x1b[0m",
		"§nunder §mstruck §oslant": "\x1b[4munder \x1b[9mstruck \x1b[3mslant\x1b[0m",
	} {
		if in == "§x§fnot" {
			// Not six digits: the x is no code, and the rest is read on.
			want = "\x1b[0m\x1b[97mnot\x1b[0m"
		}
		if got := Codes(in); got != want {
			t.Errorf("Codes(%q) = %q, want %q", in, got, want)
		}
	}
	if got := StripCodes("§6gold §rand §lbold"); got != "gold and bold" {
		t.Errorf("StripCodes = %q", got)
	}
}

func TestStyle(t *testing.T) {
	cases := []struct {
		line string
		tone Tone
		want string
	}{
		{"[12:00:00] [Server thread/INFO]: Hello", ToneLog, "\x1b[2m[12:00:00] [Server thread/INFO]:\x1b[0m Hello"},
		{"[12:00:00 WARN]: Paper says", ToneLog, "\x1b[2m[12:00:00 WARN]:\x1b[0m\x1b[33m Paper says\x1b[0m"},
		{"[12:00:00] [Server thread/ERROR]: §cbad§r still red", ToneLog, "\x1b[2m[12:00:00] [Server thread/ERROR]:\x1b[0m\x1b[31m \x1b[0m\x1b[31m\x1b[91mbad\x1b[0m\x1b[31m still red\x1b[0m\x1b[31m\x1b[0m"},
		{"\tat net.minecraft.Foo", ToneLog, "    at net.minecraft.Foo"},
		{"list", ToneInput, "\x1b[38;5;141m> list\x1b[0m"},
		{"no", ToneError, "\x1b[31mno\x1b[0m"},
	}
	for _, c := range cases {
		if got := Style(c.line, c.tone); got != c.want {
			t.Errorf("Style(%q) = %q, want %q", c.line, got, c.want)
		}
		// Without colours, the line as it was, but for its codes.
		if plain := Plain(Style(c.line, c.tone)); strings.Contains(plain, "\x1b") {
			t.Errorf("Plain left %q", plain)
		}
	}
}

func TestCleanKeepsTheTerminalSafe(t *testing.T) {
	for in, want := range map[string]string{
		"chat \x1b]0;title\x07 here": "chat ]0;title here",
		"\x1b[2J cleared":            "[2J cleared",
		"c1 \u009b31m":               "c1 31m",
		"ok ✓ é":                     "ok ✓ é",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSaving(t *testing.T) {
	for line, want := range map[string]bool{
		"save-all":                         true,
		"SAVE-OFF":                         true,
		"/save-on":                         true,
		"minecraft:save-all flush":         true,
		"execute as @a run save-all":       true,
		"execute run minecraft:save-off":   true,
		"say save-all":                     false,
		"tellraw @a \"save-off\"":          false,
		"list":                             false,
		"execute as @a run say save-all x": false,
	} {
		if got := Saving(line); got != want {
			t.Errorf("Saving(%q) = %v", line, got)
		}
	}
}

func TestHistoryFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "history")
	h := LoadHistory(path)
	h.Add("list")
	h.Add("list")
	h.Add("  ")
	h.Add("say hi")
	again := LoadHistory(path)
	if !reflect.DeepEqual(again.Lines, []string{"list", "say hi"}) {
		t.Fatalf("kept %q", again.Lines)
	}
	if l, i := again.Search("LI", 2); l != "list" || i != 0 {
		t.Fatalf("Search = %q %d", l, i)
	}
	if _, i := again.Search("nothing", 2); i != -1 {
		t.Fatal("found what is not there")
	}
	for i := range historyMax + 10 {
		again.Add("cmd " + string(rune('a'+i%26)) + strings.Repeat("x", i%7))
	}
	if n := len(LoadHistory(path).Lines); n > historyMax || n < historyMax/2 {
		t.Fatalf("%d lines kept", n)
	}
}

func TestTail(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "latest.log")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan []string, 100)
	// Not there yet.
	go Tail(ctx, log, 2, 10*time.Millisecond, out)
	next := func() []string {
		t.Helper()
		var got []string
		deadline := time.After(2 * time.Second)
		for {
			select {
			case l := <-out:
				got = append(got, l...)
			case <-time.After(100 * time.Millisecond):
				if got != nil {
					return got
				}
			case <-deadline:
				t.Fatal("nothing came")
			}
		}
	}
	// Written once the follower has looked for it and found nothing.
	time.Sleep(100 * time.Millisecond)
	if err := os.WriteFile(log, []byte("one\ntwo\nthree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A file that comes later is read from its start.
	if got := next(); !reflect.DeepEqual(got, []string{"one", "two", "three"}) {
		t.Fatalf("first %q", got)
	}
	f, _ := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("four\nfi")
	if got := next(); !reflect.DeepEqual(got, []string{"four"}) {
		t.Fatalf("then %q", got)
	}
	f.WriteString("ve\r\n")
	f.Close()
	if got := next(); !reflect.DeepEqual(got, []string{"five"}) {
		t.Fatalf("a line written in two goes: %q", got)
	}
	// The game starts a new log in its place.
	os.Rename(log, filepath.Join(dir, "old.log"))
	os.WriteFile(log, []byte("new run\n"), 0o644)
	if got := next(); !reflect.DeepEqual(got, []string{"new run"}) {
		t.Fatalf("after a new log %q", got)
	}
}

func TestTailStartsWithTheLastLines(t *testing.T) {
	log := filepath.Join(t.TempDir(), "latest.log")
	var b strings.Builder
	for i := range 20000 {
		b.WriteString("line " + strings.Repeat("x", i%50) + "\n")
	}
	b.WriteString("last\n")
	os.WriteFile(log, []byte(b.String()), 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan []string, 1)
	go Tail(ctx, log, 30, 10*time.Millisecond, out)
	got := <-out
	if len(got) != 30 || got[29] != "last" || !strings.HasPrefix(got[0], "line ") {
		t.Fatalf("%d lines, ending %q", len(got), got[len(got)-1])
	}
}

func TestSend(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "console-in")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skip("no fifos here:", err)
	}
	if !IsPipe(pipe) {
		t.Fatal("not seen as a pipe")
	}
	// No one reading: given up on.
	start := time.Now()
	if err := Send(pipe, "list", 300*time.Millisecond); err != ErrNotTaken {
		t.Fatalf("Send with no reader: %v", err)
	}
	if time.Since(start) < 300*time.Millisecond {
		t.Fatal("did not wait for a reader")
	}
	// The game opens it a moment later, as it does when it starts.
	got := make(chan string)
	go func() {
		time.Sleep(300 * time.Millisecond)
		f, err := os.Open(pipe)
		if err != nil {
			got <- err.Error()
			return
		}
		defer f.Close()
		buf := make([]byte, 100)
		n, _ := f.Read(buf)
		got <- string(buf[:n])
	}()
	if err := Send(pipe, "say hi", 3*time.Second); err != nil {
		t.Fatal(err)
	}
	if s := <-got; s != "say hi\n" {
		t.Fatalf("the game read %q", s)
	}
}

// A game that has the pipe open but reads nothing is not waited on for ever.
func TestSendGivesUpOnAFullPipe(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "console-in")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skip("no fifos here:", err)
	}
	r, err := os.OpenFile(pipe, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	done := make(chan error, 1)
	go func() { done <- Send(pipe, strings.Repeat("x", 1<<20), 500*time.Millisecond) }()
	select {
	case err := <-done:
		if err != ErrNotTaken {
			t.Fatalf("Send = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waited on a pipe nothing reads")
	}
}

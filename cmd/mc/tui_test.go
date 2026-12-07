package main

import (
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/GT-Drehmal/avSYS/internal/console"
)

// The console's screens, as a terminal shows them, for what is typed and
// what the game writes: the screen is checked whole, without its colours,
// and where colours matter, with them.

type fakeGame struct {
	sent []string
	st   status
}

func (g *fakeGame) send(line string) (string, error) {
	g.sent = append(g.sent, line)
	if line == "list" {
		return "There are 0 of a max of 20 players online:", nil
	}
	return "", nil
}

func (g *fakeGame) state(time.Time) status { return g.st }

var clock = time.Date(2026, 12, 6, 12, 30, 0, 0, time.UTC)

func newTest(t *testing.T, width, height int) (*model, *fakeGame) {
	t.Helper()
	g := &fakeGame{st: status{running: true, software: "Fabric 1.21.4", started: clock.Add(-3*time.Hour - 12*time.Minute),
		online: console.Online{Count: 2, Max: 20, Names: []string{"Steve", "Alex"}}}}
	hist := console.LoadHistory(filepath.Join(t.TempDir(), "history"))
	m := newModel(g, "survival", true, hist, nil)
	m.now = func() time.Time { return clock }
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	m.Update(stateMsg(g.st))
	return m, g
}

// testTree is the game's commands with a mod's, as the panel puts them:
// the mod's first. Read once.
var testTree = sync.OnceValues(func() (*console.Node, error) {
	tree, err := console.LoadTree("../../web/tests/upstream/commands/1.21.4.json.gz")
	if err != nil {
		return nil, err
	}
	bingo, err := console.LoadTree("../../web/tests/upstream/commands/help/bingo.tree.json")
	if err != nil {
		return nil, err
	}
	modded := *tree
	modded.Children = nil
	for _, c := range bingo.Children {
		if g := tree.Children.Get(c.Name); g != nil {
			c.Node = g
		}
		modded.Children = append(modded.Children, c)
	}
	for _, c := range tree.Children {
		if bingo.Children.Get(c.Name) == nil {
			modded.Children = append(modded.Children, c)
		}
	}
	return &modded, nil
})

func withTree(t *testing.T, m *model) {
	t.Helper()
	tree, err := testTree()
	if err != nil {
		t.Fatal(err)
	}
	st := m.st
	st.tree, st.treeAt = tree, time.Now()
	st.players = console.Players{Online: []string{"Steve", "Alex"}}
	m.Update(stateMsg(st))
}

// screen is the screen without colours, the ends of its rows trimmed.
func screen(m *model) string {
	rows := strings.Split(console.Plain(m.View().Content), "\n")
	for i, r := range rows {
		rows[i] = strings.TrimRight(r, " ")
	}
	return strings.Join(rows, "\n")
}

func row(m *model, i int) string {
	rows := strings.Split(screen(m), "\n")
	if i < 0 {
		i += len(rows)
	}
	return rows[i]
}

// input is what is in the input box, without its sides.
func input(m *model) string {
	r := row(m, -3)
	return strings.TrimSpace(strings.Trim(r, "│"))
}

func typeIn(m *model, text string) {
	for _, r := range text {
		m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func press(m *model, code rune, mod tea.KeyMod) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: code, Mod: mod})
	return cmd
}

// run runs what a key started, as the program would, and gives its answer
// back to the model.
func run(m *model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	if msg := cmd(); msg != nil {
		m.Update(msg)
	}
}

func want(t *testing.T, m *model, golden string) {
	t.Helper()
	golden = strings.TrimPrefix(golden, "\n")
	if got := screen(m); got != golden {
		t.Fatalf("the screen is\n%s\n---- and should be\n%s", got, golden)
	}
}

var someLog = linesMsg{
	"[12:00:00] [Server thread/INFO]: Starting minecraft server version 1.21.4",
	"[12:00:01] [Worker-Main-4/INFO]: Preparing spawn area: 12%",
	"[12:10:00] [Server thread/INFO]: Steve joined the game",
	"[12:20:00] [Server thread/INFO]: Alex joined the game",
	"[12:21:00] [Server thread/INFO]: <Steve> anyone up for the nether? meet at the portal by spawn",
	"[12:22:00] [Server thread/WARN]: Can't keep up! Is the server overloaded? Running 2034ms or 40 ticks behind",
	"[12:23:00] [Server thread/ERROR]: Couldn't save chunk",
	"java.io.IOException: in use",
	"\tat net.minecraft.Foo.bar(Foo.java:12)",
	"\tat net.minecraft.Foo.baz(Foo.java:13)",
	"\tat net.minecraft.Foo.qux(Foo.java:14)",
	"[12:24:00] [Server thread/INFO]: [Not Secure] [Server] §6Welcome back!",
}

func TestScreen(t *testing.T) {
	m, _ := newTest(t, 110, 22)
	m.Update(someLog)
	want(t, m, `
 survival  ● running  ·  Fabric 1.21.4  ·  2/20 players                                             up 3h 12m
╭─ Log ──────────────────────────────────────────────────────────────────────────────╮╭─ Players ───── 2/20 ─╮
│ 12:00:00 INFO  Starting minecraft server version 1.21.4                            ││ ● Steve          20m │
│ 12:00:01 INFO  Worker-Main-4 Preparing spawn area: 12%                             ││ ● Alex           10m │
│ 12:10:00 INFO  Steve joined the game                                               ││                      │
│ 12:20:00 INFO  Alex joined the game                                                ││                      │
│ 12:21:00 INFO  Steve › anyone up for the nether? meet at the portal by spawn       ││                      │
│ 12:22:00 WARN  Can't keep up! Is the server overloaded? Running 2034ms or 40 ticks ││                      │
│                behind                                                              ││                      │
│ 12:23:00 ERROR Couldn't save chunk                                                 ││                      │
│                java.io.IOException: in use                                         ││                      │
│                    at net.minecraft.Foo.bar(Foo.java:12)                           ││                      │
│                ▸ 2 more lines · click or Ctrl-O                                    ││                      │
│ 12:24:00 INFO  Server › Welcome back!                                              ││                      │
│                                                                                    ││                      │
│                                                                                    ││                      │
│                                                                                    ││                      │
╰────────────────────────────────────────────────────────────────────────────────────╯╰──────────────────────╯
╭─ Console ──────────────────────────────────────────────────────────────────────────────────────────────────╮
│ ›                                                                                                          │
╰────────────────────────────────────────────────────────────────────────────────────────────────────────────╯
 Tab complete   ↑↓ history   ^R search history   ^F find in log   PgUp scroll   ^O stack traces   ^D leave`)
	// The stack trace opens with a click on it, and folds again.
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, Y: 12})
	if !strings.HasPrefix(row(m, 13), "│                    at net.minecraft.Foo.qux(Foo.java:14) ") {
		t.Fatalf("a click did not open the stack trace:\n%s", screen(m))
	}
	press(m, 'o', tea.ModCtrl)
	if !strings.Contains(screen(m), "▸ 2 more lines") {
		t.Fatalf("Ctrl-O did not fold it:\n%s", screen(m))
	}
}

// On a terminal 80 wide, the players' pane makes room for the log; on a
// small one, the boxes go.
func TestSmallScreens(t *testing.T) {
	m, _ := newTest(t, 80, 14)
	m.Update(someLog)
	want(t, m, `
 survival  ● running  ·  Fabric 1.21.4  ·  2/20 players               up 3h 12m
╭─ Log ────────────────────────────────────────────────────────────────────────╮
│ 12:22:00 WARN  Can't keep up! Is the server overloaded? Running 2034ms or 40 │
│                ticks behind                                                  │
│ 12:23:00 ERROR Couldn't save chunk                                           ┃
│                java.io.IOException: in use                                   ┃
│                    at net.minecraft.Foo.bar(Foo.java:12)                     ┃
│                ▸ 2 more lines · click or Ctrl-O                              ┃
│ 12:24:00 INFO  Server › Welcome back!                                        │
╰──────────────────────────────────────────────────────────────────────────────╯
╭─ Console ────────────────────────────────────────────────────────────────────╮
│ ›                                                                            │
╰──────────────────────────────────────────────────────────────────────────────╯
 Tab complete   ↑↓ history   ^R search history   ^F find in log   ^D leave`)
	m.Update(tea.WindowSizeMsg{Width: 44, Height: 10})
	want(t, m, `
 survival  ● running              up 3h 12m
         ticks behind
12:23:00 Couldn't save chunk
         java.io.IOException: in use
             at net.minecraft.Foo.bar(Foo.
         java:12)
         ▸ 2 more lines · click or Ctrl-O
12:24:00 Server › Welcome back!
›
 Tab complete   ↑↓ history   ^D leave`)
}

func TestTheLineIsNotBrokenByTheLog(t *testing.T) {
	m, g := newTest(t, 80, 14)
	typeIn(m, "say hel")
	for i := range 20 {
		m.Update(linesMsg{fmt.Sprintf("[12:00:%02d] [Server thread/INFO]: line %d", i, i)})
		typeIn(m, map[bool]string{true: "l", false: ""}[i == 10])
	}
	typeIn(m, "o")
	if input(m) != "› say hello" {
		t.Fatalf("the line is %q", input(m))
	}
	if !strings.HasPrefix(row(m, 8), "│ 12:00:19 INFO  line 19 ") {
		t.Fatalf("the last line of the log is %q", row(m, 8))
	}
	run(m, press(m, tea.KeyEnter, 0))
	if len(g.sent) != 1 || g.sent[0] != "say hello" {
		t.Fatalf("sent %q", g.sent)
	}
	if !strings.HasPrefix(row(m, 8), "│ › say hello ") || input(m) != "›" {
		t.Fatalf("after Enter the screen is\n%s", screen(m))
	}
}

func TestCompletion(t *testing.T) {
	m, g := newTest(t, 80, 16)
	withTree(t, m)
	typeIn(m, "ti")
	want(t, m, `
 survival  ● running  ·  Fabric 1.21.4  ·  2/20 players               up 3h 12m
╭─ Log ────────────────────────────────────────────────────────────────────────╮
│                                                                              │
│                                                                              │
│                                                                              │
│                                                                              │
│ ╭────────────────────────────╮                                               │
│ │ tick   freeze|query|rate|… │                                               │
│ │ time   add|query|set       │                                               │
│ │ title  <targets>           │                                               │
│ ╰────────────────────────────╯                                               │
╰──────────────────────────────────────────────────────────────────────────────╯
╭─ Console ────────────────────────────────────────────────────────────────────╮
│ › tick                                                                       │
╰──────────────────────────────────────────────────────────────────────────────╯
 ↑↓ choose   Tab take   Enter run   Esc close`)
	if !strings.Contains(m.View().Content, "\x1b["+sgrChosen+"m tick ") {
		t.Fatal("the first suggestion is not marked")
	}
	// The arrows mark another, which the ghost shows; Tab puts it in.
	press(m, tea.KeyDown, 0)
	if input(m) != "› time" || !strings.Contains(m.View().Content, "\x1b["+sgrChosen+"m time ") {
		t.Fatalf("Down marked %q\n%s", input(m), screen(m))
	}
	press(m, tea.KeyUp, 0)
	press(m, tea.KeyUp, 0)
	if input(m) != "› title" {
		t.Fatalf("Up went round to %q", input(m))
	}
	press(m, tea.KeyUp, 0)
	press(m, tea.KeyTab, 0)
	// In, with a space, and the next level offered.
	if input(m) != "› time add" || !strings.Contains(row(m, 7), "│ add    <time> ") || !strings.Contains(row(m, 9), "│ set    day|midnight|night|…|<time> │") {
		t.Fatalf("Tab took:\n%s", screen(m))
	}
	press(m, tea.KeyEscape, 0)
	if input(m) != "› time" || strings.Contains(screen(m), "<time>") {
		t.Fatalf("Esc:\n%s", screen(m))
	}
	// → at the end takes the one marked.
	typeIn(m, "s")
	press(m, tea.KeyRight, 0)
	if input(m) != "› time set day" || !strings.Contains(screen(m), "│ day         │") || !strings.Contains(screen(m), "│ <time> time │") {
		t.Fatalf("after time set:\n%s", screen(m))
	}
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	typeIn(m, "kill ")
	for _, p := range []string{"│ Steve  online ", "│ Alex   online ", "│ @a     all players "} {
		if !strings.Contains(screen(m), p) {
			t.Fatalf("%q is not offered:\n%s", p, screen(m))
		}
	}
	typeIn(m, "A")
	press(m, tea.KeyTab, 0)
	run(m, press(m, tea.KeyEnter, 0))
	if g.sent[0] != "kill Alex" {
		t.Fatalf("sent %q", g.sent)
	}
	// An argument with nothing to offer: what it wants, in its place.
	typeIn(m, "say ")
	if input(m) != "› say <message>" || !strings.Contains(screen(m), "│ <message> message │") {
		t.Fatalf("a message is hinted as\n%s", screen(m))
	}
}

// The popup is worked out from the line after every change: a word taken
// with Tab, or typed in full and a space after it, offers what comes next;
// back into the word, that word's level again.
func TestThePopupGoesOnWithTheLine(t *testing.T) {
	m, _ := newTest(t, 80, 16)
	withTree(t, m)
	typeIn(m, "bingo go")
	press(m, tea.KeyTab, 0)
	next := screen(m)
	if input(m) != "› bingo goal full_card" || !strings.Contains(next, "│ full_card ") || !strings.Contains(next, "│ <count> ") || strings.Contains(next, "│ goal ") {
		t.Fatalf("after Tab:\n%s", next)
	}
	// Back into the word: its own level, the word marked.
	press(m, tea.KeyBackspace, 0)
	if input(m) != "› bingo goal" || !strings.Contains(m.View().Content, "\x1b["+sgrChosen+"m goal ") {
		t.Fatalf("after Backspace:\n%s", screen(m))
	}
	// A space typed: the same as Tab gave.
	typeIn(m, " ")
	if screen(m) != next {
		t.Fatalf("a space typed shows\n%s\n---- not as Tab did\n%s", screen(m), next)
	}
	// A line from the history is not offered on until it is changed.
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m.hist.Add("time set ")
	m.histAt = len(m.hist.Lines)
	press(m, tea.KeyUp, 0)
	if input(m) != "› time set" || strings.Contains(screen(m), "│ day") {
		t.Fatalf("a line from the history:\n%s", screen(m))
	}
	typeIn(m, " n")
	if input(m) != "› time set night" || !strings.Contains(screen(m), "│ night ") {
		t.Fatalf("changed:\n%s", screen(m))
	}
}

// A word typed out in full, and one put in with Tab, leave the same line
// and the same popup.
func TestTypedOrTakenTheSame(t *testing.T) {
	for _, k := range []struct{ typed, taken string }{
		{"time set", "tim\tse\t"},
		{"bingo goal", "bing\tgo\t"},
		{"kill Steve", "kill St\t"},
		{"tp Steve", "tp Ste\t"},
	} {
		a, _ := newTest(t, 80, 16)
		withTree(t, a)
		b, _ := newTest(t, 80, 16)
		withTree(t, b)
		// Typed in full: the word's own item marked, as before Tab.
		typeIn(a, k.typed)
		parts := strings.SplitAfter(k.taken, "\t")
		for i, part := range parts {
			typeIn(b, strings.TrimSuffix(part, "\t"))
			if !strings.HasSuffix(part, "\t") {
				continue
			}
			// Before the last Tab, the word it will put in is marked and
			// its rest faint after what was typed: as when typed out.
			if i == len(parts)-2 && screen(b) != screen(a) {
				t.Fatalf("%q typed shows\n%s\n---- and before Tab\n%s", k.typed, screen(a), screen(b))
			}
			press(b, tea.KeyTab, 0)
		}
		typeIn(a, " ")
		if screen(a) != screen(b) || string(a.input) != string(b.input) || a.cursor != b.cursor {
			t.Fatalf("%q typed with a space shows\n%s\n---- and with Tab\n%s", k.typed, screen(a), screen(b))
		}
	}
}

func TestColours(t *testing.T) {
	m, _ := newTest(t, 80, 14)
	m.Update(linesMsg{
		"[12:00:01] [Server thread/WARN]: Can't keep up!",
		"[12:00:02] [Server thread/ERROR]: Broken",
		"[12:00:03] [Server thread/INFO]: §cRed §lbold§r plain",
		"[12:00:04] [Server thread/INFO]: <Steve> hello",
	})
	got := m.View().Content
	for _, s := range []string{
		"\x1b[" + sgrMuted + "m12:00:01" + reset,
		"\x1b[1;33mWARN " + reset,
		"\x1b[33mCan't keep up!",
		"\x1b[1;31mERROR" + reset,
		"\x1b[31mBroken",
		"\x1b[91mRed \x1b[1mbold\x1b[0m plain",
		"\x1b[" + sgrChat + "mSteve" + reset,
		"\x1b[32m● running",
	} {
		if !strings.Contains(got, s) {
			t.Errorf("%q is not on the screen:\n%q", s, got)
		}
	}
	// Without colour, as for NO_COLOR: the same, with no colours at all.
	m.colour = false
	m.Update(tea.WindowSizeMsg{Width: 81, Height: 14})
	got = m.View().Content
	if strings.Contains(got, "\x1b[3") || strings.Contains(got, "\x1b[9") || strings.Contains(got, "38;") {
		t.Fatalf("colours with NO_COLOR: %q", got)
	}
	if !strings.Contains(got, "Red bold plain") {
		t.Fatalf("the game's codes are not taken out: %q", got)
	}
}

func TestHistory(t *testing.T) {
	m, g := newTest(t, 80, 14)
	for _, c := range []string{"list", "/time set day", "say hi"} {
		typeIn(m, c)
		run(m, press(m, tea.KeyEnter, 0))
	}
	if strings.Join(g.sent, "|") != "list|time set day|say hi" {
		t.Fatalf("sent %q", g.sent)
	}
	// The answer over RCON is in the log, under the command.
	if !strings.Contains(screen(m), "│ › list ") || !strings.Contains(screen(m), "│   There are 0 of a max of 20 players online:") {
		t.Fatalf("the answer is not shown:\n%s", screen(m))
	}
	typeIn(m, "dra")
	press(m, tea.KeyUp, 0)
	if input(m) != "› say hi" {
		t.Fatalf("Up shows %q", input(m))
	}
	press(m, tea.KeyUp, 0)
	press(m, tea.KeyUp, 0)
	press(m, tea.KeyUp, 0)
	if input(m) != "› list" {
		t.Fatalf("Up at the oldest shows %q", input(m))
	}
	press(m, tea.KeyDown, 0)
	press(m, tea.KeyDown, 0)
	press(m, tea.KeyDown, 0)
	if input(m) != "› dra" {
		t.Fatalf("Down past the newest shows %q, not what was being typed", input(m))
	}
	// Ctrl-R finds a command by any part of it.
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	press(m, 'r', tea.ModCtrl)
	typeIn(m, "i")
	if input(m) != "› i  → say hi" || !strings.HasPrefix(row(m, -4), "╭─ Search history ─") {
		t.Fatalf("searching shows\n%s", screen(m))
	}
	press(m, 'r', tea.ModCtrl)
	if input(m) != "› i  → time set day" {
		t.Fatalf("searching further shows %q", input(m))
	}
	press(m, 'r', tea.ModCtrl)
	if input(m) != "› i  → list" {
		t.Fatalf("searching further shows %q", input(m))
	}
	run(m, press(m, tea.KeyEnter, 0))
	if g.sent[len(g.sent)-1] != "list" {
		t.Fatalf("Enter on a match sent %q", g.sent)
	}
	// Kept for the next time, in the server's own file.
	again := console.LoadHistory(m.hist.Path)
	if strings.Join(again.Lines, "|") != "list|time set day|say hi|list" {
		t.Fatalf("kept %q", again.Lines)
	}
}

func lines(m *model, from, to int) {
	for i := from; i < to; i++ {
		m.Update(linesMsg{fmt.Sprintf("[12:00:00] [Server thread/INFO]: line %d", i)})
	}
}

func TestScrollBack(t *testing.T) {
	m, _ := newTest(t, 60, 14)
	lines(m, 0, 30)
	press(m, tea.KeyPgUp, 0)
	want(t, m, `
 survival  ● running  ·  Fabric 1.21.4            up 3h 12m
╭─ Log ────────────────────────────────────────────────────╮
│ 12:00:00 INFO  line 17                                   │
│ 12:00:00 INFO  line 18                                   │
│ 12:00:00 INFO  line 19                                   │
│ 12:00:00 INFO  line 20                                   ┃
│ 12:00:00 INFO  line 21                                   │
│ 12:00:00 INFO  line 22                                   │
│ 12:00:00 INFO  line 23                                   │
╰──────────────── ↓ back to the end · Esc ─────────────────╯
╭─ Console ────────────────────────────────────────────────╮
│ ›                                                        │
╰──────────────────────────────────────────────────────────╯
 Tab complete   ↑↓ history   ^R search history   ^D leave`)
	m.Update(linesMsg{"[12:00:00] [Server thread/INFO]: line 30"})
	// What is in view stays; what came is counted.
	if row(m, 2) != "│ 12:00:00 INFO  line 17                                   │" || !strings.Contains(row(m, 9), " ↓ 1 new line · Esc ") {
		t.Fatalf("after a new line:\n%s", screen(m))
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if !strings.HasPrefix(row(m, 2), "│ 12:00:00 INFO  line 14 ") {
		t.Fatalf("the wheel scrolled to\n%s", screen(m))
	}
	press(m, tea.KeyEscape, 0)
	if !strings.HasPrefix(row(m, 8), "│ 12:00:00 INFO  line 30 ") {
		t.Fatalf("Esc went to\n%s", screen(m))
	}
}

func TestFindInLog(t *testing.T) {
	m, _ := newTest(t, 60, 14)
	lines(m, 0, 30)
	press(m, 'f', tea.ModCtrl)
	typeIn(m, "line 1")
	// Eleven lines have it; the newest is in the middle of the pane.
	if !strings.Contains(row(m, 1), " 11 matches ") || !strings.Contains(screen(m), "│ 12:00:00 INFO  line 19 ") || !strings.HasPrefix(row(m, -4), "╭─ Find in log ─") {
		t.Fatalf("finding:\n%s", screen(m))
	}
	if !strings.Contains(m.View().Content, "\x1b["+sgrFound+"mline 1"+reset+"9") {
		t.Fatalf("the match is not marked: %q", m.View().Content)
	}
	for range 10 {
		press(m, tea.KeyEnter, 0)
	}
	if !strings.Contains(screen(m), "│ 12:00:00 INFO  line 1 ") || strings.Contains(screen(m), "line 19 ") {
		t.Fatalf("Enter did not go to the oldest match:\n%s", screen(m))
	}
	press(m, tea.KeyEscape, 0)
	if m.look != nil || strings.Contains(m.View().Content, sgrFound) {
		t.Fatal("Esc did not close the search")
	}
}

func TestNotRunning(t *testing.T) {
	m, _ := newTest(t, 80, 14)
	m.Update(stateMsg(status{}))
	if row(m, 0) != " survival  ○ stopped" {
		t.Fatalf("header %q", row(m, 0))
	}
	m.Update(sentMsg{err: console.ErrNotRunning})
	if !strings.Contains(screen(m), "✗ The server is not running.") {
		t.Fatalf("not said:\n%s", screen(m))
	}
}

func TestLeaving(t *testing.T) {
	m, _ := newTest(t, 60, 14)
	typeIn(m, "x")
	if cmd := press(m, 'd', tea.ModCtrl); cmd != nil {
		t.Fatal("Ctrl-D with something typed leaves")
	}
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	if cmd := press(m, 'd', tea.ModCtrl); cmd == nil || cmd() != tea.Quit() {
		t.Fatal("Ctrl-D on an empty line does not leave")
	}
	if cmd := press(m, 'c', tea.ModCtrl); cmd == nil || cmd() != tea.Quit() {
		t.Fatal("Ctrl-C does not leave")
	}
}

// Commands typed while one is still on its way go after it, in order.
func TestCommandsGoInOrder(t *testing.T) {
	m, g := newTest(t, 60, 14)
	typeIn(m, "first")
	first := press(m, tea.KeyEnter, 0)
	typeIn(m, "second")
	if press(m, tea.KeyEnter, 0) != nil {
		t.Fatal("the second was sent before the first had gone")
	}
	// The first goes, and its answer sends the second.
	_, next := m.Update(first())
	if strings.Join(g.sent, "|") != "first" || next == nil {
		t.Fatalf("sent %q", g.sent)
	}
	run(m, next)
	if strings.Join(g.sent, "|") != "first|second" {
		t.Fatalf("sent %q", g.sent)
	}
}

// Scrolled back as far as the log goes, lines that push the oldest out do
// not take the view past the start.
func TestScrollStaysWithinWhatIsKept(t *testing.T) {
	m, _ := newTest(t, 60, 14)
	lines(m, 0, keep+10)
	m.scroll = m.maxScroll()
	lines(m, 0, 20)
	if m.scroll > m.maxScroll() {
		t.Fatalf("scrolled %d, past the %d there are", m.scroll, m.maxScroll())
	}
	if !strings.Contains(row(m, 2), "line") {
		t.Fatalf("an empty view:\n%s", screen(m))
	}
}

// Lines without a time go on from the entry before, and a long message
// wraps under itself, not under the time.
func TestWrapsUnderTheMessage(t *testing.T) {
	m, _ := newTest(t, 60, 14)
	m.Update(linesMsg{"[12:00:00] [Server thread/INFO]: " + strings.Repeat("word ", 20)})
	for _, r := range []int{3, 4} {
		if !strings.HasPrefix(row(m, r), "│                word") {
			t.Fatalf("row %d is not under the message:\n%s", r, screen(m))
		}
	}
}

// A word is not broken at its hyphen, as a negative number would be.
func TestWrapsAtSpaces(t *testing.T) {
	m, _ := newTest(t, 60, 14)
	m.Update(linesMsg{"[12:00:00] [Server thread/INFO]: Using random card seed: -424102926924917338"})
	if !strings.HasPrefix(row(m, 3), "│                -424102926924917338 ") {
		t.Fatalf("the number is broken:\n%s", screen(m))
	}
}

// A stack trace's line wraps after the dots in its names, each dot with
// the text before it, never on a row of its own: as one did in a log pane
// 76 wide.
func TestNoRowOfADot(t *testing.T) {
	m, _ := newTest(t, 104, 14)
	m.Update(linesMsg{
		"[12:00:00] [Server thread/ERROR]: Command failed",
		"java.lang.IllegalStateException: no player",
		"\tat me.jfenn.bingo.common.commands.CommandBuilder.getPlayerOrThrow(CommandBuilder.kt:154) ~[bingo-2.9.6+mc1.20.1.jar:?]",
	})
	want(t, m, `
 survival  ● running  ·  Fabric 1.21.4  ·  2/20 players                                       up 3h 12m
╭─ Log ────────────────────────────────────────────────────────────────────────╮╭─ Players ───── 2/20 ─╮
│ 12:00:00 ERROR Command failed                                                ││ ● Steve              │
│                java.lang.IllegalStateException: no player                    ││ ● Alex               │
│                    at me.jfenn.bingo.common.commands.CommandBuilder.         ││                      │
│                getPlayerOrThrow(CommandBuilder.kt:154) ~[bingo-2.9.6+mc1.20. ││                      │
│                1.jar:?]                                                      ││                      │
│                                                                              ││                      │
│                                                                              ││                      │
╰──────────────────────────────────────────────────────────────────────────────╯╰──────────────────────╯
╭─ Console ────────────────────────────────────────────────────────────────────────────────────────────╮
│ ›                                                                                                    │
╰──────────────────────────────────────────────────────────────────────────────────────────────────────╯
 Tab complete   ↑↓ history   ^R search history   ^F find in log   PgUp scroll   ^D leave`)
	// At every width, no row is a lone dot or starts with one.
	line := "    at me.jfenn.bingo.common.commands.CommandBuilder.getPlayerOrThrow(CommandBuilder.kt:154) ~[bingo-2.9.6+mc1.20.1.jar:?]"
	for w := 10; w <= 120; w++ {
		for _, r := range codeWrap(line, w) {
			if r := strings.TrimSpace(console.Plain(r)); r == "." || strings.HasPrefix(r, ".") || (r == "" && w < len(line)) {
				t.Fatalf("at %d wide, a row is %q: %q", w, r, codeWrap(line, w))
			}
		}
	}
}

// The keys a shell's line has, as readline has them: | is the cursor.
func TestLineEditing(t *testing.T) {
	ctrl, alt := tea.ModCtrl, tea.ModAlt
	for _, k := range []struct {
		name      string
		before    string
		code      rune
		mod       tea.KeyMod
		after     string
		yankAfter string
	}{
		{"Ctrl-A", "say hel|lo", 'a', ctrl, "|say hello", ""},
		{"Home", "say hel|lo", tea.KeyHome, 0, "|say hello", ""},
		{"Ctrl-E", "say |hello", 'e', ctrl, "say hello|", ""},
		{"End", "say |hello", tea.KeyEnd, 0, "say hello|", ""},
		{"Ctrl-B", "say h|ello", 'b', ctrl, "say |hello", ""},
		{"Left", "say h|ello", tea.KeyLeft, 0, "say |hello", ""},
		{"Right", "say h|ello", tea.KeyRight, 0, "say he|llo", ""},
		{"Alt-B", "say hello wor|ld", 'b', alt, "say hello |world", ""},
		{"Alt-F", "say |hello world", 'f', alt, "say hello| world", ""},
		{"Ctrl-Left", "say hello wor|ld", tea.KeyLeft, ctrl, "say hello |world", ""},
		{"Ctrl-Right", "say |hello world", tea.KeyRight, ctrl, "say hello| world", ""},
		{"Alt-Left", "say hello |world", tea.KeyLeft, alt, "say |hello world", ""},
		{"Alt-Right", "say| hello world", tea.KeyRight, alt, "say hello| world", ""},
		{"Ctrl-K", "say hel|lo world", 'k', ctrl, "say hel|", "say hello world|"},
		{"Ctrl-U", "say hel|lo world", 'u', ctrl, "|lo world", "say hel|lo world"},
		{"Ctrl-W", "say hello wor|ld", 'w', ctrl, "say hello |ld", "say hello wor|ld"},
		{"Alt-Backspace", "say hello |world", tea.KeyBackspace, alt, "say |world", "say hello |world"},
		{"Alt-D", "say |hello world", 'd', alt, "say | world", "say hello| world"},
		{"Ctrl-H", "say hel|lo", 'h', ctrl, "say he|lo", ""},
		{"Backspace", "say hel|lo", tea.KeyBackspace, 0, "say he|lo", ""},
		{"Delete", "say hel|lo", tea.KeyDelete, 0, "say hel|o", ""},
		{"Ctrl-D", "say hel|lo", 'd', ctrl, "say hel|o", ""},
		{"Ctrl-T", "say e|hllo", 't', ctrl, "say he|llo", ""},
		{"Ctrl-T at the end", "say hello ol|", 't', ctrl, "say hello lo|", ""},
	} {
		m, _ := newTest(t, 80, 16)
		at := strings.Index(k.before, "|")
		m.setLine(strings.Replace(k.before, "|", "", 1))
		m.cursor = len([]rune(k.before[:at]))
		m.edited()
		press(m, k.code, k.mod)
		line := func() string { return string(m.input[:m.cursor]) + "|" + string(m.input[m.cursor:]) }
		if line() != k.after {
			t.Errorf("%s: %q, not %q", k.name, line(), k.after)
			continue
		}
		// What was cut comes back where the cursor is.
		if k.yankAfter != "" {
			press(m, 'y', ctrl)
			if line() != k.yankAfter {
				t.Errorf("%s then Ctrl-Y: %q, not %q", k.name, line(), k.yankAfter)
			}
		}
	}
}

// Each edit works the popup out again, from the line as it is then.
func TestEditsGoOnWithThePopup(t *testing.T) {
	m, _ := newTest(t, 80, 16)
	withTree(t, m)
	typeIn(m, "time set day")
	press(m, 'w', tea.ModCtrl)
	press(m, 'w', tea.ModCtrl)
	if input(m) != "› time add" || !strings.Contains(screen(m), "│ set ") {
		t.Fatalf("after Ctrl-W twice:\n%s", screen(m))
	}
	press(m, 'y', tea.ModCtrl)
	if input(m) != "› time set day" || !strings.Contains(screen(m), "│ day ") {
		t.Fatalf("after Ctrl-Y:\n%s", screen(m))
	}
	press(m, 'a', tea.ModCtrl)
	press(m, 'f', tea.ModAlt)
	press(m, 'k', tea.ModCtrl)
	if input(m) != "› time" || !strings.Contains(screen(m), "│ time ") {
		t.Fatalf("after Ctrl-A Alt-F Ctrl-K:\n%s", screen(m))
	}
}

// Ctrl-L draws the screen again, at the end of the log, keeping what is
// there to scroll back to.
func TestCtrlL(t *testing.T) {
	m, _ := newTest(t, 60, 14)
	lines(m, 0, 30)
	press(m, tea.KeyPgUp, 0)
	cmd := press(m, 'l', tea.ModCtrl)
	if cmd == nil || cmd() != tea.ClearScreen() || m.scroll != 0 || len(m.entries) != 30 {
		t.Fatalf("Ctrl-L: scroll %d, %d entries", m.scroll, len(m.entries))
	}
}

// Any size the terminal says it is, down to nothing, draws, and the keys
// work: the console never falls over while a window is made small.
func TestEverySize(t *testing.T) {
	for w := 0; w <= 20; w++ {
		for h := 0; h <= 20; h++ {
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("%dx%d: %v", w, h, r)
					}
				}()
				m, _ := newTest(t, 80, 24)
				withTree(t, m)
				m.Update(someLog)
				m.Update(tea.WindowSizeMsg{Width: w, Height: h})
				for _, step := range []func(){
					func() {},
					func() { typeIn(m, "ti") },
					func() { press(m, tea.KeyDown, 0) },
					func() { press(m, tea.KeyTab, 0) },
					func() { press(m, tea.KeyPgUp, 0) },
					func() { m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp}) },
					func() { m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, Y: 1}) },
					func() { m.Update(linesMsg{"[12:30:00] [Server thread/INFO]: more"}) },
					func() { press(m, 'f', tea.ModCtrl); typeIn(m, "save") },
					func() { press(m, tea.KeyEscape, 0); press(m, 'r', tea.ModCtrl); typeIn(m, "t") },
					func() { press(m, tea.KeyEscape, 0) },
				} {
					step()
					v := m.View()
					if rows := strings.Count(v.Content, "\n") + 1; rows > max(h, 1) {
						t.Fatalf("%dx%d: %d rows drawn", w, h, rows)
					}
				}
			}()
		}
	}
}

// The day changing in the log is marked: between the logs kept and
// today's, and at midnight while the console is open.
func TestDaysInTheLog(t *testing.T) {
	m, _ := newTest(t, 80, 16)
	m.Update(linesMsg{
		console.DayMark + "2026-12-06",
		"[23:26:25] [Server thread/INFO]: Starting minecraft server version 1.20.1",
		console.DayMark + "2026-12-06",
		"[23:59:50] [Server thread/INFO]: Steve joined the game",
		console.DayMark + "2026-12-07",
		"[00:14:31] [Server thread/INFO]: Steve left the game",
		"[23:59:59] [Server thread/INFO]: late",
		"[00:00:05] [Server thread/INFO]: the next day",
	})
	got := strings.Join(strings.Split(screen(m), "\n")[2:9], "\n")
	want := `│ 23:26:25 INFO  Starting minecraft server version 1.20.1                      │
│ 23:59:50 INFO  Steve joined the game                                         │
│ ── 2026-12-07 ──                                                             │
│ 00:14:31 INFO  Steve left the game                                           │
│ 23:59:59 INFO  late                                                          │
│ ── 2026-12-08 ──                                                             │
│ 00:00:05 INFO  the next day                                                  │`
	if got != want {
		t.Fatalf("the log is\n%s\nnot\n%s", got, want)
	}
}

// When the game started and what it is come from the log it started in,
// kept after the log began again at midnight; read again when a new run
// starts a new log.
func TestRunAfterTheLogBeganAgain(t *testing.T) {
	dir := t.TempDir()
	was := logFile
	logFile = filepath.Join(dir, "latest.log")
	defer func() { logFile = was }()
	start := time.Now().Add(-50 * time.Minute).Truncate(time.Second)
	f, _ := os.Create(filepath.Join(dir, start.Format("2006-01-02")+"-1.log.gz"))
	z := gzip.NewWriter(f)
	fmt.Fprintf(z, "[%s] [main/INFO]: Loading Minecraft 1.20.1 with Fabric Loader 0.16.9\n", start.Format("15:04:05"))
	fmt.Fprintf(z, "[%s] [Server thread/INFO]: Starting minecraft server version 1.20.1\n", start.Format("15:04:05"))
	z.Close()
	f.Close()
	os.WriteFile(logFile, []byte("["+time.Now().Format("15:04:05")+"] [Server thread/INFO]: hello\n"), 0o644)
	w := &workspace{}
	if run := w.runStart(); !run.started.Equal(start) || run.software != "Fabric 1.20.1" {
		t.Fatalf("run %+v, not from %v", run, start)
	}
	// Shown as such.
	m, g := newTest(t, 80, 16)
	g.st.started, g.st.software = w.run.started, w.run.software
	m.now = time.Now
	m.Update(stateMsg(g.st))
	if !strings.Contains(row(m, 0), "Fabric 1.20.1") || !strings.Contains(row(m, 0), "up 50m") {
		t.Fatalf("the bar is %q", row(m, 0))
	}
	// Started again: a new log, read again.
	os.WriteFile(logFile, []byte("["+time.Now().Format("15:04:05")+"] [Server thread/INFO]: Starting minecraft server version 1.20.1\n"), 0o644)
	if run := w.runStart(); run.started.Equal(start) || run.software != "Minecraft 1.20.1" {
		t.Fatalf("after a new start, run %+v", run)
	}
}

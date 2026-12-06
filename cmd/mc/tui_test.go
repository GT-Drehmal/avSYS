package main

import (
	"fmt"
	"path/filepath"
	"strings"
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

func newTest(t *testing.T, width, height int) (*model, *fakeGame) {
	t.Helper()
	g := &fakeGame{st: status{running: true, online: console.Online{Count: 2, Max: 20, Names: []string{"Steve", "Alex"}}}}
	hist := console.LoadHistory(filepath.Join(t.TempDir(), "history"))
	m := newModel(g, "survival", true, hist, nil)
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	m.Update(stateMsg(g.st))
	return m, g
}

func withTree(t *testing.T, m *model) {
	t.Helper()
	tree, err := console.LoadTree("../../web/tests/upstream/commands/1.21.4.json.gz")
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

func TestScreen(t *testing.T) {
	m, _ := newTest(t, 60, 9)
	m.Update(linesMsg{
		"[12:00:00] [Server thread/INFO]: Starting minecraft server version 1.21.4",
		"[12:00:01] [Server thread/WARN]: Can't keep up!",
		"[12:00:02] [Server thread/INFO]: Thread RCON Client /127.0.0.1 started",
		"[12:00:03] [Server thread/INFO]: Done (3.2s)! For help, type \"help\"",
	})
	want(t, m, `
survival  ● running  ·  2 of 20 online: Steve, Alex
────────────────────────────────────────────────────────────
[12:00:00] [Server thread/INFO]: Starting minecraft server
version 1.21.4
[12:00:01] [Server thread/WARN]: Can't keep up!
[12:00:03] [Server thread/INFO]: Done (3.2s)! For help, type
"help"
>
↑↓ history · Ctrl-R search · PgUp/PgDn scroll · Ctrl-D leave`)
}

func TestTheLineIsNotBrokenByTheLog(t *testing.T) {
	m, g := newTest(t, 50, 8)
	typeIn(m, "say hel")
	for i := range 20 {
		m.Update(linesMsg{fmt.Sprintf("[12:00:%02d] [Server thread/INFO]: line %d", i, i)})
		typeIn(m, map[bool]string{true: "l", false: ""}[i == 10])
	}
	typeIn(m, "o")
	rows := strings.Split(screen(m), "\n")
	if rows[6] != "> say hello" {
		t.Fatalf("the line is %q", rows[6])
	}
	if rows[5] != "[12:00:19] [Server thread/INFO]: line 19" {
		t.Fatalf("the last line of the log is %q", rows[5])
	}
	run(m, press(m, tea.KeyEnter, 0))
	if len(g.sent) != 1 || g.sent[0] != "say hello" {
		t.Fatalf("sent %q", g.sent)
	}
	if rows := strings.Split(screen(m), "\n"); rows[5] != "> say hello" || rows[6] != ">" {
		t.Fatalf("after Enter the screen is\n%s", screen(m))
	}
}

func TestCompletion(t *testing.T) {
	m, g := newTest(t, 60, 8)
	withTree(t, m)
	typeIn(m, "ti")
	want(t, m, `
survival  ● running  ·  2 of 20 online: Steve, Alex
────────────────────────────────────────────────────────────




> tick
tick  time  title`)
	if !strings.Contains(m.View().Content, reverse+"tick"+reset) {
		t.Fatal("the chosen suggestion is not marked")
	}
	press(m, tea.KeyDown, 0)
	if rows := strings.Split(screen(m), "\n"); rows[6] != "> time" {
		t.Fatalf("Down chose %q", rows[6])
	}
	press(m, tea.KeyTab, 0)
	typeIn(m, "set ")
	// The argument expected, as the game shows it.
	want(t, m, `
survival  ● running  ·  2 of 20 online: Steve, Alex
────────────────────────────────────────────────────────────




> time set day
day  midnight  night  noon`)
	press(m, tea.KeyEscape, 0)
	want(t, m, `
survival  ● running  ·  2 of 20 online: Steve, Alex
────────────────────────────────────────────────────────────




> time set
<time> time`)
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	typeIn(m, "kill ")
	if rows := strings.Split(screen(m), "\n"); rows[7] != "Steve  Alex  @a  @e  @p  @r  @s" {
		t.Fatalf("players offered: %q", rows[7])
	}
	typeIn(m, "A")
	press(m, tea.KeyTab, 0)
	run(m, press(m, tea.KeyEnter, 0))
	if g.sent[0] != "kill Alex" {
		t.Fatalf("sent %q", g.sent)
	}
	typeIn(m, "say ")
	if rows := strings.Split(screen(m), "\n"); rows[6] != "> say <message>" || rows[7] != "<message> message" {
		t.Fatalf("a message is hinted as\n%s", screen(m))
	}
}

func TestColours(t *testing.T) {
	m, _ := newTest(t, 80, 8)
	m.Update(linesMsg{
		"[12:00:01] [Server thread/WARN]: Can't keep up!",
		"[12:00:02] [Server thread/ERROR]: Broken",
		"[12:00:03] [Server thread/INFO]: [Server] §cRed §lbold§r plain",
	})
	got := m.View().Content
	for _, s := range []string{"\x1b[33m Can't keep up!", "\x1b[31m Broken", "\x1b[91mRed \x1b[1mbold\x1b[0m plain", "\x1b[38;5;114m● running"} {
		if !strings.Contains(got, s) {
			t.Errorf("%q is not on the screen:\n%q", s, got)
		}
	}
	// Without colour, as for NO_COLOR: the same, with no colours at all.
	m.colour = false
	m.Update(tea.WindowSizeMsg{Width: 81, Height: 8})
	got = m.View().Content
	if strings.Contains(got, "\x1b[3") || strings.Contains(got, "\x1b[9") || strings.Contains(got, "38;") {
		t.Fatalf("colours with NO_COLOR: %q", got)
	}
	if !strings.Contains(got, "[Server] Red bold plain") {
		t.Fatalf("the game's codes are not taken out: %q", got)
	}
}

func TestHistory(t *testing.T) {
	m, g := newTest(t, 60, 8)
	for _, c := range []string{"list", "/time set day", "say hi"} {
		typeIn(m, c)
		run(m, press(m, tea.KeyEnter, 0))
	}
	if strings.Join(g.sent, "|") != "list|time set day|say hi" {
		t.Fatalf("sent %q", g.sent)
	}
	input := func() string { return strings.Split(screen(m), "\n")[6] }
	typeIn(m, "dra")
	press(m, tea.KeyUp, 0)
	if input() != "> say hi" {
		t.Fatalf("Up shows %q", input())
	}
	press(m, tea.KeyUp, 0)
	press(m, tea.KeyUp, 0)
	press(m, tea.KeyUp, 0)
	if input() != "> list" {
		t.Fatalf("Up at the oldest shows %q", input())
	}
	press(m, tea.KeyDown, 0)
	press(m, tea.KeyDown, 0)
	press(m, tea.KeyDown, 0)
	if input() != "> dra" {
		t.Fatalf("Down past the newest shows %q, not what was being typed", input())
	}
	// Ctrl-R finds a command by any part of it.
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	press(m, 'r', tea.ModCtrl)
	typeIn(m, "i")
	if input() != "(history) search: i  → say hi" {
		t.Fatalf("searching shows %q", input())
	}
	press(m, 'r', tea.ModCtrl)
	if input() != "(history) search: i  → time set day" {
		t.Fatalf("searching further shows %q", input())
	}
	press(m, 'r', tea.ModCtrl)
	if input() != "(history) search: i  → list" {
		t.Fatalf("searching further shows %q", input())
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

func TestScrollBack(t *testing.T) {
	m, _ := newTest(t, 40, 8)
	for i := range 30 {
		m.Update(linesMsg{fmt.Sprintf("line %d", i)})
	}
	press(m, tea.KeyPgUp, 0)
	want(t, m, `
survival  ● running  ·  2 of 20 online:
────────────────────────────────────────
line 23
line 24
line 25
 Scrolled back · Esc to go to the end
>
↑↓ history · Ctrl-R search · PgUp/PgDn s`)
	m.Update(linesMsg{"line 30"})
	// What is in view stays; what came is counted.
	if rows := strings.Split(screen(m), "\n"); rows[2] != "line 23" || rows[5] != " ↓ 1 new line · Esc to go to the end" {
		t.Fatalf("after a new line:\n%s", screen(m))
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if rows := strings.Split(screen(m), "\n"); rows[2] != "line 20" {
		t.Fatalf("the wheel scrolled to\n%s", screen(m))
	}
	press(m, tea.KeyEscape, 0)
	if rows := strings.Split(screen(m), "\n"); rows[5] != "line 30" {
		t.Fatalf("Esc went to\n%s", screen(m))
	}
}

func TestNotRunning(t *testing.T) {
	m, _ := newTest(t, 60, 6)
	m.Update(stateMsg(status{}))
	if rows := strings.Split(screen(m), "\n"); rows[0] != "survival  ○ not running" {
		t.Fatalf("header %q", rows[0])
	}
	m.Update(sentMsg{err: console.ErrNotRunning})
	if !strings.Contains(screen(m), "The server is not running.") {
		t.Fatalf("not said:\n%s", screen(m))
	}
}

func TestLeaving(t *testing.T) {
	m, _ := newTest(t, 60, 6)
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
	m, g := newTest(t, 60, 8)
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
	m, _ := newTest(t, 40, 8)
	for i := range keep + 10 {
		m.Update(linesMsg{fmt.Sprintf("line %d", i)})
	}
	m.scroll = m.maxScroll()
	for i := range 20 {
		m.Update(linesMsg{fmt.Sprintf("more %d", i)})
	}
	if m.scroll > m.maxScroll() {
		t.Fatalf("scrolled %d, past the %d there are", m.scroll, m.maxScroll())
	}
	if rows := strings.Split(screen(m), "\n"); rows[2] == "" {
		t.Fatalf("an empty view:\n%s", screen(m))
	}
}

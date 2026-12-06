package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/GT-Drehmal/avSYS/internal/console"
)

// The console on a terminal: the server's name, whether it runs and who is
// on at the top, its log in the middle, scrolling on its own, and the line
// commands are typed on at the bottom, which the log never breaks into,
// with what the game would take next below it.

// keep is how many lines of the log are kept to scroll back through.
const keep = 5000

// backend is what the console reaches outside itself, so that tests can
// stand in for the game.
type backend interface {
	// send types a line at the server console; output is the game's answer
	// where it comes back here (over RCON), and not in its log.
	send(line string) (output string, err error)
	// state is whether the game runs and who is on, the command tree and
	// the players to complete with, as they are now. tree is nil where it
	// has not changed since since.
	state(since time.Time) status
}

type status struct {
	running, starting bool
	online            console.Online
	tree              *console.Node
	treeAt            time.Time
	players           console.Players
}

type line struct {
	text string
	tone console.Tone
	// rows are the line as shown, wrapped to width.
	rows  []string
	width int
}

type search struct {
	query []rune
	// at is the history index of the match, len(history) for none yet.
	at    int
	match string
}

type model struct {
	b      backend
	name   string
	colour bool
	width  int
	height int

	lines []*line
	// scroll is how many rows up from the end the log is shown; unseen
	// lines came while it was.
	scroll, unseen int

	input  []rune
	cursor int

	st       status
	tree     *console.Node
	comp     *console.Completion
	selected int
	// quiet: the suggestions were put away (Esc), until the line changes.
	quiet bool

	hist *console.History
	// histAt is the history line shown, len(hist.Lines) for the one being
	// typed, kept in draft.
	histAt int
	draft  []rune
	find   *search

	// queue are commands typed while one before them is still being sent.
	queue   []string
	sending bool

	logs <-chan []string
}

type linesMsg []string
type stateMsg status
type tickMsg struct{}
type sentMsg struct {
	output string
	err    error
}

func newModel(b backend, name string, colour bool, hist *console.History, logs <-chan []string) *model {
	return &model{b: b, name: name, colour: colour, hist: hist, histAt: len(hist.Lines), logs: logs, width: 80, height: 24}
}

func runTUI() int {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	logs := make(chan []string)
	go console.Tail(ctx, logFile, keep/5, 200*time.Millisecond, logs)
	m := newModel(&workspace{}, serverName(), colourWanted(os.Stdout), console.LoadHistory(console.HistoryPath()), logs)
	if _, err := tea.NewProgram(m, tea.WithContext(ctx)).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(m.waitLines(), m.poll())
}

func (m *model) waitLines() tea.Cmd {
	if m.logs == nil {
		return nil
	}
	return func() tea.Msg {
		l, ok := <-m.logs
		if !ok {
			return nil
		}
		return linesMsg(l)
	}
}

func (m *model) poll() tea.Cmd {
	b, since := m.b, m.st.treeAt
	return func() tea.Msg { return stateMsg(b.state(since)) }
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.scroll = min(m.scroll, m.maxScroll())
	case linesMsg:
		for _, l := range msg {
			if console.RCONNoise.MatchString(l) {
				continue
			}
			m.add(l, console.ToneLog)
		}
		return m, m.waitLines()
	case stateMsg:
		st := status(msg)
		if st.tree == nil {
			st.tree, st.treeAt = m.st.tree, m.st.treeAt
		}
		m.st = st
		if st.tree != m.tree {
			m.tree = st.tree
			m.complete()
		}
		return m, tea.Tick(3*time.Second, func(time.Time) tea.Msg { return tickMsg{} })
	case tickMsg:
		return m, m.poll()
	case sentMsg:
		m.sending = false
		if msg.err != nil {
			m.add(msg.err.Error(), console.ToneError)
		}
		for _, l := range strings.Split(strings.TrimRight(msg.output, "\n"), "\n") {
			if l != "" {
				m.add(l, console.ToneOutput)
			}
		}
		return m, m.sendNext()
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			m.scrollBy(3)
		case tea.MouseWheelDown:
			m.scrollBy(-3)
		}
	case tea.PasteMsg:
		m.typeText(strings.ReplaceAll(strings.ReplaceAll(msg.Content, "\r", ""), "\n", " "))
	case tea.KeyPressMsg:
		return m, m.key(msg)
	}
	return m, nil
}

// add puts a line at the end of the log, keeping the view where it is when
// it is scrolled back.
func (m *model) add(text string, tone console.Tone) {
	l := &line{text: text, tone: tone}
	m.lines = append(m.lines, l)
	if len(m.lines) > keep {
		m.lines = m.lines[len(m.lines)-keep:]
	}
	if m.scroll > 0 {
		// No further back than what is kept.
		m.scroll = min(m.scroll+len(m.rowsOf(l)), m.maxScroll())
		m.unseen++
	}
}

func (m *model) rowsOf(l *line) []string {
	if l.rows == nil || l.width != m.width {
		styled := m.paint(console.Style(l.text, l.tone))
		l.rows = strings.Split(ansi.Wrap(styled, max(m.width, 1), ""), "\n")
		l.width = m.width
	}
	return l.rows
}

func (m *model) paint(s string) string { return paint(s, m.colour) }

// pane is how many rows the log has.
func (m *model) pane() int { return max(m.height-4, 1) }

func (m *model) maxScroll() int {
	rows := 0
	for _, l := range m.lines {
		rows += len(m.rowsOf(l))
	}
	return max(rows-m.pane(), 0)
}

func (m *model) scrollBy(n int) {
	m.scroll = max(0, min(m.scroll+n, m.maxScroll()))
	if m.scroll == 0 {
		m.unseen = 0
	}
}

func (m *model) toEnd() { m.scroll, m.unseen = 0, 0 }

// complete works out what can be typed at the cursor.
func (m *model) complete() {
	m.comp, m.selected = nil, 0
	if m.tree == nil || len(m.input) == 0 {
		return
	}
	text := string(m.input)
	c := console.Complete(m.tree, text, len(string(m.input[:m.cursor])), m.st.players)
	m.comp = &c
}

// suggesting says whether the suggestions are shown.
func (m *model) suggesting() bool {
	return m.comp != nil && len(m.comp.Suggestions) > 0 && !m.quiet && m.histAt == len(m.hist.Lines) && m.find == nil
}

func (m *model) edited() {
	m.quiet = false
	m.histAt = len(m.hist.Lines)
	m.complete()
}

func (m *model) typeText(s string) {
	r := []rune(s)
	m.input = append(m.input[:m.cursor], append(r, m.input[m.cursor:]...)...)
	m.cursor += len(r)
	m.edited()
}

func (m *model) setLine(s string) {
	m.input = []rune(s)
	m.cursor = len(m.input)
}

func (m *model) key(k tea.KeyPressMsg) tea.Cmd {
	if m.find != nil {
		return m.searchKey(k)
	}
	key := k.String()
	switch key {
	case "ctrl+c":
		return tea.Quit
	case "ctrl+d":
		if len(m.input) == 0 {
			return tea.Quit
		}
		if m.cursor < len(m.input) {
			m.input = append(m.input[:m.cursor], m.input[m.cursor+1:]...)
			m.edited()
		}
	case "enter":
		return m.submit()
	case "tab":
		if m.suggesting() {
			m.take(m.comp.Suggestions[m.selected])
		}
	case "shift+tab":
		if m.suggesting() {
			n := len(m.comp.Suggestions)
			m.selected = (m.selected + n - 1) % n
		}
	case "up", "down":
		if m.suggesting() {
			n := len(m.comp.Suggestions)
			if key == "down" {
				m.selected = (m.selected + 1) % n
			} else {
				m.selected = (m.selected + n - 1) % n
			}
			return nil
		}
		m.recall(key == "up")
	case "esc":
		switch {
		case m.suggesting():
			m.quiet = true
		case m.scroll > 0:
			m.toEnd()
		}
	case "pgup":
		m.scrollBy(m.pane() - 1)
	case "pgdown":
		m.scrollBy(-(m.pane() - 1))
	case "ctrl+end", "ctrl+home":
		if key == "ctrl+end" {
			m.toEnd()
		} else {
			m.scroll = m.maxScroll()
		}
	case "ctrl+r":
		m.find = &search{at: len(m.hist.Lines)}
		m.draft = append([]rune{}, m.input...)
	case "left", "ctrl+b":
		m.cursor = max(m.cursor-1, 0)
		m.complete()
	case "right", "ctrl+f":
		if m.cursor == len(m.input) && m.suggesting() {
			m.take(m.comp.Suggestions[m.selected])
			return nil
		}
		m.cursor = min(m.cursor+1, len(m.input))
		m.complete()
	case "home", "ctrl+a":
		m.cursor = 0
		m.complete()
	case "end", "ctrl+e":
		if m.cursor == len(m.input) && m.scroll > 0 {
			m.toEnd()
		}
		m.cursor = len(m.input)
		m.complete()
	case "alt+b", "ctrl+left":
		m.cursor = wordLeft(m.input, m.cursor)
		m.complete()
	case "alt+f", "ctrl+right":
		m.cursor = wordRight(m.input, m.cursor)
		m.complete()
	case "backspace", "ctrl+h":
		if m.cursor > 0 {
			m.input = append(m.input[:m.cursor-1], m.input[m.cursor:]...)
			m.cursor--
			m.edited()
		}
	case "delete":
		if m.cursor < len(m.input) {
			m.input = append(m.input[:m.cursor], m.input[m.cursor+1:]...)
			m.edited()
		}
	case "ctrl+w", "alt+backspace":
		at := wordLeft(m.input, m.cursor)
		m.input = append(m.input[:at], m.input[m.cursor:]...)
		m.cursor = at
		m.edited()
	case "ctrl+u":
		m.input = append([]rune{}, m.input[m.cursor:]...)
		m.cursor = 0
		m.edited()
	case "ctrl+k":
		m.input = m.input[:m.cursor]
		m.edited()
	default:
		if k.Text != "" && k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) == 0 {
			m.typeText(k.Text)
		}
	}
	return nil
}

func wordLeft(r []rune, at int) int {
	for at > 0 && r[at-1] == ' ' {
		at--
	}
	for at > 0 && r[at-1] != ' ' {
		at--
	}
	return at
}

func wordRight(r []rune, at int) int {
	for at < len(r) && r[at] == ' ' {
		at++
	}
	for at < len(r) && r[at] != ' ' {
		at++
	}
	return at
}

// take puts a suggestion in place of the word being typed.
func (m *model) take(s string) {
	text := string(m.input)
	value, cursor := console.Insert(text, len(string(m.input[:m.cursor])), *m.comp, s)
	m.input = []rune(value)
	m.cursor = utf8.RuneCountInString(value[:cursor])
	m.edited()
}

// recall shows the line before (or after) in the history.
func (m *model) recall(back bool) {
	n := len(m.hist.Lines)
	if n == 0 {
		return
	}
	if m.histAt == n && back {
		m.draft = append([]rune{}, m.input...)
	}
	switch {
	case back && m.histAt > 0:
		m.histAt--
	case !back && m.histAt < n:
		m.histAt++
	default:
		return
	}
	if m.histAt == n {
		m.setLine(string(m.draft))
	} else {
		m.setLine(m.hist.Lines[m.histAt])
	}
	m.comp = nil
}

func (m *model) searchKey(k tea.KeyPressMsg) tea.Cmd {
	f := m.find
	switch k.String() {
	case "ctrl+c", "ctrl+g", "esc":
		m.find = nil
		m.setLine(string(m.draft))
		m.edited()
	case "ctrl+r":
		if _, at := m.hist.Search(string(f.query), f.at); at >= 0 {
			f.at, f.match = at, m.hist.Lines[at]
		}
	case "backspace", "ctrl+h":
		if len(f.query) > 0 {
			f.query = f.query[:len(f.query)-1]
			m.research()
		}
	case "enter":
		m.find = nil
		if f.match == "" {
			m.setLine(string(m.draft))
			m.edited()
			return nil
		}
		m.setLine(f.match)
		return m.submit()
	case "left", "right", "tab", "home", "end", "ctrl+a", "ctrl+e", "up", "down":
		m.find = nil
		if f.match != "" {
			m.setLine(f.match)
		} else {
			m.setLine(string(m.draft))
		}
		m.edited()
	default:
		if k.Text != "" && k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) == 0 {
			f.query = append(f.query, []rune(k.Text)...)
			m.research()
		}
	}
	return nil
}

func (m *model) research() {
	f := m.find
	f.match, f.at = "", len(m.hist.Lines)
	if len(f.query) == 0 {
		return
	}
	if l, at := m.hist.Search(string(f.query), len(m.hist.Lines)); at >= 0 {
		f.match, f.at = l, at
	}
}

// submit types the line at the console.
func (m *model) submit() tea.Cmd {
	text := strings.TrimPrefix(strings.TrimSpace(string(m.input)), "/")
	m.setLine("")
	m.toEnd()
	if text == "" {
		m.edited()
		return nil
	}
	m.hist.Add(text)
	m.edited()
	m.add(text, console.ToneInput)
	if console.Held() && console.Saving(text) {
		m.add(console.HeldMessage, console.ToneError)
		return nil
	}
	m.queue = append(m.queue, text)
	return m.sendNext()
}

// sendNext sends the first command waiting, once the one before it has
// gone: they reach the game one at a time, in the order typed.
func (m *model) sendNext() tea.Cmd {
	if m.sending || len(m.queue) == 0 {
		return nil
	}
	text := m.queue[0]
	m.queue = m.queue[1:]
	m.sending = true
	b := m.b
	return func() tea.Msg {
		out, err := b.send(text)
		return sentMsg{out, err}
	}
}

func (m *model) View() tea.View {
	v := tea.NewView(m.screen())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = m.name + " console"
	x, y := m.cursorAt()
	v.Cursor = tea.NewCursor(x, y)
	v.Cursor.Shape = tea.CursorBar
	return v
}

// screen is everything on the screen, a row a line.
func (m *model) screen() string {
	rows := make([]string, 0, m.height)
	rows = append(rows, m.header(), m.paint(faint+strings.Repeat("─", m.width)+reset))
	pane := m.pane()
	shown := m.logRows(pane)
	if m.scroll > 0 && len(shown) > 0 {
		shown[len(shown)-1] = m.scrolled()
	}
	rows = append(rows, shown...)
	rows = append(rows, m.inputRow(), m.below())
	for i, r := range rows {
		rows[i] = ansi.Truncate(r, m.width, "")
	}
	return strings.Join(rows[:min(len(rows), max(m.height, 0))], "\n")
}

// logRows are the rows of the log in view, pane of them, blank above where
// the log is shorter.
func (m *model) logRows(pane int) []string {
	want := pane + m.scroll
	var rows []string
	for i := len(m.lines) - 1; i >= 0 && len(rows) < want; i-- {
		r := m.rowsOf(m.lines[i])
		rows = append(append([]string{}, r...), rows...)
	}
	end := max(len(rows)-m.scroll, 0)
	start := max(end-pane, 0)
	out := append([]string{}, rows[start:end]...)
	for len(out) < pane {
		out = append([]string{""}, out...)
	}
	return out
}

const (
	faint   = "\x1b[2m"
	reset   = "\x1b[0m"
	bold    = "\x1b[1m"
	reverse = "\x1b[7m"
	accent  = "\x1b[38;5;141m"
	green   = "\x1b[38;5;114m"
	yellow  = "\x1b[33m"
)

func (m *model) header() string {
	state := m.paint(faint + "○ not running" + reset)
	switch {
	case m.st.running:
		state = m.paint(green+"● running"+reset) + m.players()
	case m.st.starting:
		state = m.paint(yellow + "● starting" + reset)
	}
	return m.paint(bold+accent+m.name+reset) + "  " + state
}

func (m *model) players() string {
	o := m.st.online
	s := fmt.Sprintf("%d of %d online", o.Count, o.Max)
	if len(o.Names) > 0 {
		s += ": " + strings.Join(o.Names, ", ")
		if o.Count > len(o.Names) {
			s += fmt.Sprintf(" and %d more", o.Count-len(o.Names))
		}
	}
	return m.paint(faint+"  ·  "+reset) + s
}

func (m *model) scrolled() string {
	s := " Scrolled back · Esc to go to the end "
	if m.unseen > 0 {
		word := "lines"
		if m.unseen == 1 {
			word = "line"
		}
		s = fmt.Sprintf(" ↓ %d new %s · Esc to go to the end ", m.unseen, word)
	}
	return reverse + s + strings.Repeat(" ", max(m.width-ansi.StringWidth(s), 0)) + reset
}

const prompt = "> "

// inputRow is the line being typed, with the rest of the suggestion
// chosen, or the argument expected, faint after it; scrolled sideways to
// keep the cursor in view.
func (m *model) inputRow() string {
	if f := m.find; f != nil {
		s := "search: " + string(f.query)
		if f.match != "" {
			s += m.paint(faint+"  → "+reset) + f.match
		} else if len(f.query) > 0 {
			s += m.paint(faint + "  nothing found" + reset)
		}
		return m.paint(accent+"(history) "+reset) + s
	}
	text, _ := m.visibleInput()
	ghost := ""
	if m.comp != nil && m.cursor == len(m.input) && m.histAt == len(m.hist.Lines) && !m.quiet {
		chosen := ""
		if m.suggesting() {
			chosen = m.comp.Suggestions[m.selected]
		}
		ghost = console.Ghost(*m.comp, chosen)
	}
	return m.paint(accent+prompt+reset) + text + m.paint(faint+ghost+reset)
}

// visibleInput is the part of the line in view and the first rune of it.
func (m *model) visibleInput() (string, int) {
	room := max(m.width-ansi.StringWidth(prompt)-1, 1)
	from := 0
	for ansi.StringWidth(string(m.input[from:m.cursor])) > room {
		from++
	}
	text := string(m.input[from:])
	return ansi.Truncate(text, room, ""), from
}

func (m *model) cursorAt() (int, int) {
	y := min(m.height-2, 2+m.pane())
	if f := m.find; f != nil {
		return ansi.StringWidth("(history) search: " + string(f.query)), y
	}
	_, from := m.visibleInput()
	return ansi.StringWidth(prompt) + ansi.StringWidth(string(m.input[from:m.cursor])), y
}

// below is what goes under the line: the suggestions, the chosen one
// marked; or the arguments that go where the cursor is; or the keys.
func (m *model) below() string {
	if m.find != nil {
		return m.paint(faint + "Ctrl-R older · Enter runs · Esc back" + reset)
	}
	if m.suggesting() {
		return m.suggestionRow()
	}
	if m.comp != nil && len(m.comp.Hints) > 0 && m.histAt == len(m.hist.Lines) {
		var parts []string
		for _, h := range m.comp.Hints {
			p := console.HintText(h)
			if h.Type != "" {
				p += " " + m.paint(faint+h.Type+reset)
			}
			parts = append(parts, p)
		}
		return strings.Join(parts, m.paint(faint+"  or  "+reset))
	}
	keys := "Tab completes · ↑↓ history · Ctrl-R search · PgUp/PgDn scroll · Ctrl-D leaves"
	if m.tree == nil {
		keys = "↑↓ history · Ctrl-R search · PgUp/PgDn scroll · Ctrl-D leaves"
	}
	return m.paint(faint + keys + reset)
}

func (m *model) suggestionRow() string {
	s := m.comp.Suggestions
	// From the first that keeps the chosen one in view.
	start := 0
	for {
		w := 0
		for i := start; i <= m.selected; i++ {
			w += ansi.StringWidth(s[i]) + 2
		}
		if w <= m.width-6 || start == m.selected {
			break
		}
		start++
	}
	var b strings.Builder
	w := 0
	if start > 0 {
		b.WriteString(m.paint(faint + "… " + reset))
		w += 2
	}
	for i := start; i < len(s); i++ {
		item := s[i]
		if w+ansi.StringWidth(item)+2 > m.width-6 && i > m.selected {
			b.WriteString(m.paint(faint + fmt.Sprintf("+%d", len(s)-i) + reset))
			break
		}
		if i == m.selected {
			b.WriteString(reverse + item + reset)
		} else {
			b.WriteString(item)
		}
		b.WriteString("  ")
		w += ansi.StringWidth(item) + 2
	}
	return b.String()
}

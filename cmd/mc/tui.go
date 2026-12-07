package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/GT-Drehmal/avSYS/internal/console"
)

// The console on a terminal: a bar with the server, whether it runs, what
// it runs and for how long; its log in a pane of its own, with who is on
// beside it where there is room; the line commands are typed on in a box
// at the bottom, which the log never breaks into, with what can be typed
// next in a list above it; and the keys at the foot. view.go draws it.

// keep is how many entries of the log are kept to scroll back through.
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
	// software is the game and its loader, "Fabric 1.21.1"; started when
	// this run of it began.
	software string
	started  time.Time
	tree     *console.Node
	treeAt   time.Time
	players  console.Players
}

// entry is one entry of the log: a line, and the lines that go on from it
// without a time of their own, as a stack trace's do.
type entry struct {
	text  string
	extra []string
	tone  console.Tone
	// open: its extra lines are all shown, not folded.
	open bool

	// rows are the entry as shown, for the width, folding and search they
	// were drawn for.
	rows    []string
	drawnAt drawKey
}

type drawKey struct {
	width  int
	open   bool
	query  string
	extra  int
	colour bool
}

type search struct {
	query []rune
	// at is the history index of the match, len(history) for none yet.
	at    int
	match string
}

// finding is a search of the log.
type finding struct {
	query []rune
	// at is the entry of the match in view, -1 for none yet.
	at int
}

type model struct {
	b      backend
	name   string
	colour bool
	width  int
	height int
	now    func() time.Time

	entries []*entry
	// scroll is how many rows up from the end the log is shown; unseen
	// entries came while it was.
	scroll, unseen int

	input  []rune
	cursor int
	// killed is what Ctrl-K, Ctrl-U, Ctrl-W or Alt-D took out last, for
	// Ctrl-Y to put back.
	killed []rune

	st   status
	tree *console.Node
	// comp is what the line can go on with at the cursor, worked out again
	// at every change to it; selected is the suggestion marked, the first
	// of each new list.
	comp     *console.Completion
	selected int
	listKey  string
	// quiet: the suggestions were put away (Esc, or a line from the
	// history), until the line changes.
	quiet bool

	hist *console.History
	// histAt is the history line shown, len(hist.Lines) for the one being
	// typed, kept in draft.
	histAt int
	draft  []rune
	find   *search
	look   *finding

	// joined is when each player on joined, as the log says.
	joined map[string]time.Time
	// day is the day the log's last line was written on, 2026-12-07, and
	// clock its time: a time earlier than the one before is the next day.
	day, clock string

	// queue are commands typed while one before them is still being sent.
	queue   []string
	sending bool

	// rowEntry is the entry drawn on each row of the screen, for clicks.
	rowEntry map[int]*entry

	logs <-chan []string
}

type linesMsg []string
type stateMsg status
type tickMsg struct{}

// clockMsg redraws what counts time: how long the server and its players
// have been on.
type clockMsg struct{}

type sentMsg struct {
	output string
	err    error
}

func newModel(b backend, name string, colour bool, hist *console.History, logs <-chan []string) *model {
	return &model{b: b, name: name, colour: colour, hist: hist, histAt: len(hist.Lines), logs: logs,
		width: 80, height: 24, now: time.Now, joined: map[string]time.Time{}}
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
	return tea.Batch(m.waitLines(), m.poll(), tea.Tick(30*time.Second, func(time.Time) tea.Msg { return clockMsg{} }))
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
			m.addLog(l)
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
	case clockMsg:
		return m, tea.Tick(30*time.Second, func(time.Time) tea.Msg { return clockMsg{} })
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
	case tea.MouseClickMsg:
		if e := m.rowEntry[msg.Y]; e != nil && msg.Button == tea.MouseLeft && len(e.extra) > foldAfter {
			e.open = !e.open
			m.scroll = min(m.scroll, m.maxScroll())
		}
	case tea.PasteMsg:
		m.typeText(strings.ReplaceAll(strings.ReplaceAll(msg.Content, "\r", ""), "\n", " "))
	case tea.KeyPressMsg:
		return m, m.key(msg)
	}
	return m, nil
}

// addLog puts a line of the log at the end: an entry of its own, or the
// next line of the one before, where it has no time of its own.
func (m *model) addLog(line string) {
	if day, ok := console.Day(line); ok {
		m.newDay(day)
		m.clock = ""
		return
	}
	if l, ok := console.ParseLog(line); ok {
		switch {
		case m.day == "":
			if at, ok := console.At(l.Time, m.now()); ok {
				m.day = at.Format("2006-01-02")
			}
		case m.clock != "" && seconds(m.clock)-seconds(l.Time) > 60:
			if d, err := time.Parse("2006-01-02", m.day); err == nil {
				m.newDay(d.AddDate(0, 0, 1).Format("2006-01-02"))
			}
		}
		m.clock = l.Time
	}
	if last := m.last(); last != nil && last.tone == console.ToneLog && !console.Stamped(line) {
		before := m.entryRows(last)
		if len(last.extra) < 2000 {
			last.extra = append(last.extra, line)
		}
		if m.scroll > 0 {
			m.scroll = min(m.scroll+m.entryRows(last)-before, m.maxScroll())
		}
		return
	}
	if l, ok := console.ParseLog(line); ok {
		if name, joined, ok := console.JoinOrLeave(l.Message); ok {
			if at, ok := console.At(l.Time, m.now()); ok && joined {
				m.joined[name] = at
			} else if !joined {
				delete(m.joined, name)
			}
		}
	}
	m.add(line, console.ToneLog)
}

// newDay marks where the log goes on to another day.
func (m *model) newDay(day string) {
	if m.day != "" && day != m.day {
		m.add("── "+day+" ──", console.ToneNote)
	}
	m.day = day
}

// seconds is a log line's time of day, 12:00:00, in seconds.
func seconds(clock string) int {
	t, err := time.Parse("15:04:05", clock)
	if err != nil {
		return 0
	}
	return t.Hour()*3600 + t.Minute()*60 + t.Second()
}

func (m *model) last() *entry {
	if len(m.entries) == 0 {
		return nil
	}
	return m.entries[len(m.entries)-1]
}

// add puts an entry at the end of the log, keeping the view where it is
// when it is scrolled back.
func (m *model) add(text string, tone console.Tone) {
	e := &entry{text: text, tone: tone}
	m.entries = append(m.entries, e)
	if len(m.entries) > keep {
		m.entries = m.entries[len(m.entries)-keep:]
	}
	if m.scroll > 0 {
		// No further back than what is kept.
		m.scroll = min(m.scroll+m.entryRows(e), m.maxScroll())
		m.unseen++
	}
}

func (m *model) maxScroll() int {
	return max(m.totalRows()-m.layout().logH, 0)
}

func (m *model) totalRows() int {
	n := 0
	for _, e := range m.entries {
		n += m.entryRows(e)
	}
	return n
}

func (m *model) entryRows(e *entry) int { return len(m.draw(e)) }

func (m *model) scrollBy(n int) {
	m.scroll = max(0, min(m.scroll+n, m.maxScroll()))
	if m.scroll == 0 {
		m.unseen = 0
	}
}

func (m *model) toEnd() { m.scroll, m.unseen = 0, 0 }

// complete works out what can be typed at the cursor, as the line is now:
// a new list starts with its first marked.
func (m *model) complete() {
	m.comp = nil
	key := ""
	if m.tree != nil && len(m.input) > 0 {
		c := console.Complete(m.tree, string(m.input), len(string(m.input[:m.cursor])), m.st.players)
		m.comp = &c
		key = fmt.Sprint(c.Start, c.Suggestions, c.Hints)
	}
	if key != m.listKey {
		m.listKey, m.selected = key, 0
	}
}

// choices is the completion shown above the line: what it can go on with,
// or the argument it wants; nil when there is none, or it was put away.
func (m *model) choices() *console.Completion {
	if m.comp != nil && (len(m.comp.Suggestions) > 0 || len(m.comp.Hints) > 0) && !m.quiet && m.find == nil && m.look == nil {
		return m.comp
	}
	return nil
}

// picking says whether there are suggestions to choose among with the
// arrows, rather than the history.
func (m *model) picking() bool {
	c := m.choices()
	return c != nil && len(c.Suggestions) > 0
}

// chosen is the suggestion marked.
func (m *model) chosen() string {
	return m.comp.Suggestions[min(m.selected, len(m.comp.Suggestions)-1)]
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

// take puts a suggestion in place of the word being typed, and goes on.
func (m *model) take(s string) {
	value, cursor := console.Insert(string(m.input), len(string(m.input[:m.cursor])), *m.comp, s)
	m.input = []rune(value)
	m.cursor = utf8.RuneCountInString(value[:cursor])
	m.edited()
}

func (m *model) key(k tea.KeyPressMsg) tea.Cmd {
	if m.find != nil {
		return m.searchKey(k)
	}
	if m.look != nil {
		return m.lookKey(k)
	}
	key := k.String()
	// With suggestions shown, as the panel's Console has them: the arrows
	// mark one, Tab (or → at the end) puts it in, and the list goes on
	// from the line as it is then.
	if m.picking() {
		n := len(m.comp.Suggestions)
		switch key {
		case "down":
			m.selected = (min(m.selected, n-1) + 1) % n
			return nil
		case "up", "shift+tab":
			m.selected = (min(m.selected, n-1) + n - 1) % n
			return nil
		case "tab":
			m.take(m.chosen())
			return nil
		case "right":
			if m.cursor == len(m.input) {
				m.take(m.chosen())
				return nil
			}
		}
	}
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
	case "up", "down":
		m.recall(key == "up")
	case "esc":
		switch {
		case m.choices() != nil:
			m.quiet = true
		case m.scroll > 0:
			m.toEnd()
		}
	case "pgup":
		m.scrollBy(m.layout().logH - 1)
	case "pgdown":
		m.scrollBy(-(m.layout().logH - 1))
	case "ctrl+end":
		m.toEnd()
	case "ctrl+home":
		m.scroll = m.maxScroll()
	case "ctrl+l":
		// Drawn again from nothing, at the end of the log; what is kept to
		// scroll back through stays.
		m.toEnd()
		return tea.ClearScreen
	case "ctrl+o":
		// Every stack trace in the log, open, or all folded again.
		open := true
		for _, e := range m.entries {
			if len(e.extra) > foldAfter && e.open {
				open = false
				break
			}
		}
		for _, e := range m.entries {
			e.open = open
		}
		m.scroll = min(m.scroll, m.maxScroll())
	case "ctrl+r":
		m.find = &search{at: len(m.hist.Lines)}
		m.draft = append([]rune{}, m.input...)
	case "ctrl+f":
		m.look = &finding{at: -1}
	case "left", "ctrl+b":
		m.cursor = max(m.cursor-1, 0)
		m.complete()
	case "right":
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
	case "alt+b", "ctrl+left", "alt+left":
		m.cursor = wordLeft(m.input, m.cursor)
		m.complete()
	case "alt+f", "ctrl+right", "alt+right":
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
		m.cut(wordLeft(m.input, m.cursor), m.cursor)
	case "alt+d":
		m.cut(m.cursor, wordRight(m.input, m.cursor))
	case "ctrl+u":
		m.cut(0, m.cursor)
	case "ctrl+k":
		m.cut(m.cursor, len(m.input))
	case "ctrl+y":
		if len(m.killed) > 0 {
			m.typeText(string(m.killed))
		}
	case "ctrl+t":
		// The two characters before the cursor change places; at the end
		// of the line, the last two.
		if n := len(m.input); n >= 2 && m.cursor > 0 {
			at := min(m.cursor, n-1)
			m.input[at-1], m.input[at] = m.input[at], m.input[at-1]
			m.cursor = at + 1
			m.edited()
		}
	default:
		if k.Text != "" && k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) == 0 {
			m.typeText(k.Text)
		}
	}
	return nil
}

// cut takes the line from one place to another out, to put back with
// Ctrl-Y.
func (m *model) cut(from, to int) {
	if from >= to {
		return
	}
	m.killed = append([]rune{}, m.input[from:to]...)
	m.input = append(m.input[:from:from], m.input[to:]...)
	m.cursor = from
	m.edited()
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
	// Worked out for the line shown, but not shown until it is changed:
	// the arrows go on through the history.
	m.complete()
	m.quiet = true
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

// lookKey is a key while the log is searched: what is typed is looked
// for, and Enter goes to the match before.
func (m *model) lookKey(k tea.KeyPressMsg) tea.Cmd {
	f := m.look
	switch k.String() {
	case "ctrl+c", "ctrl+g", "esc":
		m.look = nil
	case "enter", "ctrl+f", "up":
		m.goToMatch(-1)
	case "down":
		m.goToMatch(1)
	case "backspace", "ctrl+h":
		if len(f.query) > 0 {
			f.query = f.query[:len(f.query)-1]
			f.at = -1
			m.goToMatch(-1)
		}
	case "pgup":
		m.scrollBy(m.layout().logH - 1)
	case "pgdown":
		m.scrollBy(-(m.layout().logH - 1))
	default:
		if k.Text != "" && k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) == 0 {
			f.query = append(f.query, []rune(k.Text)...)
			f.at = -1
			m.goToMatch(-1)
		}
	}
	m.scroll = min(m.scroll, m.maxScroll())
	return nil
}

// matches says whether an entry has what the log is searched for.
func (m *model) matches(e *entry) bool {
	q := m.query()
	if q == "" {
		return false
	}
	if strings.Contains(strings.ToLower(console.StripCodes(e.text)), q) {
		return true
	}
	for _, x := range e.extra {
		if strings.Contains(strings.ToLower(x), q) {
			return true
		}
	}
	return false
}

// query is what the log is searched for, in lower case; "" for nothing.
func (m *model) query() string {
	if m.look == nil {
		return ""
	}
	return strings.ToLower(string(m.look.query))
}

// matchCount is how many entries have what the log is searched for.
func (m *model) matchCount() int {
	n := 0
	for _, e := range m.entries {
		if m.matches(e) {
			n++
		}
	}
	return n
}

// goToMatch scrolls to the entry before (-1) or after (1) the one in view
// that has what is looked for, and puts it in the middle of the pane.
func (m *model) goToMatch(dir int) {
	f := m.look
	i := f.at
	if i < 0 || i >= len(m.entries) {
		i = len(m.entries)
	}
	for i += dir; i >= 0 && i < len(m.entries); i += dir {
		if m.matches(m.entries[i]) {
			f.at = i
			after := 0
			for _, e := range m.entries[i+1:] {
				after += m.entryRows(e)
			}
			m.scroll = max(0, min(after-m.layout().logH/2+m.entryRows(m.entries[i]), m.maxScroll()))
			return
		}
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

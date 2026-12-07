package main

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/GT-Drehmal/avSYS/internal/console"
)

// Drawing the console. Colours are the terminal's own sixteen, so they
// follow its theme, light or dark; without colour (NO_COLOR) the same
// screen is drawn with none, and what is chosen is shown reversed.

const (
	reset      = "\x1b[0m"
	sgrDim     = "2"
	sgrBold    = "1"
	sgrMuted   = "90"
	sgrAccent  = "35"
	sgrGreen   = "32"
	sgrYellow  = "33"
	sgrRed     = "31"
	sgrChat    = "1;96"
	sgrChosen  = "35;7"
	sgrFound   = "33;7"
	sgrReverse = "7"
)

// foldAfter is how many lines of a stack trace show before it is folded.
const foldAfter = 2

// The pane of players is shown from wideFrom columns on: the panel's
// terminal is 98 wide on most screens. It is narrower until roomy.
const (
	wideFrom   = 96
	roomy      = 120
	sideNarrow = 24
	sideWide   = 28
)

// sty is s in a style, where there are colours.
func (m *model) sty(code, s string) string {
	if !m.colour || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + reset
}

// mark is s marked as chosen or found: in colour, or reversed without.
func (m *model) mark(code, s string) string {
	if !m.colour {
		code = sgrReverse
	}
	return "\x1b[" + code + "m" + s + reset
}

// frame is where everything goes on a screen of the size the model has.
type frame struct {
	// compact: too small for boxes, the log takes the whole width; tiny:
	// too small for the bar and the keys too, only the log and the line.
	compact, tiny bool
	// boxW is the width of the log's box; side that of the players'.
	boxW, side int
	// The log's rows, and where they start.
	logX, logY, logW, logH int
	// inputTop is the input box's first row; inputY the row typed on, and
	// inputX the column it starts in.
	inputTop, inputY, inputX int
}

func (m *model) layout() frame {
	w, h := max(m.width, 1), max(m.height, 1)
	if w < 12 || h < 4 {
		return frame{compact: true, tiny: true, boxW: w, logW: w, logH: h - 1, inputTop: h - 1, inputY: h - 1}
	}
	if w < 60 || h < 14 {
		return frame{compact: true, boxW: w, logX: 0, logY: 1, logW: w, logH: max(h-3, 1), inputTop: h - 2, inputY: h - 2, inputX: 0}
	}
	f := frame{boxW: w, logY: 2, logH: h - 7, inputTop: h - 4, inputY: h - 3, inputX: 2}
	if w >= wideFrom {
		f.side = sideNarrow
		if w >= roomy {
			f.side = sideWide
		}
		f.boxW = w - f.side
	}
	f.logX, f.logW = 2, f.boxW-4
	return f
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
	f := m.layout()
	w, h := max(m.width, 1), max(m.height, 1)
	rows := make([]string, h)
	m.rowEntry = map[int]*entry{}
	logRows, from, total := m.logView(f)
	if f.tiny {
		copy(rows, logRows)
		rows[f.inputY] = m.inputLine(w)
		for i, r := range rows {
			rows[i] = pad(r, w)
		}
		return strings.Join(rows, "\n")
	}
	rows[0] = m.titleBar(w)
	if f.compact {
		for i, r := range logRows {
			rows[f.logY+i] = r
		}
		if m.scroll > 0 {
			rows[f.logY+f.logH-1] = m.pill()
		}
	} else {
		m.logBox(rows, f, logRows, from, total)
		if f.side > 0 {
			m.sidePane(rows, f)
		}
		m.inputBox(rows, f, w)
	}
	if f.compact {
		rows[f.inputY] = m.inputLine(w)
	}
	rows[h-1] = m.footer(w)
	for i, r := range rows {
		rows[i] = pad(r, w)
	}
	m.popup(rows, f, w)
	return strings.Join(rows, "\n")
}

// pad is s cut or filled to w cells.
func pad(s string, w int) string {
	s = ansi.Truncate(s, w, "")
	if n := ansi.StringWidth(s); n < w {
		s += strings.Repeat(" ", w-n)
	}
	return s
}

func (m *model) titleBar(w int) string {
	left := " " + m.sty("1;"+sgrAccent, m.name) + "  "
	switch {
	case m.st.running:
		left += m.sty(sgrGreen, "● running")
	case m.st.starting:
		left += m.sty(sgrYellow, "● starting")
	default:
		left += m.sty(sgrMuted, "○ stopped")
	}
	var parts []string
	if s := m.st.software; s != "" {
		parts = append(parts, s)
	} else if v := m.st.online.Version; v != "" && m.st.running {
		parts = append(parts, v)
	}
	if m.st.running {
		parts = append(parts, fmt.Sprintf("%d/%d players", m.st.online.Count, m.st.online.Max))
	}
	right := ""
	if (m.st.running || m.st.starting) && !m.st.started.IsZero() {
		right = m.sty(sgrMuted, "up "+since(m.now().Sub(m.st.started))) + " "
	}
	sep := m.sty(sgrMuted, "  ·  ")
	for len(parts) >= 0 {
		line := left
		for _, p := range parts {
			line += sep + p
		}
		if ansi.StringWidth(line)+ansi.StringWidth(right) <= w || len(parts) == 0 {
			gap := max(w-ansi.StringWidth(line)-ansi.StringWidth(right), 1)
			return line + strings.Repeat(" ", gap) + right
		}
		parts = parts[:len(parts)-1]
	}
	return left
}

// since is a time on, in short: 45s, 12m, 3h 12m, 2d 4h.
func since(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", max(int(d.Seconds()), 0))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh %dm", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%dd %dh", int(d.Hours())/24, int(d.Hours())%24)
}

// logView is the log's rows in view, from the first row of all shown,
// and how many rows there are in all.
func (m *model) logView(f frame) ([]string, int, int) {
	type row struct {
		text string
		e    *entry
	}
	total := m.totalRows()
	want := f.logH + m.scroll
	var rows []row
	for i := len(m.entries) - 1; i >= 0 && len(rows) < want; i-- {
		e := m.entries[i]
		var these []row
		for _, r := range m.draw(e) {
			these = append(these, row{r, e})
		}
		rows = append(these, rows...)
	}
	end := max(len(rows)-m.scroll, 0)
	start := max(end-f.logH, 0)
	shown := rows[start:end]
	out := make([]string, f.logH)
	for i, r := range shown {
		out[i] = r.text
		m.rowEntry[f.logY+i] = r.e
	}
	return out, max(total-m.scroll-len(shown), 0), total
}

func (m *model) border(s string) string { return m.sty(sgrMuted, s) }

// boxTop is a box's top border, its title at the left and a note at the
// right, w wide.
func (m *model) boxTop(w int, title, note, colour string) string {
	t := ""
	if title != "" {
		t = " " + m.sty("1;"+colour, title) + " "
	}
	n := ""
	if note != "" {
		n = " " + note + " "
	}
	fill := max(w-2-1-ansi.StringWidth(t)-ansi.StringWidth(n)-1, 0)
	return m.sty(colour, "╭─") + t + m.sty(colour, strings.Repeat("─", fill)) + n + m.sty(colour, "─╮")
}

// boxBottom is a box's bottom border, with a label in the middle or at the
// right.
func (m *model) boxBottom(w int, label string, middle bool, colour string) string {
	lw := ansi.StringWidth(label)
	if label == "" || lw > w-6 {
		return m.sty(colour, "╰"+strings.Repeat("─", max(w-2, 0))+"╯")
	}
	left := w - 2 - lw - 2
	if middle {
		left = (w - 2 - lw) / 2
	}
	right := max(w-2-lw-left, 0)
	return m.sty(colour, "╰"+strings.Repeat("─", left)) + label + m.sty(colour, strings.Repeat("─", right)+"╯")
}

func (m *model) logBox(rows []string, f frame, logRows []string, from, total int) {
	note := ""
	if m.look != nil && len(m.look.query) > 0 {
		n := m.matchCount()
		note = m.sty(sgrYellow, fmt.Sprintf("%d %s", n, plural(n, "match", "matches")))
	}
	rows[1] = m.boxTop(f.boxW, "Log", note, sgrMuted)
	// The scroll bar is the box's right side: where the rows in view are
	// among all of them.
	thumbFrom, thumbTo := -1, -1
	if total > f.logH {
		size := max(f.logH*f.logH/total, 1)
		thumbFrom = min(from*f.logH/total, f.logH-size)
		thumbTo = thumbFrom + size
	}
	for i, r := range logRows {
		side := m.border("│")
		if i >= thumbFrom && i < thumbTo {
			side = m.sty(sgrAccent, "┃")
		}
		rows[f.logY+i] = m.border("│") + " " + pad(r, f.logW) + " " + side
	}
	label := ""
	if m.scroll > 0 {
		label = m.pill()
	}
	rows[f.logY+f.logH] = m.boxBottom(f.boxW, label, true, sgrMuted)
}

// pill says the log is scrolled back, and how much came since.
func (m *model) pill() string {
	s := " ↓ back to the end · Esc "
	if m.unseen > 0 {
		s = fmt.Sprintf(" ↓ %d new %s · Esc ", m.unseen, plural(m.unseen, "line", "lines"))
	}
	return m.mark("1;"+sgrChosen, s)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// sidePane is who is on, and for how long, beside the log.
func (m *model) sidePane(rows []string, f frame) {
	x := f.boxW
	inner := f.side - 4
	note := ""
	if m.st.running {
		note = m.sty(sgrMuted, fmt.Sprintf("%d/%d", m.st.online.Count, m.st.online.Max))
	}
	var lines []string
	switch {
	case !m.st.running:
		lines = append(lines, m.sty(sgrMuted, "Not running"))
	case m.st.online.Count == 0:
		lines = append(lines, m.sty(sgrMuted, "No one on"))
	default:
		for _, n := range m.st.online.Names {
			t := ""
			if at, ok := m.joined[n]; ok {
				t = since(m.now().Sub(at))
			}
			name := ansi.Truncate(n, inner-2-len(t)-1, "…")
			gap := max(inner-2-ansi.StringWidth(name)-len(t), 1)
			lines = append(lines, m.sty(sgrGreen, "●")+" "+name+strings.Repeat(" ", gap)+m.sty(sgrMuted, t))
		}
		if more := m.st.online.Count - len(m.st.online.Names); more > 0 {
			lines = append(lines, m.sty(sgrMuted, fmt.Sprintf("+ %d more", more)))
		}
	}
	rows[1] = pad(rows[1], x) + m.boxTop(f.side, "Players", note, sgrMuted)
	for i := 0; i < f.logH; i++ {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		rows[f.logY+i] = pad(rows[f.logY+i], x) + m.border("│") + " " + pad(l, inner) + " " + m.border("│")
	}
	rows[f.logY+f.logH] = pad(rows[f.logY+f.logH], x) + m.boxBottom(f.side, "", false, sgrMuted)
}

const prompt = "› "

func (m *model) inputBox(rows []string, f frame, w int) {
	title, label := "Console", ""
	switch {
	case m.find != nil:
		title, label = "Search history", m.sty(sgrMuted, "Ctrl-R older")
	case m.look != nil:
		title = "Find in log"
	}
	rows[f.inputTop] = m.boxTop(w, title, "", sgrAccent)
	rows[f.inputY] = m.sty(sgrAccent, "│") + " " + pad(m.inputLine(w-4), w-4) + " " + m.sty(sgrAccent, "│")
	rows[f.inputY+1] = m.boxBottom(w, label, false, sgrAccent)
}

// inputLine is the line being typed, w wide, with the rest of the first
// suggestion, or the argument expected, faint after it; scrolled sideways
// to keep the cursor in view.
func (m *model) inputLine(w int) string {
	if f := m.find; f != nil {
		s := m.sty(sgrAccent, prompt) + string(f.query)
		if f.match != "" {
			s += m.sty(sgrMuted, "  → ") + f.match
		} else if len(f.query) > 0 {
			s += m.sty(sgrMuted, "  nothing found")
		}
		return s
	}
	if f := m.look; f != nil {
		return m.sty(sgrAccent, prompt) + string(f.query)
	}
	text, _ := m.visibleInput(w)
	ghost := ""
	if c := m.choices(); c != nil && m.cursor == len(m.input) {
		first := ""
		if len(c.Suggestions) > 0 {
			first = m.chosen()
		}
		ghost = console.Ghost(*c, first)
	}
	return m.sty(sgrAccent, prompt) + text + m.sty(sgrMuted, ghost)
}

// visibleInput is the part of the line in view and the first rune of it.
func (m *model) visibleInput(w int) (string, int) {
	room := max(w-ansi.StringWidth(prompt)-1, 1)
	from := 0
	for from < m.cursor && ansi.StringWidth(string(m.input[from:m.cursor])) > room {
		from++
	}
	return ansi.Truncate(string(m.input[from:]), room, ""), from
}

func (m *model) cursorAt() (int, int) {
	f := m.layout()
	w := max(m.width, 1)
	inner := w
	if !f.compact {
		inner = w - 4
	}
	x := f.inputX + ansi.StringWidth(prompt)
	switch {
	case m.find != nil:
		x += ansi.StringWidth(string(m.find.query))
	case m.look != nil:
		x += ansi.StringWidth(string(m.look.query))
	default:
		_, from := m.visibleInput(inner)
		x += ansi.StringWidth(string(m.input[from:m.cursor]))
	}
	return min(x, w-1), f.inputY
}

type hint struct {
	key, what string
	// keep: shown however narrow the terminal; the others go as it narrows,
	// from the last.
	keep bool
}

func (m *model) footer(w int) string {
	var hints []hint
	switch {
	case m.find != nil:
		hints = []hint{{"Enter", "run", true}, {"^R", "older", true}, {"Esc", "cancel", true}}
	case m.look != nil:
		hints = []hint{{"Enter", "older match", true}, {"↓", "newer", false}, {"Esc", "close", true}}
	case m.picking():
		hints = []hint{{"↑↓", "choose", true}, {"Tab", "take", true}, {"Enter", "run", false}, {"Esc", "close", true}}
	default:
		hints = []hint{{"Tab", "complete", true}, {"↑↓", "history", false}, {"^R", "search history", false}, {"^F", "find in log", false},
			{"PgUp", "scroll", false}, {"^O", "stack traces", false}, {"^D", "leave", true}}
	}
	join := func(hs []hint) string {
		var parts []string
		for _, h := range hs {
			parts = append(parts, m.sty(sgrBold, h.key)+" "+m.sty(sgrMuted, h.what))
		}
		return " " + strings.Join(parts, "   ")
	}
	for i := len(hints) - 1; i >= 0 && ansi.StringWidth(join(hints)) > w; i-- {
		if !hints[i].keep {
			hints = append(hints[:i], hints[i+1:]...)
		}
	}
	return join(hints)
}

// popup lists what the line can be completed to, above it, the one chosen
// marked, each with what it is.
func (m *model) popup(rows []string, f frame, w int) {
	c := m.choices()
	if c == nil {
		return
	}
	n := len(c.Suggestions)
	// The argument wanted, as a row that cannot be picked, under them.
	hint, hintW := "", 0
	if len(c.Hints) > 0 {
		var plain, styled []string
		for _, h := range c.Hints {
			p, q := console.HintText(h), m.sty(sgrMuted, console.HintText(h))
			if h.Type != "" {
				p += " " + h.Type
				q += " " + m.sty(sgrMuted+";3", h.Type)
			}
			plain, styled = append(plain, p), append(styled, q)
		}
		hintW = ansi.StringWidth(strings.Join(plain, " or "))
		hint = strings.Join(styled, m.sty(sgrMuted, " or "))
	}
	// Inside the log's box, above its bottom border, as far as there is room.
	bottom := f.inputTop - 1
	if f.compact {
		bottom = f.inputTop
	}
	room := bottom - 1 - 2
	if hint != "" {
		room--
		if n > 0 {
			room--
		}
	}
	shown := min(n, 8, max(room, 0))
	if shown < 1 && hint == "" || room < 0 {
		return
	}
	nameW, detailW := 0, 0
	for i, s := range c.Suggestions {
		nameW = max(nameW, ansi.StringWidth(s))
		if i < len(c.Details) {
			detailW = max(detailW, ansi.StringWidth(c.Details[i]))
		}
	}
	nameW, detailW = min(nameW, 32), min(detailW, 28)
	inner := 0
	if n > 0 {
		inner = nameW + 2
		if detailW > 0 {
			inner += 2 + detailW
		}
	}
	if hint != "" {
		inner = max(inner, hintW+2)
	}
	inner = min(inner, w-2)
	pw := inner + 2
	// Under the word being completed, as far as it fits.
	x := f.inputX + ansi.StringWidth(prompt) + utf8Width(m.input, c.Start) - 2
	x = max(0, min(x, w-pw))
	chosen := min(m.selected, max(n-1, 0))
	first := 0
	if chosen >= shown {
		first = chosen - shown + 1
	}
	note := ""
	if n > shown {
		note = m.sty(sgrMuted, fmt.Sprintf("%d/%d", chosen+1, n))
	}
	box := []string{m.boxTop(pw, "", note, sgrMuted)}
	for i := first; i < first+shown; i++ {
		name := pad(c.Suggestions[i], nameW)
		detail := ""
		if i < len(c.Details) {
			detail = c.Details[i]
		}
		var cell string
		if detailW > 0 {
			cell = pad(" "+name+"  "+pad(detail, detailW)+" ", inner)
		} else {
			cell = pad(" "+name+" ", inner)
		}
		if i == chosen {
			cell = m.mark(sgrChosen, cell)
		} else if detailW > 0 {
			cell = pad(" "+name+"  "+m.sty(sgrMuted, pad(detail, detailW))+" ", inner)
		}
		box = append(box, m.border("│")+cell+m.border("│"))
	}
	if hint != "" {
		if shown > 0 {
			box = append(box, m.border("├"+strings.Repeat("─", inner)+"┤"))
		}
		box = append(box, m.border("│")+pad(" "+hint, inner)+m.border("│"))
	}
	box = append(box, m.boxBottom(pw, "", false, sgrMuted))
	top := bottom - len(box)
	for i, b := range box {
		y := top + i
		if y < 1 || y >= len(rows) {
			continue
		}
		// A blank column each side keeps it apart from the log behind.
		left, right := max(x-1, 0), min(x+pw+1, w)
		rows[y] = ansi.Cut(rows[y], 0, left) + strings.Repeat(" ", x-left) + b + strings.Repeat(" ", right-x-pw) + ansi.Cut(rows[y], right, w)
	}
}

// utf8Width is how wide the runes of r are, up to byte offset at of the
// string they make.
func utf8Width(r []rune, at int) int {
	s := string(r)
	return ansi.StringWidth(s[:min(at, len(s))])
}

var serverSays = regexp.MustCompile(`^(?:\[Not Secure\] )?\[Server\] (.*)$`)

// draw is an entry as rows of the log, logW wide: its time faint, its
// level in its colour, its thread muted, a player's chat set apart, and
// rows that wrap indented under the message. A stack trace's lines show
// a few, then fold.
func (m *model) draw(e *entry) []string {
	f := m.layout()
	q := ""
	if m.matches(e) {
		q = m.query()
	}
	key := drawKey{width: f.logW, open: e.open, query: q, extra: len(e.extra), colour: m.colour}
	if e.rows != nil && e.drawnAt == key {
		return e.rows
	}
	w := max(f.logW, 10)
	var prefix, msg string
	indent := 0
	extraStyle := sgrMuted
	switch e.tone {
	case console.ToneInput:
		prefix, indent = m.sty(sgrAccent, prompt), 2
		msg = m.sty("1;"+sgrAccent, console.Clean(e.text))
	case console.ToneOutput:
		prefix, indent = "  ", 2
		msg = m.codes(e.text)
	case console.ToneError:
		prefix, indent = m.sty(sgrRed, "✗ "), 2
		msg = m.sty(sgrRed, console.Clean(e.text))
	case console.ToneNote:
		msg = m.sty(sgrMuted, console.Clean(e.text))
	default:
		l, ok := console.ParseLog(console.Clean(e.text))
		if !ok {
			msg, indent = m.codes(e.text), 2
			break
		}
		var level string
		switch l.Level {
		case "WARN":
			level, extraStyle = m.sty("1;"+sgrYellow, "WARN "), "2;"+sgrYellow
		case "ERROR", "FATAL":
			level, extraStyle = m.sty("1;"+sgrRed, pad(l.Level, 5)), "2;"+sgrRed
		default:
			level = m.sty(sgrMuted, pad(l.Level, 5))
		}
		prefix = m.sty(sgrMuted, l.Time) + " " + level + " "
		indent = 15
		if w < 50 {
			prefix, indent = m.sty(sgrMuted, l.Time)+" ", 9
		}
		thread := ""
		if l.Thread != "" && l.Thread != "Server thread" {
			thread = m.sty(sgrMuted, l.Thread) + " "
		}
		msg = thread + m.message(l)
		if q != "" {
			msg = m.found(strings.TrimSpace(l.Thread+" "+console.StripCodes(l.Message)), q)
			if l.Thread == "" || l.Thread == "Server thread" {
				msg = m.found(console.StripCodes(l.Message), q)
			}
		}
	}
	if q != "" && e.tone != console.ToneLog {
		msg = m.found(console.StripCodes(console.Clean(e.text)), q)
	}
	var rows []string
	for i, r := range wrap(msg, w-indent) {
		if i == 0 {
			rows = append(rows, prefix+r)
		} else {
			rows = append(rows, strings.Repeat(" ", indent)+r)
		}
	}
	extra := e.extra
	folded := !e.open && len(extra) > foldAfter
	if folded {
		extra = extra[:foldAfter]
	}
	sub := strings.Repeat(" ", indent)
	for _, x := range extra {
		x = console.Clean(x)
		styled := m.sty(extraStyle, x)
		if q != "" && strings.Contains(strings.ToLower(x), q) {
			styled = m.found(x, q)
		}
		for _, r := range codeWrap(styled, w-indent) {
			rows = append(rows, sub+r)
		}
	}
	if folded {
		more := len(e.extra) - foldAfter
		rows = append(rows, sub+m.sty(sgrAccent, "▸ ")+m.sty(sgrMuted, fmt.Sprintf("%d more %s · click or Ctrl-O", more, plural(more, "line", "lines"))))
	} else if len(e.extra) > foldAfter {
		rows = append(rows, sub+m.sty(sgrAccent, "▾ ")+m.sty(sgrMuted, "fold · click or Ctrl-O"))
	}
	e.rows, e.drawnAt = rows, key
	return rows
}

// message is a log entry's message in its colours: a player's chat with
// their name set apart, joining and leaving in green and grey, a warning
// yellow and an error red, the game's § codes as they are.
func (m *model) message(l console.LogLine) string {
	text := l.Message
	if name, said, ok := console.Chat(text); ok {
		return m.sty(sgrChat, name) + m.sty(sgrMuted, " › ") + m.codes(said)
	}
	if s := serverSays.FindStringSubmatch(text); s != nil {
		return m.sty("1;"+sgrAccent, "Server") + m.sty(sgrMuted, " › ") + m.codes(s[1])
	}
	if _, joined, ok := console.JoinOrLeave(text); ok {
		if joined {
			return m.sty(sgrGreen, console.StripCodes(text))
		}
		return m.sty(sgrMuted, console.StripCodes(text))
	}
	switch l.Level {
	case "WARN":
		return m.recolour(m.codes(text), sgrYellow)
	case "ERROR", "FATAL":
		return m.recolour(m.codes(text), sgrRed)
	}
	return m.codes(text)
}

// codes is text with the game's § codes as colours, or taken out.
func (m *model) codes(text string) string {
	text = console.Clean(text)
	if !m.colour {
		return console.StripCodes(text)
	}
	return console.Codes(text)
}

// recolour is styled text in a colour, which stays after each reset.
func (m *model) recolour(s, code string) string {
	if !m.colour {
		return s
	}
	on := "\x1b[" + code + "m"
	return on + strings.ReplaceAll(s, reset, reset+on) + reset
}

// found is text with what is looked for marked in it.
func (m *model) found(text, q string) string {
	lower := strings.ToLower(text)
	var b strings.Builder
	for {
		i := strings.Index(lower, q)
		if i < 0 || q == "" {
			b.WriteString(text)
			return b.String()
		}
		b.WriteString(text[:i])
		b.WriteString(m.mark(sgrFound, text[i:i+len(q)]))
		text, lower = text[i+len(q):], lower[i+len(q):]
	}
}

var sgrSeq = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// wrap is styled text cut into rows w wide at spaces where it can be, each
// row starting in the style the one before ended in and ending reset.
func wrap(s string, w int) []string {
	return carryStyle(strings.Split(wrapAt(s, w, ""), "\n"))
}

// wrapAt wraps at spaces, and after the breakpoints given, each kept at
// the end of the row before (never a row of its own); never inside a word
// (nor at its hyphens, as a negative number has), but for one longer than
// a row.
func wrapAt(s string, w int, breakpoints string) string {
	w = max(w, 1)
	// The text in pieces, each ending after a space or a breakpoint; the
	// styles in it go with the piece they are in, and take no room.
	var pieces []string
	var cur strings.Builder
	for i := 0; i < len(s); {
		if loc := sgrSeq.FindStringIndex(s[i:]); loc != nil && loc[0] == 0 {
			cur.WriteString(s[i : i+loc[1]])
			i += loc[1]
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		cur.WriteString(s[i : i+n])
		i += n
		if r == ' ' || strings.ContainsRune(breakpoints, r) {
			pieces = append(pieces, cur.String())
			cur.Reset()
		}
	}
	if cur.Len() > 0 {
		pieces = append(pieces, cur.String())
	}
	var rows []string
	var row strings.Builder
	used := 0
	next := func() {
		rows = append(rows, strings.TrimRight(row.String(), " "))
		row.Reset()
		used = 0
	}
	for _, p := range pieces {
		pw := ansi.StringWidth(p)
		fits := pw - (len(p) - len(strings.TrimRight(p, " ")))
		switch {
		case used+fits <= w:
		case used > 0 && fits <= w:
			next()
		case used > 0:
			next()
			fallthrough
		default:
			// Longer than a row: cut where it must be.
			parts := strings.Split(ansi.Hardwrap(p, w, true), "\n")
			// Not so that only its last mark goes on: one sooner.
			if last := strings.TrimSpace(ansi.Strip(parts[len(parts)-1])); len(parts) > 1 && len(last) == 1 && w > 1 {
				parts = strings.Split(ansi.Hardwrap(p, w-1, true), "\n")
			}
			for _, part := range parts[:len(parts)-1] {
				row.WriteString(part)
				next()
			}
			p = parts[len(parts)-1]
			pw = ansi.StringWidth(p)
		}
		// A row does not start with the space a break was made at.
		if used == 0 && len(rows) > 0 && strings.TrimSpace(ansi.Strip(p)) == "" {
			row.WriteString(strings.Join(sgrSeq.FindAllString(p, -1), ""))
			continue
		}
		row.WriteString(p)
		used += pw
	}
	rows = append(rows, strings.TrimRight(row.String(), " "))
	return strings.Join(rows, "\n")
}

// carryStyle starts each row in the style the one before ended in, and
// ends it reset, so that each can be drawn on its own.
func carryStyle(rows []string) []string {
	carry := ""
	for i, r := range rows {
		state := carry
		for _, seq := range sgrSeq.FindAllString(r, -1) {
			if seq == reset {
				state = ""
			} else {
				state += seq
			}
		}
		rows[i] = carry + r
		if state != "" || carry != "" {
			rows[i] += reset
		}
		carry = state
	}
	return rows
}

// codeWrap is styled text cut into rows w wide, as a stack trace's lines
// are: at the dots and brackets of the names in them as well as at spaces.
func codeWrap(s string, w int) []string {
	return carryStyle(strings.Split(wrapAt(s, w, ".($/"), "\n"))
}

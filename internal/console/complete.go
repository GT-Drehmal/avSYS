package console

import (
	"math"
	"regexp"
	"sort"
	"strings"
)

// Completing a command typed at the console, from the game's own tree of
// commands, as the panel's Console does it: this is a port of
// web/src/lib/completion.ts, and the two are held to the same answers by
// web/unit/completion-cases.json, which both test against. A change to one
// is made to the other.

// Hint is an argument expected where the cursor is.
type Hint struct {
	Name string `json:"name"`
	// Type is what it is, in a word or two; empty where that is not known.
	Type string `json:"type"`
	// Optional: the command can be run without it.
	Optional bool `json:"optional"`
}

// Players are the players to offer: see Players in completion.ts.
type Players struct {
	Online    []string `json:"online"`
	Known     []string `json:"known,omitempty"`
	Whitelist []string `json:"whitelist,omitempty"`
	Ops       []string `json:"ops,omitempty"`
	Banned    []string `json:"banned,omitempty"`
}

// Completion is what can be typed at the cursor.
type Completion struct {
	// Start is where the word being completed starts, in bytes.
	Start int `json:"start"`
	// Word is the word typed so far.
	Word string `json:"word"`
	// Suggestions are what the word can be completed to.
	Suggestions []string `json:"suggestions"`
	// Hints are the arguments that can go here.
	Hints []Hint `json:"hints"`
	// Profile: any player, by name, can go here.
	Profile bool `json:"profile,omitempty"`
	// Details say what each suggestion is, in a few words: what follows a
	// command, or what kind of value it is.
	Details []string `json:"-"`
}

func none(start int, word string) Completion {
	return Completion{Start: start, Word: word, Suggestions: []string{}, Hints: []Hint{}}
}

// The commands that take a game profile, and the list each puts players on
// (+) or takes them off (-).
var listCommand = regexp.MustCompile(`(?i)(?:^/?|\srun\s+)(whitelist add|whitelist remove|op|deop|ban|pardon) +\S*$`)

var listOf = map[string]struct {
	list string
	on   bool
}{
	"whitelist add":    {"whitelist", true},
	"whitelist remove": {"whitelist", false},
	"op":               {"ops", true},
	"deop":             {"ops", false},
	"ban":              {"banned", true},
	"pardon":           {"banned", false},
}

// once is each name once, in any case, the first kept.
func once(names []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, n := range names {
		k := strings.ToLower(n)
		if !seen[k] {
			seen[k] = true
			out = append(out, n)
		}
	}
	return out
}

func (p Players) list(name string) []string {
	switch name {
	case "whitelist":
		return p.Whitelist
	case "ops":
		return p.Ops
	case "banned":
		return p.Banned
	}
	return nil
}

// profilesFor are the players to offer for a game profile, for the line so far.
func profilesFor(before string, p Players) []string {
	all := append(append([]string{}, p.Online...), p.Known...)
	m := listCommand.FindStringSubmatch(before)
	if m == nil {
		return once(all)
	}
	l := listOf[strings.ToLower(m[1])]
	on := p.list(l.list)
	if on == nil {
		return once(all)
	}
	if !l.on {
		return once(append(append([]string{}, on...), all...))
	}
	listed := map[string]bool{}
	for _, n := range on {
		listed[strings.ToLower(n)] = true
	}
	out := []string{}
	for _, n := range once(all) {
		if !listed[strings.ToLower(n)] {
			out = append(out, n)
		}
	}
	return out
}

// follow is what a redirect, or a node with nowhere to go, leads to.
func follow(root, node *Node) *Node {
	if node.Redirect != nil {
		at := root
		for _, name := range node.Redirect {
			if at == nil {
				break
			}
			at = at.Children.Get(name)
		}
		if at == nil {
			return node
		}
		return at
	}
	// "execute … run" has no children and no redirect: it goes back to the
	// root, which commands.json does not name.
	if len(node.Children) == 0 && !node.Executable && node.Type != "root" {
		return root
	}
	return node
}

// chunk is the length of one chunk of an argument at pos: up to the next
// space outside brackets and quotes.
func chunk(text string, pos int) int {
	depth := 0
	var quote byte
	i := pos
	for ; i < len(text); i++ {
		c := text[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '[' || c == '{' || c == '(':
			depth++
		case c == ']' || c == '}' || c == ')':
			depth = max(0, depth-1)
		case c == ' ' && depth == 0:
			return i - pos
		}
	}
	return min(i, len(text)) - pos
}

// chunks is how many chunks an argument of a parser takes; Inf is the rest
// of the line.
func chunks(n *Node) float64 {
	switch n.Parser {
	case "minecraft:vec3", "minecraft:block_pos":
		return 3
	case "minecraft:vec2", "minecraft:column_pos", "minecraft:rotation":
		return 2
	case "minecraft:message":
		return math.Inf(1)
	case "brigadier:string":
		if n.Properties["type"] == "greedy" {
			return math.Inf(1)
		}
	}
	return 1
}

var (
	coordinate = regexp.MustCompile(`^[~^]?-?\d*(\.\d+)?$`)
	selector   = regexp.MustCompile(`^@[aeprsn](\[.*\])?$`)
	plainName  = regexp.MustCompile(`^[\w.+-]+$`)
	uuid       = regexp.MustCompile(`(?i)^[0-9a-f-]{36}$`)
	integer    = regexp.MustCompile(`^-?\d+$`)
	decimal    = regexp.MustCompile(`^-?(\d+\.?\d*|\.\d+)$`)
	nonSpace   = regexp.MustCompile(`^\S+$`)
)

// fits says whether text could be a whole argument of a node: not a full
// check, enough to choose between two.
func fits(n *Node, text string) bool {
	switch n.Parser {
	case "brigadier:bool":
		return text == "true" || text == "false"
	case "brigadier:integer", "brigadier:long":
		return integer.MatchString(text)
	case "brigadier:float", "brigadier:double":
		return decimal.MatchString(text)
	case "minecraft:vec3", "minecraft:block_pos", "minecraft:vec2", "minecraft:column_pos", "minecraft:rotation":
		for _, p := range strings.Split(text, " ") {
			if p == "" || !coordinate.MatchString(p) {
				return false
			}
		}
		return true
	case "minecraft:entity", "minecraft:game_profile":
		return selector.MatchString(text) || plainName.MatchString(text) || uuid.MatchString(text)
	case "minecraft:score_holder":
		return text == "*" || selector.MatchString(text) || nonSpace.MatchString(text)
	}
	return true
}

// argumentAt is the length of the argument of a node that starts at pos,
// when it is followed by a space and so typed in full; 0 when it is not.
func argumentAt(n *Node, text string, pos int) int {
	want := chunks(n)
	if math.IsInf(want, 1) {
		return 0
	}
	i := pos
	for k := 0; k < int(want); k++ {
		if k > 0 {
			if i >= len(text) || text[i] != ' ' {
				return 0
			}
			i++
		}
		l := chunk(text, i)
		if l == 0 {
			return 0
		}
		i += l
	}
	if i >= len(text) || text[i] != ' ' || !fits(n, text[pos:i]) {
		return 0
	}
	return i - pos
}

// TypeOf is what a parser takes, in a word or two.
func TypeOf(n *Node) string {
	if n.Parser == "" {
		return ""
	}
	p := n.Properties
	registry := ""
	if r, ok := p["registry"].(string); ok {
		registry = strings.ReplaceAll(strings.TrimPrefix(r, "minecraft:"), "_", " ")
	}
	switch n.Parser {
	case "brigadier:bool":
		return "true or false"
	case "brigadier:integer", "brigadier:long":
		return "whole number"
	case "brigadier:float", "brigadier:double":
		return "number"
	case "brigadier:string":
		if p["type"] == "word" {
			return "word"
		}
		return "text"
	case "minecraft:entity":
		players := p["type"] == "players"
		if p["amount"] == "single" {
			if players {
				return "player"
			}
			return "entity"
		}
		if players {
			return "players"
		}
		return "entities"
	case "minecraft:game_profile":
		return "players"
	case "minecraft:score_holder":
		return "entity or name"
	case "minecraft:vec3", "minecraft:block_pos":
		return "x y z"
	case "minecraft:vec2", "minecraft:column_pos":
		return "x z"
	case "minecraft:rotation":
		return "yaw pitch"
	case "minecraft:message":
		return "message"
	case "minecraft:component":
		return "text component"
	case "minecraft:nbt_compound_tag", "minecraft:nbt_tag":
		return "NBT"
	case "minecraft:nbt_path":
		return "NBT path"
	case "minecraft:item_stack", "minecraft:item_predicate":
		return "item"
	case "minecraft:block_state", "minecraft:block_predicate":
		return "block"
	case "minecraft:resource_location":
		return "ID"
	case "minecraft:gamemode":
		return "game mode"
	case "minecraft:resource", "minecraft:resource_key", "minecraft:resource_or_tag", "minecraft:resource_or_tag_key":
		if registry != "" {
			return registry
		}
		return "ID"
	}
	name := n.Parser
	if i := strings.IndexByte(name, ':'); i >= 0 && plainWord(name[:i]) {
		name = name[i+1:]
	}
	return strings.ReplaceAll(name, "_", " ")
}

func plainWord(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if !(c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

var colours = []string{"aqua", "black", "blue", "dark_aqua", "dark_blue", "dark_gray", "dark_green", "dark_purple", "dark_red", "gold", "gray", "green", "light_purple", "red", "reset", "white", "yellow"}

// valuesOf are values an argument can be given, where they are few or known.
func valuesOf(n *Node, players, profiles []string) []string {
	switch n.Parser {
	case "brigadier:bool":
		return []string{"true", "false"}
	case "minecraft:gamemode":
		return []string{"adventure", "creative", "spectator", "survival"}
	case "minecraft:game_profile":
		return append(append([]string{}, profiles...), "@a", "@p", "@r", "@s")
	case "minecraft:entity", "minecraft:score_holder":
		selectors := []string{"@a", "@e", "@p", "@r", "@s"}
		if n.Properties["type"] == "players" {
			selectors = []string{"@a", "@p", "@r", "@s"}
		}
		return append(append([]string{}, players...), selectors...)
	case "minecraft:vec3", "minecraft:block_pos":
		return []string{"~ ~ ~"}
	case "minecraft:vec2", "minecraft:column_pos", "minecraft:rotation":
		return []string{"~ ~"}
	case "minecraft:dimension":
		return []string{"minecraft:overworld", "minecraft:the_nether", "minecraft:the_end"}
	case "minecraft:color":
		return colours
	case "minecraft:entity_anchor":
		return []string{"eyes", "feet"}
	case "minecraft:operation":
		return []string{"=", "+=", "-=", "*=", "/=", "%=", "<", ">", "><"}
	case "minecraft:template_mirror":
		return []string{"none", "front_back", "left_right"}
	case "minecraft:template_rotation":
		return []string{"none", "clockwise_90", "counterclockwise_90", "180"}
	}
	return nil
}

func startsWith(s, prefix string) bool {
	return strings.HasPrefix(strings.ToLower(s), strings.ToLower(prefix))
}

type way struct {
	node *Node
	pos  int
}

// Complete is what can be typed at the cursor (a byte offset into text):
// the commands, subcommands and values that start with the word being
// typed, and the arguments expected there.
func Complete(root *Node, text string, cursor int, p Players) Completion {
	before := text[:min(max(cursor, 0), len(text))]
	first := 0
	if strings.HasPrefix(before, "/") {
		first = 1
	}
	if len(before) == first {
		return none(first, "")
	}
	// Every way the words typed in full can be read, as the game tries them
	// all; those that read furthest say what can come next.
	ways := []way{{root, first}}
	var ends []way
	for len(ways) > 0 {
		var next []way
		for _, w := range ways {
			var moves []way
			for _, c := range w.node.Children {
				if c.Node.Type == "literal" && strings.HasPrefix(before[w.pos:], c.Name+" ") {
					moves = []way{{c.Node, w.pos + len(c.Name) + 1}}
					break
				}
			}
			if moves == nil {
				for _, c := range w.node.Children {
					if c.Node.Type != "argument" {
						continue
					}
					if l := argumentAt(c.Node, before, w.pos); l > 0 {
						moves = append(moves, way{c.Node, w.pos + l + 1})
					}
				}
			}
			if len(moves) == 0 {
				ends = append(ends, w)
			}
			for _, m := range moves {
				next = append(next, way{follow(root, m.node), m.pos})
			}
		}
		seen := map[way]bool{}
		ways = ways[:0:0]
		for _, w := range next {
			if !seen[w] {
				seen[w] = true
				ways = append(ways, w)
			}
		}
		if len(ways) > 32 {
			ways = ways[:32]
		}
	}
	pos := 0
	for _, e := range ends {
		pos = max(pos, e.pos)
	}
	word := before[pos:]
	out := none(pos, word)
	named := map[string]bool{}
	profiles := profilesFor(before, p)
	for _, e := range ends {
		if e.pos != pos {
			continue
		}
		suggestions, details, hints := offer(root, e.node, word, p.Online, profiles)
		if !strings.Contains(word, " ") {
			for _, c := range e.node.Children {
				if c.Node.Parser == "minecraft:game_profile" {
					out.Profile = true
				}
			}
		}
		for i, s := range suggestions {
			if !contains(out.Suggestions, s) {
				out.Suggestions = append(out.Suggestions, s)
				out.Details = append(out.Details, details[i])
			}
		}
		for _, h := range hints {
			if k := h.Name + ":" + h.Type; !named[k] {
				named[k] = true
				out.Hints = append(out.Hints, h)
			}
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// offer is what can come at a node, for the word typed so far there, and
// what each suggestion is.
func offer(root, n *Node, word string, players, profiles []string) ([]string, []string, []Hint) {
	var args Children
	var literals []string
	for _, c := range n.Children {
		switch c.Node.Type {
		case "argument":
			args = append(args, c)
		case "literal":
			literals = append(literals, c.Name)
		}
	}
	hints := []Hint{}
	for _, a := range args {
		hints = append(hints, Hint{Name: a.Name, Type: TypeOf(a.Node), Optional: n.Executable})
	}
	// An argument of more than one word, or the rest of the line, being typed.
	if strings.Contains(word, " ") {
		going := []Hint{}
		for i, a := range args {
			if chunks(a.Node) > 1 {
				going = append(going, hints[i])
			}
		}
		return []string{}, []string{}, going
	}
	suggestions, details := []string{}, []string{}
	add := func(s, detail string) {
		if startsWith(s, word) && s != word && !contains(suggestions, s) {
			suggestions = append(suggestions, s)
			details = append(details, detail)
		}
	}
	sort.Strings(literals)
	for _, l := range literals {
		add(l, Usage(root, n.Children.Get(l)))
	}
	for _, a := range args {
		kind := TypeOf(a.Node)
		for _, v := range valuesOf(a.Node, players, profiles) {
			add(v, detailOf(v, kind, players, profiles))
		}
	}
	// A word that is nothing here, with no argument it could be, is past
	// what is known.
	if len(args) == 0 && len(suggestions) == 0 {
		return []string{}, []string{}, []Hint{}
	}
	return suggestions, details, hints
}

// selectors say whom they pick.
var selectors = map[string]string{
	"@a": "all players", "@e": "all entities", "@p": "nearest player",
	"@r": "random player", "@s": "yourself", "@n": "nearest entity",
}

// detailOf says what a value is: whom a selector picks, a player on or
// known, or what kind of value it is.
func detailOf(v, kind string, players, profiles []string) string {
	switch {
	case selectors[v] != "":
		return selectors[v]
	case contains(players, v):
		return "online"
	case contains(profiles, v):
		return "player"
	}
	return kind
}

// Usage is what can follow a command or subcommand, in short: its
// subcommands, a|b|c, or the argument it takes, <name>; in brackets where
// it runs without them.
func Usage(root, n *Node) string {
	if n == nil {
		return ""
	}
	if n.Redirect != nil {
		n = follow(root, n)
	} else if len(n.Children) == 0 && !n.Executable && n.Type != "root" {
		return "<command>"
	}
	var lits, args []string
	for _, c := range n.Children {
		if c.Node.Type == "literal" {
			lits = append(lits, c.Name)
		} else {
			args = append(args, "<"+c.Name+">")
		}
	}
	var parts []string
	if len(lits) > 0 {
		sort.Strings(lits)
		if len(lits) > 3 {
			lits = append(lits[:3], "…")
		}
		parts = append(parts, strings.Join(lits, "|"))
	}
	if len(args) > 0 {
		a := args[0]
		if len(args) > 1 {
			a += "|…"
		}
		parts = append(parts, a)
	}
	u := strings.Join(parts, "|")
	if u != "" && n.Executable {
		u = "[" + u + "]"
	}
	return u
}

// Ghost is the rest of a suggestion, after what is typed of it, shown faded
// after the cursor; with no suggestion, the argument expected.
func Ghost(c Completion, suggestion string) string {
	if suggestion != "" && startsWith(suggestion, c.Word) {
		return suggestion[len(c.Word):]
	}
	if suggestion == "" && c.Word == "" && len(c.Hints) > 0 {
		return HintText(c.Hints[0])
	}
	return ""
}

// HintText is an argument as the game shows it: <name>, or [<name>] for one
// that can be left out.
func HintText(h Hint) string {
	if h.Optional {
		return "[<" + h.Name + ">]"
	}
	return "<" + h.Name + ">"
}

var coordinateWord = regexp.MustCompile(`^([~^][-\d.]*|-?\d[\d.]*|-?\.\d+)$`)

// Insert is the text and cursor (byte offsets) once a suggestion is put in
// place of the word being typed, with a space after it.
func Insert(text string, cursor int, c Completion, suggestion string) (string, int) {
	rest := strings.TrimLeftFunc(text[cursor:], func(r rune) bool { return !isSpace(r) })
	// A position or rotation of several words takes the place of the rest
	// of the one there, as far as those words are coordinates.
	for more := strings.Count(suggestion, " "); more > 0; more-- {
		if !strings.HasPrefix(rest, " ") {
			break
		}
		word := rest[1:]
		if i := strings.IndexByte(word, ' '); i >= 0 {
			word = word[:i]
		}
		if !coordinateWord.MatchString(word) {
			break
		}
		rest = rest[1+len(word):]
	}
	head := text[:c.Start] + suggestion
	if strings.HasPrefix(rest, " ") {
		return head + rest, len(head) + 1
	}
	return head + " " + rest, len(head) + 1
}

func isSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\f' || r == '\v'
}

package console

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

// The panel's Console and this one complete the same way: both are held to
// the answers in web/unit/completion-cases.json, which completion.ts wrote.

func loadTrees(t *testing.T) map[string]*Node {
	t.Helper()
	game, err := LoadTree("../../web/tests/upstream/commands/1.21.4.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	bingo, err := LoadTree("../../web/tests/upstream/commands/help/bingo.tree.json")
	if err != nil {
		t.Fatal(err)
	}
	// { ...bingo.children, ...game.children }: the server's own first, a
	// name both have keeping its place with the game's node.
	modded := *game
	modded.Children = nil
	for _, c := range bingo.Children {
		if g := game.Children.Get(c.Name); g != nil {
			c.Node = g
		}
		modded.Children = append(modded.Children, c)
	}
	for _, c := range game.Children {
		if bingo.Children.Get(c.Name) == nil {
			modded.Children = append(modded.Children, c)
		}
	}
	return map[string]*Node{"game": game, "modded": &modded}
}

type answer struct {
	Start       int      `json:"start"`
	Word        string   `json:"word"`
	Suggestions []string `json:"suggestions"`
	Hints       []Hint   `json:"hints"`
	Profile     bool     `json:"profile"`
	Ghost       string   `json:"ghost"`
	Insert      *struct {
		Value  string `json:"value"`
		Cursor int    `json:"cursor"`
	} `json:"insert"`
}

func TestCompletesAsThePanelDoes(t *testing.T) {
	trees := loadTrees(t)
	raw, err := os.ReadFile("../../web/unit/completion-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []struct {
			Tree    string   `json:"tree"`
			Text    string   `json:"text"`
			Cursor  *int     `json:"cursor"`
			Players *Players `json:"players"`
			Want    answer   `json:"want"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Cases) < 50 {
		t.Fatalf("only %d cases", len(file.Cases))
	}
	for _, k := range file.Cases {
		cursor := len(k.Text)
		if k.Cursor != nil {
			cursor = *k.Cursor
		}
		var p Players
		if k.Players != nil {
			p = *k.Players
		}
		c := Complete(trees[k.Tree], k.Text, cursor, p)
		got := answer{Start: c.Start, Word: c.Word, Suggestions: c.Suggestions, Hints: c.Hints, Profile: c.Profile}
		first := ""
		if len(c.Suggestions) > 0 {
			first = c.Suggestions[0]
			v, cur := Insert(k.Text, cursor, c, first)
			got.Insert = &struct {
				Value  string `json:"value"`
				Cursor int    `json:"cursor"`
			}{v, cur}
		}
		got.Ghost = Ghost(c, first)
		if !reflect.DeepEqual(got, k.Want) {
			g, _ := json.Marshal(got)
			w, _ := json.Marshal(k.Want)
			t.Errorf("%s %q:\n got %s\nwant %s", k.Tree, k.Text, g, w)
		}
	}
}

func TestTreeKeepsOrder(t *testing.T) {
	root, err := ParseTree([]byte(`{"type":"root","children":{"b":{"type":"literal"},"a":{"type":"argument","parser":"brigadier:bool"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if root.Children[0].Name != "b" || root.Children[1].Name != "a" {
		t.Fatalf("order lost: %+v", root.Children)
	}
	out, _ := json.Marshal(root)
	if string(out) != `{"type":"root","children":{"b":{"type":"literal"},"a":{"type":"argument","parser":"brigadier:bool"}}}` {
		t.Fatalf("written as %s", out)
	}
	if _, err := ParseTree([]byte(`{"type":"literal"}`)); err == nil {
		t.Fatal("a node that is not a root was taken for a tree")
	}
}

// Package console is what the mc command in a server's workspace shows and
// does: the game's log in colour, completion of what is typed, and a
// history of it. It is the terminal's side of the panel's Console.
package console

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// Node is a node of the game's command tree, as its commands.json has it
// and the panel sends it: see web/src/lib/completion.ts, which completes
// from the same tree in the panel's Console.
type Node struct {
	Type       string         `json:"type"`
	Children   Children       `json:"children,omitempty"`
	Executable bool           `json:"executable,omitempty"`
	Redirect   []string       `json:"redirect,omitempty"`
	Parser     string         `json:"parser,omitempty"`
	Properties map[string]any `json:"properties,omitempty"`
	// Partial, on the root: the commands are only those the server's help
	// lists, as the game's own tree is still to come.
	Partial string `json:"partial,omitempty"`
}

// Child is a named node under another.
type Child struct {
	Name string
	Node *Node
}

// Children are a node's children in the order the tree has them, which is
// the order arguments are hinted in.
type Children []Child

// Get is the child of a name, or nil.
func (c Children) Get(name string) *Node {
	for _, ch := range c {
		if ch.Name == name {
			return ch.Node
		}
	}
	return nil
}

// UnmarshalJSON reads the children in the order they are written.
func (c *Children) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	if tok == nil {
		*c = nil
		return nil
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return fmt.Errorf("children: want an object, got %v", tok)
	}
	var out Children
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		name, _ := tok.(string)
		n := &Node{}
		if err := dec.Decode(n); err != nil {
			return err
		}
		// A name given twice is the last one, in the place of the first.
		replaced := false
		for i := range out {
			if out[i].Name == name {
				out[i].Node, replaced = n, true
			}
		}
		if !replaced {
			out = append(out, Child{name, n})
		}
	}
	*c = out
	return nil
}

// MarshalJSON writes the children in their order.
func (c Children) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, ch := range c {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(ch.Name)
		v, err := json.Marshal(ch.Node)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// ParseTree reads a command tree, gzipped or not.
func ParseTree(data []byte) (*Node, error) {
	if len(data) > 2 && data[0] == 0x1f && data[1] == 0x8b {
		z, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		if data, err = io.ReadAll(z); err != nil {
			return nil, err
		}
	}
	var root Node
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	if root.Type != "root" {
		return nil, fmt.Errorf("not a command tree")
	}
	return &root, nil
}

// LoadTree reads the command tree kept in a file.
func LoadTree(path string) (*Node, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseTree(data)
}

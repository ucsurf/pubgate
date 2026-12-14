// Package workflow parses a GitHub Actions workflow file into the small
// model pubgate needs, keeping line and column numbers for every piece.
package workflow

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

// Pos is a 1-based position in the workflow file.
type Pos struct{ Line, Col int }

// Value is a scalar with the position of its key.
type Value struct {
	Text string
	Pos  Pos // position of the value (or of the key when there is no value)
	Key  Pos // position of the key
}

// Trigger is one entry under `on:`.
type Trigger struct {
	Event string
	Pos   Pos
	// Keys lists the filter names given for the event (branches, tags, ...).
	Keys map[string]bool
	// Branches holds the values of the branches filter.
	Branches []string
}

// Permissions is a permissions block.
type Permissions struct {
	Present bool
	Scalar  string           // "write-all", "read-all" or ""
	Scopes  map[string]Value // scope -> level
	Pos     Pos
}

// Level returns the level for a scope, taking write-all/read-all into account.
func (p Permissions) Level(scope string) string {
	if v, ok := p.Scopes[scope]; ok {
		return v.Text
	}
	switch p.Scalar {
	case "write-all":
		return "write"
	case "read-all":
		return "read"
	}
	return ""
}

// Step is one step of a job.
type Step struct {
	Pos      Pos // position of the first key of the step
	Name     string
	Uses     Value
	Run      Value
	RunLine  int // line of the first line of the run text
	runBlock bool
	If       Value
	With     map[string]Value
	Env      map[string]Value
}

// Job is one job of a workflow.
type Job struct {
	ID          string
	Pos         Pos
	If          Value
	Needs       []string
	Uses        Value // reusable workflow call
	Environment bool
	EnvPos      Pos
	Perms       Permissions
	Env         map[string]Value
	Steps       []Step
}

// Workflow is a parsed workflow file.
type Workflow struct {
	File     string
	Triggers []Trigger
	Perms    Permissions
	Env      map[string]Value
	Jobs     []Job
	Lines    []string
}

// Trigger returns the named trigger, if the workflow has it.
func (w *Workflow) Trigger(event string) (Trigger, bool) {
	for _, t := range w.Triggers {
		if t.Event == event {
			return t, true
		}
	}
	return Trigger{}, false
}

// Parse reads a workflow file.
func Parse(file string, data []byte) (*Workflow, error) {
	var doc yaml.Node
	if err := yaml.NewDecoder(bytes.NewReader(data)).Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) { // an empty or comment-only file
			return &Workflow{File: file}, nil
		}
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	resolveAliases(&doc, map[*yaml.Node]bool{})
	w := &Workflow{File: file, Lines: strings.Split(string(data), "\n")}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: not a workflow (top level is not a mapping)", file)
	}
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		switch k.Value {
		case "on", "true": // YAML 1.1 parsers turn a bare on into true
			w.Triggers = parseTriggers(v)
		case "permissions":
			w.Perms = parsePerms(k, v)
		case "env":
			w.Env = parseMapValues(v)
		case "jobs":
			if v.Kind == yaml.MappingNode {
				for j := 0; j+1 < len(v.Content); j += 2 {
					w.Jobs = append(w.Jobs, parseJob(v.Content[j], v.Content[j+1]))
				}
			}
		}
	}
	return w, nil
}

func pos(n *yaml.Node) Pos { return Pos{n.Line, n.Column} }

func scalar(n *yaml.Node) string {
	if n != nil && n.Kind == yaml.ScalarNode {
		return n.Value
	}
	return ""
}

func parseTriggers(v *yaml.Node) []Trigger {
	var out []Trigger
	switch v.Kind {
	case yaml.ScalarNode:
		out = append(out, Trigger{Event: v.Value, Pos: pos(v), Keys: map[string]bool{}})
	case yaml.SequenceNode:
		for _, c := range v.Content {
			out = append(out, Trigger{Event: c.Value, Pos: pos(c), Keys: map[string]bool{}})
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(v.Content); i += 2 {
			k, c := v.Content[i], v.Content[i+1]
			t := Trigger{Event: k.Value, Pos: pos(k), Keys: map[string]bool{}}
			if c.Kind == yaml.MappingNode {
				for j := 0; j+1 < len(c.Content); j += 2 {
					t.Keys[c.Content[j].Value] = true
					if c.Content[j].Value == "branches" {
						switch b := c.Content[j+1]; b.Kind {
						case yaml.ScalarNode:
							t.Branches = []string{b.Value}
						case yaml.SequenceNode:
							for _, x := range b.Content {
								t.Branches = append(t.Branches, x.Value)
							}
						}
					}
				}
			}
			out = append(out, t)
		}
	}
	return out
}

func parsePerms(k, v *yaml.Node) Permissions {
	p := Permissions{Present: true, Pos: pos(k), Scopes: map[string]Value{}}
	switch v.Kind {
	case yaml.ScalarNode:
		p.Scalar = v.Value
	case yaml.MappingNode:
		for i := 0; i+1 < len(v.Content); i += 2 {
			p.Scopes[v.Content[i].Value] = Value{Text: scalar(v.Content[i+1]), Pos: pos(v.Content[i+1]), Key: pos(v.Content[i])}
		}
	}
	return p
}

func parseMapValues(v *yaml.Node) map[string]Value {
	out := map[string]Value{}
	if v == nil || v.Kind != yaml.MappingNode {
		return out
	}
	for i := 0; i+1 < len(v.Content); i += 2 {
		k, c := v.Content[i], v.Content[i+1]
		out[k.Value] = Value{Text: scalar(c), Pos: pos(c), Key: pos(k)}
	}
	return out
}

func val(k, v *yaml.Node) Value {
	return Value{Text: scalar(v), Pos: pos(v), Key: pos(k)}
}

func parseJob(k, v *yaml.Node) Job {
	j := Job{ID: k.Value, Pos: pos(k), Env: map[string]Value{}}
	if v.Kind != yaml.MappingNode {
		return j
	}
	for i := 0; i+1 < len(v.Content); i += 2 {
		kk, vv := v.Content[i], v.Content[i+1]
		switch kk.Value {
		case "if":
			j.If = val(kk, vv)
		case "needs":
			switch vv.Kind {
			case yaml.ScalarNode:
				j.Needs = []string{vv.Value}
			case yaml.SequenceNode:
				for _, c := range vv.Content {
					j.Needs = append(j.Needs, c.Value)
				}
			}
		case "uses":
			j.Uses = val(kk, vv)
		case "environment":
			j.Environment = true
			j.EnvPos = pos(kk)
		case "permissions":
			j.Perms = parsePerms(kk, vv)
		case "env":
			j.Env = parseMapValues(vv)
		case "steps":
			if vv.Kind == yaml.SequenceNode {
				for _, s := range vv.Content {
					j.Steps = append(j.Steps, parseStep(s))
				}
			}
		}
	}
	return j
}

func parseStep(n *yaml.Node) Step {
	s := Step{Pos: pos(n), With: map[string]Value{}, Env: map[string]Value{}}
	if n.Kind != yaml.MappingNode {
		return s
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		switch k.Value {
		case "name":
			s.Name = scalar(v)
		case "uses":
			s.Uses = val(k, v)
		case "if":
			s.If = val(k, v)
		case "run":
			s.Run = val(k, v)
			s.RunLine = v.Line
			if v.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
				s.runBlock = true
				s.RunLine = v.Line + 1
			}
		case "with":
			s.With = parseMapValues(v)
		case "env":
			s.Env = parseMapValues(v)
		}
	}
	return s
}

// RunLines returns the lines of a run script with their file line numbers.
// For block scalars the numbers are exact; for other styles every line maps
// to the line the value starts on.
func (s Step) RunLines() []RunLine {
	if s.Run.Text == "" {
		return nil
	}
	parts := strings.Split(s.Run.Text, "\n")
	out := make([]RunLine, 0, len(parts))
	for i, p := range parts {
		line := s.RunLine
		if s.runBlock {
			line += i
		}
		out = append(out, RunLine{Text: p, Line: line})
	}
	return out
}

// RunLine is one line of a run script.
type RunLine struct {
	Text string
	Line int
}

// resolveAliases replaces alias nodes by the nodes they point at, so anchors
// and aliases in a workflow read like plain values. Every node is visited
// once, which keeps a hostile document from expanding without bound.
func resolveAliases(n *yaml.Node, seen map[*yaml.Node]bool) {
	if n == nil || seen[n] {
		return
	}
	seen[n] = true
	for i, c := range n.Content {
		if c.Kind == yaml.AliasNode && c.Alias != nil {
			n.Content[i] = c.Alias
			c = c.Alias
		}
		resolveAliases(c, seen)
	}
}

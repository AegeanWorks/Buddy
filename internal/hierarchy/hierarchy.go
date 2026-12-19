// Package hierarchy is a pure hierarchical state machine: child states inherit
// transitions from ancestors, entry descends to initial children, and ordered
// first-match rules give deterministic transitions. No I/O, no core imports.
package hierarchy

import "fmt"

type Rule struct {
	From  string
	Event string
	To    string
}

type Spec struct {
	Root    string
	Parent  map[string]string
	Initial map[string]string
	Rules   []Rule
}

type Machine struct {
	root     string
	parent   map[string]string
	initial  map[string]string
	rules    []Rule
	children map[string]int
	states   map[string]bool
}

// New validates and builds a machine: every non-root state must have a known
// parent chain to root (no cycles), every composite state must declare an
// initial descendant, every rule endpoint must be a known state, and duplicate
// (From, Event) rules are rejected so ordered first-match is unambiguous.
func New(spec Spec) (*Machine, error) {
	if spec.Root == "" {
		return nil, fmt.Errorf("hierarchy: root must not be empty")
	}
	m := &Machine{
		root:     spec.Root,
		parent:   map[string]string{},
		initial:  map[string]string{},
		rules:    append([]Rule(nil), spec.Rules...),
		children: map[string]int{},
		states:   map[string]bool{spec.Root: true},
	}
	for st, p := range spec.Parent {
		if st == "" {
			return nil, fmt.Errorf("hierarchy: state name must not be empty")
		}
		if st == spec.Root {
			return nil, fmt.Errorf("hierarchy: root %q must not have a parent", spec.Root)
		}
		if p == "" {
			return nil, fmt.Errorf("hierarchy: state %q has empty parent", st)
		}
		m.parent[st] = p
		m.states[st] = true
		m.states[p] = true
	}
	for child, p := range m.parent {
		if p != spec.Root && m.parent[p] == "" {
			// p exists only as a referenced parent and has no own parent yet; that is
			// a detached intermediate composite -> invalid.
			return nil, fmt.Errorf("hierarchy: parent %q of %q has no parent to root", p, child)
		}
		m.children[p]++
	}
	for st := range m.states {
		if st == spec.Root {
			continue
		}
		seen := map[string]bool{st: true}
		cur := st
		for cur != spec.Root {
			p, ok := m.parent[cur]
			if !ok || p == "" {
				return nil, fmt.Errorf("hierarchy: state %q does not reach root %q", st, spec.Root)
			}
			if seen[p] {
				return nil, fmt.Errorf("hierarchy: parent cycle at %q -> %q", cur, p)
			}
			seen[p] = true
			cur = p
		}
	}
	for st, init := range spec.Initial {
		if !m.states[st] {
			return nil, fmt.Errorf("hierarchy: initial for unknown state %q", st)
		}
		if m.children[st] == 0 {
			return nil, fmt.Errorf("hierarchy: initial declared for leaf %q", st)
		}
		if init == "" || !m.states[init] {
			return nil, fmt.Errorf("hierarchy: initial %q of %q is not a known state", init, st)
		}
		if !m.isDescendant(init, st) || init == st {
			return nil, fmt.Errorf("hierarchy: initial %q is not a descendant of %q", init, st)
		}
		m.initial[st] = init
	}
	for st := range m.children {
		if m.initial[st] == "" {
			return nil, fmt.Errorf("hierarchy: composite state %q has no initial child", st)
		}
	}
	seenRule := map[[2]string]bool{}
	for _, r := range m.rules {
		if !m.states[r.From] {
			return nil, fmt.Errorf("hierarchy: rule from unknown state %q", r.From)
		}
		if !m.states[r.To] {
			return nil, fmt.Errorf("hierarchy: rule to unknown state %q", r.To)
		}
		if r.Event == "" {
			return nil, fmt.Errorf("hierarchy: rule %s -> %s has empty event", r.From, r.To)
		}
		key := [2]string{r.From, r.Event}
		if seenRule[key] {
			return nil, fmt.Errorf("hierarchy: duplicate rule for (%q,%q)", r.From, r.Event)
		}
		seenRule[key] = true
	}
	return m, nil
}

func (m *Machine) isDescendant(state, ancestor string) bool {
	cur := state
	for cur != "" && cur != m.root {
		if cur == ancestor {
			return true
		}
		cur = m.parent[cur]
	}
	return ancestor == m.root
}

func (m *Machine) Root() string { return m.root }

func (m *Machine) Has(state string) bool { return m.states[state] }

// Entry resolves state to a leaf by descending declared initial children.
// Unknown states resolve to "" (consistent with Path's nil).
func (m *Machine) Entry(state string) string {
	if !m.states[state] {
		return ""
	}
	cur := state
	for m.children[cur] > 0 {
		next := m.initial[cur]
		if next == "" || next == cur {
			break
		}
		cur = next
	}
	return cur
}

// Init returns the machine's initial leaf.
func (m *Machine) Init() string { return m.Entry(m.root) }

// Path returns root -> state inclusive (nil for unknown states).
func (m *Machine) Path(state string) []string {
	if !m.states[state] {
		return nil
	}
	var rev []string
	cur := state
	for cur != "" {
		rev = append(rev, cur)
		if cur == m.root {
			break
		}
		cur = m.parent[cur]
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// IsA reports whether state is ancestor itself or one of its descendants.
func (m *Machine) IsA(state, ancestor string) bool {
	if !m.states[state] || !m.states[ancestor] {
		return false
	}
	return m.isDescendant(state, ancestor)
}

// Exited returns states left when moving from -> to, deepest first. Unknown
// endpoints yield nil.
func (m *Machine) Exited(from, to string) []string {
	fp, tp := m.Path(from), m.Path(to)
	if fp == nil || tp == nil {
		return nil
	}
	common := 0
	for common < len(fp) && common < len(tp) && fp[common] == tp[common] {
		common++
	}
	var out []string
	for i := len(fp) - 1; i >= common; i-- {
		out = append(out, fp[i])
	}
	return out
}

// Entered returns states entered when moving from -> to, shallowest first.
// Unknown endpoints yield nil.
func (m *Machine) Entered(from, to string) []string {
	fp, tp := m.Path(from), m.Path(to)
	if fp == nil || tp == nil {
		return nil
	}
	common := 0
	for common < len(fp) && common < len(tp) && fp[common] == tp[common] {
		common++
	}
	if common >= len(tp) {
		return nil
	}
	return append([]string(nil), tp[common:]...)
}

// Next resolves an event with ancestor bubbling: starting at current and walking
// parents up to root, the first matching rule at the nearest ancestor wins
// (rules at that level are checked in declaration order). A composite target is
// resolved to its initial leaf.
func (m *Machine) Next(current, event string) (string, bool) {
	if !m.states[current] {
		return current, false
	}
	for cur := current; ; {
		for _, r := range m.rules {
			if r.From == cur && r.Event == event {
				return m.Entry(r.To), true
			}
		}
		if cur == m.root {
			break
		}
		cur = m.parent[cur]
	}
	return current, false
}

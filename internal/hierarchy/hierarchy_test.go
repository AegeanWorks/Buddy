package hierarchy

import (
	"reflect"
	"testing"
)

func testSpec() Spec {
	return Spec{
		Root: "organism",
		Parent: map[string]string{
			"alive":       "organism",
			"awake":       "alive",
			"awake.idle":  "awake",
			"awake.busy":  "awake",
			"asleep":      "alive",
			"asleep.rest": "asleep",
			"dead":        "organism",
		},
		Initial: map[string]string{
			"organism": "alive",
			"alive":    "awake",
			"awake":    "awake.idle",
			"asleep":   "asleep.rest",
		},
		Rules: []Rule{
			{From: "awake.busy", Event: "work-done", To: "awake.idle"},
			{From: "awake", Event: "sleep", To: "asleep"},
			{From: "awake", Event: "panic", To: "dead"},
			{From: "asleep", Event: "wake", To: "awake"},
			{From: "alive", Event: "die", To: "dead"},
			{From: "organism", Event: "die", To: "dead"},
		},
	}
}

func TestHierarchyBubblesAncestorsAndEntriesInitial(t *testing.T) {
	m, err := New(testSpec())
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Init(); got != "awake.idle" {
		t.Fatalf("Init = %q, want awake.idle", got)
	}
	// Child rule wins over parent rule if both match.
	if next, ok := m.Next("awake.busy", "work-done"); !ok || next != "awake.idle" {
		t.Fatalf("busy work-done = %q,%v", next, ok)
	}
	// Parent rule fires from a child state and resolves target to its initial leaf.
	if next, ok := m.Next("awake.busy", "sleep"); !ok || next != "asleep.rest" {
		t.Fatalf("busy sleep = %q,%v, want asleep.rest", next, ok)
	}
	if next, ok := m.Next("asleep.rest", "wake"); !ok || next != "awake.idle" {
		t.Fatalf("asleep.rest wake = %q,%v, want awake.idle", next, ok)
	}
	// Root ancestor rule fires from any descendant.
	if next, ok := m.Next("asleep.rest", "die"); !ok || next != "dead" {
		t.Fatalf("asleep.rest die = %q,%v, want dead", next, ok)
	}
	if next, ok := m.Next("awake.idle", "nope"); ok || next != "awake.idle" {
		t.Fatalf("unknown event should no-op: %q,%v", next, ok)
	}
}

func TestHierarchyPathsAndExitEntrySets(t *testing.T) {
	m, err := New(testSpec())
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Path("awake.busy"); !reflect.DeepEqual(got, []string{"organism", "alive", "awake", "awake.busy"}) {
		t.Fatalf("Path = %v", got)
	}
	if !m.IsA("awake.busy", "alive") || m.IsA("awake.busy", "asleep") || !m.IsA("awake", "awake") {
		t.Fatal("IsA wrong")
	}
	if got := m.Exited("awake.busy", "asleep.rest"); !reflect.DeepEqual(got, []string{"awake.busy", "awake"}) {
		t.Fatalf("Exited = %v", got)
	}
	if got := m.Entered("awake.busy", "asleep.rest"); !reflect.DeepEqual(got, []string{"asleep", "asleep.rest"}) {
		t.Fatalf("Entered = %v", got)
	}
	if got := m.Exited("awake.idle", "awake.busy"); !reflect.DeepEqual(got, []string{"awake.idle"}) {
		t.Fatalf("sibling Exited = %v", got)
	}
	if got := m.Entered("awake.idle", "awake.busy"); !reflect.DeepEqual(got, []string{"awake.busy"}) {
		t.Fatalf("sibling Entered = %v", got)
	}
	// Unknown states are rejected consistently across the query API.
	if got := m.Entry("ghost"); got != "" {
		t.Fatalf("Entry(unknown) = %q, want empty", got)
	}
	if got := m.Exited("awake.idle", "ghost"); got != nil {
		t.Fatalf("Exited(known, unknown) = %v, want nil", got)
	}
	if got := m.Entered("ghost", "awake.idle"); got != nil {
		t.Fatalf("Entered(unknown, known) = %v, want nil", got)
	}
	if m.Root() != "organism" || !m.Has("awake") || m.Has("ghost") {
		t.Fatal("Root/Has introspection wrong")
	}
	if got := m.Entry("awake"); got != "awake.idle" {
		t.Fatalf("Entry(composite) = %q, want awake.idle", got)
	}
}

func TestHierarchyValidationRejectsBadSpecs(t *testing.T) {
	cases := map[string]Spec{
		"empty root":       {Root: ""},
		"empty state name": {Root: "r", Parent: map[string]string{"": "r"}},
		"missing parent":   {Root: "r", Parent: map[string]string{"a": "ghost"}},
		"cycle":            {Root: "r", Parent: map[string]string{"a": "b", "b": "a"}},
		"root parent":      {Root: "r", Parent: map[string]string{"r": "x", "x": "r"}},
		"missing initial":  {Root: "r", Parent: map[string]string{"a": "r"}},
		"initial leaf":     {Root: "r", Parent: map[string]string{"a": "r"}, Initial: map[string]string{"a": "a"}},
		"bad rule from":    {Root: "r", Parent: map[string]string{"a": "r"}, Initial: map[string]string{"r": "a"}, Rules: []Rule{{From: "ghost", Event: "e", To: "a"}}},
		"bad rule to":      {Root: "r", Parent: map[string]string{"a": "r"}, Initial: map[string]string{"r": "a"}, Rules: []Rule{{From: "r", Event: "e", To: "ghost"}}},
		"empty event":      {Root: "r", Parent: map[string]string{"a": "r"}, Initial: map[string]string{"r": "a"}, Rules: []Rule{{From: "r", Event: "", To: "a"}}},
		"duplicate rule":   {Root: "r", Parent: map[string]string{"a": "r"}, Initial: map[string]string{"r": "a"}, Rules: []Rule{{From: "r", Event: "e", To: "a"}, {From: "r", Event: "e", To: "a"}}},
	}
	for name, spec := range cases {
		if _, err := New(spec); err == nil {
			t.Errorf("%s: expected validation error", name)
		}
	}
}

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// the levels every checklist item in body parses to
func levels(body string) []int {
	t := parseTree(body)
	out := make([]int, 0, len(t.items))
	for _, it := range t.items {
		out = append(out, it.level)
	}
	return out
}

func eqInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestTreeLevels(t *testing.T) {
	cases := []struct {
		name, body string
		want       []int
	}{
		{"flat", "- [ ] a\n- [ ] b", []int{0, 0}},
		{"two space", "- [ ] a\n  - [ ] b\n    - [ ] c", []int{0, 1, 2}},
		{"four space", "- [ ] a\n    - [ ] b\n        - [ ] c", []int{0, 1, 2}},
		{"mixed widths", "- [ ] a\n   - [ ] b\n- [ ] c\n      - [ ] d", []int{0, 1, 0, 1}},
		{"tabs count four", "- [ ] a\n\t- [ ] b", []int{0, 1}},
		{"outdent returns", "- [ ] a\n  - [ ] b\n    - [ ] c\n  - [ ] d", []int{0, 1, 2, 1}},
		{"heading resets", "- [ ] a\n  - [ ] b\n# H\n  - [ ] c", []int{0, 1, 0}},
		{"fence ignored", "- [ ] a\n```\n  - [ ] fake\n```\n  - [ ] b", []int{0, 1}},
	}
	for _, c := range cases {
		if got := levels(c.body); !eqInts(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// the labels of the chain, root first
func chainLabels(body string) []string {
	tr := parseTree(body)
	out := []string{}
	for _, i := range tr.chain() {
		out = append(out, tr.items[i].label)
	}
	return out
}

func TestChain(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"top level only", "- [ ] a\n- [ ] b", "a"},
		{"skips completed root", "- [x] a\n- [ ] b", "b"},
		{"descends to first open", "- [ ] p\n  - [x] A\n  - [ ] E", "p/E"},
		{"all children done stops at parent", "- [ ] p\n  - [x] A\n  - [x] B", "p"},
		{"three deep", "- [ ] p\n  - [ ] q\n    - [ ] r", "p/q/r"},
		{"skips done at each level", "- [ ] p\n  - [x] q\n  - [ ] r\n    - [x] s\n    - [ ] t", "p/r/t"},
		{"grandchild is not a child", "- [ ] p\n    - [x] q\n        - [ ] deep", "p"},
		{"nothing open", "- [x] a\n- [x] b", ""},
		{"empty", "", ""},
	}
	for _, c := range cases {
		if got := strings.Join(chainLabels(c.body), "/"); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestDescendants(t *testing.T) {
	tr := parseTree("- [ ] p\n  - [x] a\n    - [ ] a1\n  - [ ] b\n- [ ] q")
	if lo, hi := tr.descendants(0); lo != 1 || hi != 4 {
		t.Fatalf("descendants of p: %d..%d, want 1..4", lo, hi)
	}
	if n := tr.openDescendants(0); n != 2 {
		t.Errorf("open under p: %d, want 2", n)
	}
	if n := tr.openDescendants(1); n != 1 {
		t.Errorf("open under a: %d, want 1", n)
	}
	if n := tr.openDescendants(4); n != 0 {
		t.Errorf("open under q: %d, want 0", n)
	}
}

func TestSetChecked(t *testing.T) {
	cases := []struct{ in, on, off string }{
		{"- [ ] a", "- [x] a", "- [ ] a"},
		{"  * [X] b  ", "  * [x] b  ", "  * [ ] b  "},
		{"\t+ [ ] c", "\t+ [x] c", "\t+ [ ] c"},
		{"plain text", "plain text", "plain text"},
	}
	for _, c := range cases {
		if got := setChecked(c.in, true); got != c.on {
			t.Errorf("%q on: got %q, want %q", c.in, got, c.on)
		}
		if got := setChecked(c.in, false); got != c.off {
			t.Errorf("%q off: got %q, want %q", c.in, got, c.off)
		}
	}
}

// writes body to a temp file and hands back its path
func taskFile(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "todo.md")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestEditTaskFileWritesInPlace(t *testing.T) {
	body := "# Plan\n\nsome prose\n\n- [ ] p\n  - [x] A\n  - [ ] E\n\n> note\n"
	p := taskFile(t, body)

	// E is the current item, on line 6
	if err := editTaskFile(p, 6, "E", func(tr *mdTree, i int) { tr.set(i, true) }); err != nil {
		t.Fatalf("write: %v", err)
	}
	want := strings.Replace(body, "  - [ ] E", "  - [x] E", 1)
	if got := readFile(t, p); got != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestEditTaskFileKeepsMode(t *testing.T) {
	p := taskFile(t, "- [ ] a\n")
	if err := os.Chmod(p, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := editTaskFile(p, 0, "a", func(tr *mdTree, i int) { tr.set(i, true) }); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
}

func TestEditTaskFileRefusesStaleLine(t *testing.T) {
	body := "- [ ] p\n  - [ ] E\n"
	p := taskFile(t, body)

	// the label no longer matches what was on screen
	if err := editTaskFile(p, 1, "was something else", func(tr *mdTree, i int) { tr.set(i, true) }); err != errStale {
		t.Fatalf("got %v, want errStale", err)
	}
	// the line index moved under the same label
	if err := editTaskFile(p, 7, "E", func(tr *mdTree, i int) { tr.set(i, true) }); err != errStale {
		t.Fatalf("moved line: got %v, want errStale", err)
	}
	if got := readFile(t, p); got != body {
		t.Fatalf("file was touched: %q", got)
	}
}

func TestEditTaskFileMissing(t *testing.T) {
	p := filepath.Join(t.TempDir(), "gone.md")
	if err := editTaskFile(p, 0, "a", func(*mdTree, int) {}); err == nil {
		t.Fatal("want an error for a missing file")
	}
}

func TestSetAllCompletesEveryDepth(t *testing.T) {
	body := "- [ ] p\n  - [ ] a\n    - [ ] a1\n      - [ ] a2\n  - [x] b\n- [ ] q\n"
	p := taskFile(t, body)

	if err := editTaskFile(p, 0, "p", func(tr *mdTree, i int) { tr.setAll(i, true) }); err != nil {
		t.Fatal(err)
	}
	want := "- [x] p\n  - [x] a\n    - [x] a1\n      - [x] a2\n  - [x] b\n- [ ] q\n"
	if got := readFile(t, p); got != want {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want)
	}
}

func TestParseMarkdownTodoCarriesTree(t *testing.T) {
	r := parseMarkdownTodo("- [ ] p\n  - [ ] E\n")
	if r.tree == nil || len(r.tree.items) != 2 {
		t.Fatal("markdown source should carry its tree")
	}
	// a fully checked file still carries one, so T can open it
	r = parseMarkdownTodo("- [x] p\n")
	if r.tree == nil || r.tree.hasOpen() {
		t.Fatal("a closed file should carry a tree with nothing open")
	}
	if parseDrawdeck("---\ncurrent: x\n---\n").tree != nil {
		t.Error("only a markdown source carries a tree")
	}
}

func TestReadSourceStampsPath(t *testing.T) {
	home := t.TempDir()
	homeDirFn = func() (string, error) { return home, nil }
	t.Cleanup(func() { homeDirFn = os.UserHomeDir })
	if err := os.WriteFile(filepath.Join(home, "todo.md"), []byte("- [ ] a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := readSource(srcMarkdown, "todo.md")
	if r.tree == nil || r.tree.path != filepath.Join(home, "todo.md") {
		t.Fatalf("path not stamped: %+v", r.tree)
	}
}

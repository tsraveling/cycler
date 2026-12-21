package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// @region tasks:model -- MARKDOWN TASK TREE

// a checklist item in a markdown todo file
type mdItem struct {
	// index into mdTree.lines
	line int
	// leading whitespace in columns, as the file writes it
	indent int
	// nesting depth, 0 for a top-level item
	level   int
	checked bool
	label   string
}

// a parsed markdown todo file, kept whole so an edit can be written back
type mdTree struct {
	path  string
	lines []string
	items []mdItem
}

var headingRe = regexp.MustCompile(`^(#{1,6})\s`)

// heading depth, or 0 when the line is not a heading
func headingLevel(line string) int {
	m := headingRe.FindStringSubmatch(line)
	if m == nil {
		return 0
	}
	return len(m[1])
}

// the checklist items of a markdown body. nesting comes from an indent stack
// rather than a fixed width, so a file mixing two- and four-space indents still
// nests the way it reads. a heading starts the nesting over.
func parseTree(body string) *mdTree {
	lines := strings.Split(body, "\n")
	t := &mdTree{lines: lines}
	// indents of the open ancestors
	var stack []int
	inFence := false
	for i, line := range lines {
		if isFence(line) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if headingLevel(line) > 0 {
			stack = stack[:0]
			continue
		}
		ind, checked, label, ok := checkboxAt(line)
		if !ok {
			continue
		}
		for len(stack) > 0 && stack[len(stack)-1] >= ind {
			stack = stack[:len(stack)-1]
		}
		t.items = append(t.items, mdItem{line: i, indent: ind, level: len(stack), checked: checked, label: label})
		stack = append(stack, ind)
	}
	return t
}

// the first open top-level item, then the first open item at each level under
// it, ending at the current item. empty when nothing is open.
func (t *mdTree) chain() []int {
	if t == nil {
		return nil
	}
	root := -1
	for i, it := range t.items {
		if it.level == 0 && !it.checked {
			root = i
			break
		}
	}
	if root < 0 {
		return nil
	}
	out := []int{root}
	for {
		kid := t.firstOpenChild(out[len(out)-1])
		if kid < 0 {
			return out
		}
		out = append(out, kid)
	}
}

// the first unchecked direct child of i, or -1
func (t *mdTree) firstOpenChild(i int) int {
	lvl := t.items[i].level
	for j := i + 1; j < len(t.items); j++ {
		if t.items[j].level <= lvl {
			break
		}
		if t.items[j].level == lvl+1 && !t.items[j].checked {
			return j
		}
	}
	return -1
}

// the half-open index range of i's descendants
func (t *mdTree) descendants(i int) (int, int) {
	j := i + 1
	for j < len(t.items) && t.items[j].level > t.items[i].level {
		j++
	}
	return i + 1, j
}

func (t *mdTree) openDescendants(i int) int {
	n := 0
	lo, hi := t.descendants(i)
	for _, it := range t.items[lo:hi] {
		if !it.checked {
			n++
		}
	}
	return n
}

func (t *mdTree) hasOpen() bool { return len(t.chain()) > 0 }

// the item at a given file line carrying a given label, or -1. identity is both
// so an edit cannot land on a line the file has since rewritten.
func (t *mdTree) indexOf(line int, label string) int {
	for i, it := range t.items {
		if it.line == line && it.label == label {
			return i
		}
	}
	return -1
}

// @region tasks:write -- CHECKING ITEMS OFF ON DISK

var errStale = errors.New("file changed on disk")

// flips the box on one line, leaving bullet, indent and trailing text alone
func setChecked(line string, checked bool) string {
	m := checkboxRe.FindStringSubmatchIndex(line)
	if m == nil {
		return line
	}
	box := " "
	if checked {
		box = "x"
	}
	return line[:m[4]] + box + line[m[5]:]
}

func (t *mdTree) set(i int, checked bool) {
	t.lines[t.items[i].line] = setChecked(t.lines[t.items[i].line], checked)
	t.items[i].checked = checked
}

// i and every descendant under it, at any depth
func (t *mdTree) setAll(i int, checked bool) {
	t.set(i, checked)
	lo, hi := t.descendants(i)
	for j := lo; j < hi; j++ {
		t.set(j, checked)
	}
}

// writes the lines back, keeping the file's mode
func (t *mdTree) write(path string) error {
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	return os.WriteFile(path, []byte(strings.Join(t.lines, "\n")), mode)
}

// applies one edit to the file on disk. the file is read again first and the
// target line has to still carry the label that was on screen, so an edit made
// elsewhere since the read is never clobbered.
func editTaskFile(path string, line int, label string, fn func(*mdTree, int)) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	t := parseTree(string(data))
	t.path = path
	i := t.indexOf(line, label)
	if i < 0 {
		return errStale
	}
	fn(t, i)
	return t.write(path)
}

func subtaskPrompt(n int) string { return fmt.Sprintf("Complete %d subtasks?", n) }

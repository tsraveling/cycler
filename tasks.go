package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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

// the first open item in file order, then the first open item at each level
// under it, ending at the current item. empty when nothing is open.
func (t *mdTree) chain() []int {
	if t == nil {
		return nil
	}
	// the first open item in file order, whatever its depth. normally that is
	// the first top-level one, but an open child under a parent that was
	// checked off still counts. parseMarkdownTodo picks the status line the
	// same way, and the two must never name different items: the tree bolds
	// what `t` writes.
	root := -1
	for i, it := range t.items {
		if !it.checked {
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

// writes the lines back. this is the user's own todo file, so the write goes
// through a temp file and a rename: a crash partway cannot leave the file empty
// or torn, only old or new. a symlinked target is written through to the file
// it points at. the rename itself is not fsynced, so a power loss can lose the
// edit and leave the previous file whole. a rename also swaps the inode, so
// ownership, hard links and extended attributes are not carried over, and a
// watcher sees a delete and a create rather than a change.
//
// the temp file is fsynced, which blocks the update loop. that is the same
// trade the day state already makes in writeJSON, on a far hotter path.
//
// a temp file needs a writable directory, which a plain write did not, so a
// directory that refuses one on permission grounds falls back to writing in
// place rather than failing a file that used to work. no other error falls
// back: a full disk would otherwise truncate the file and then fail to refill
// it, which is the one outcome this function exists to prevent.
func (t *mdTree) write(path string) error {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	mode := os.FileMode(0o644)
	if fi, err := os.Stat(path); err == nil {
		mode = fi.Mode().Perm()
	}
	body := []byte(strings.Join(t.lines, "\n"))

	// a rename needs a writable directory, not a writable file, so the
	// permission the old in-place write enforced has to be asked for directly.
	// a file the user made read-only on purpose stays that way.
	if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
		f.Close()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), tempPattern(path))
	if err != nil {
		if !errors.Is(err, fs.ErrPermission) {
			return err
		}
		return os.WriteFile(path, body, mode)
	}
	defer os.Remove(tmp.Name())

	if _, err := tmp.Write(body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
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

// the name a write's temp file takes. dotted, because a process killed between
// the create and the rename leaves it behind, and these files sit in notes
// directories that sync whatever they find.
func tempPattern(path string) string { return "." + filepath.Base(path) + ".tmp*" }

func subtaskPrompt(n int) string { return fmt.Sprintf("Complete %d subtasks?", n) }

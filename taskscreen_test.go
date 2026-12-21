package main

import (
	"os"
	"strings"
	"testing"
)

func screenRows(t *testing.T, body string, cw, rows int) []string {
	t.Helper()
	p := taskFile(t, body)
	ts := loadTaskScreen(p)
	if ts == nil {
		t.Fatal("could not load the file")
	}
	out := ts.rows(cw, rows)
	plain := make([]string, len(out))
	for i, l := range out {
		plain[i] = strings.TrimRight(stripANSI(l), " ")
	}
	return plain
}

func TestTaskScreenShowsEveryLine(t *testing.T) {
	body := "# Plan\n\nsome prose\n\n- [ ] p\n  - [x] A\n  - [ ] E\n"
	got := screenRows(t, body, 60, 20)
	want := []string{
		"  # Plan",
		"",
		"  some prose",
		"",
		"  □ p",
		"    ■ A",
		"▶   □ E",
		// the file's trailing newline is a line of its own
		"",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
}

func TestTaskScreenKeepsFileIndentation(t *testing.T) {
	// four-space indent in the file stays four columns on screen
	got := screenRows(t, "- [ ] p\n    - [ ] deep\n", 60, 10)
	if got[1] != "▶     □ deep" {
		t.Fatalf("got %q", got)
	}
}

func TestTaskScreenCursorStartsOnTheCurrentItem(t *testing.T) {
	p := taskFile(t, "- [ ] p\n  - [x] A\n  - [ ] E\n")
	ts := loadTaskScreen(p)
	if ts.cur != 2 {
		t.Fatalf("cursor at %d, want 2", ts.cur)
	}
}

func TestTaskScreenWindowsAroundTheCursor(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString("- [x] done\n")
	}
	b.WriteString("- [ ] last\n")
	got := screenRows(t, b.String(), 60, 5)
	if len(got) != 5 {
		t.Fatalf("got %d rows, want 5", len(got))
	}
	found := false
	for _, r := range got {
		if strings.Contains(r, "last") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the cursor fell out of the window: %q", got)
	}
}

func TestTaskScreenMissingFile(t *testing.T) {
	if loadTaskScreen(taskFile(t, "ok")+".gone") != nil {
		t.Fatal("a missing file should not open a screen")
	}
}

func TestHeadingLevel(t *testing.T) {
	cases := []struct {
		in   string
		want int
	}{
		{"# one", 1}, {"## two", 2}, {"### three", 3}, {"#### four", 4},
		{"###### six", 6}, {"####### seven", 0}, {"#nospace", 0}, {"text", 0},
	}
	for _, c := range cases {
		if got := headingLevel(c.in); got != c.want {
			t.Errorf("%q: got %d, want %d", c.in, got, c.want)
		}
	}
}

func TestTaskScreenViewStates(t *testing.T) {
	setup(t)
	m, _ := withTaskFile(t, "- [ ] p\n  - [ ] a\n    - [ ] a1\n")
	m.w, m.h = 70, 20
	m = send(m, "T")

	out := stripANSI(m.View())
	for _, want := range []string{"□ p", "j/k move", "esc back"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}

	// the prompt takes the helpline
	for m.ts.cur > 0 {
		m = send(m, "k")
	}
	m = send(m, " ")
	if out = stripANSI(m.View()); !strings.Contains(out, "Complete 2 subtasks? y/n") {
		t.Fatalf("prompt missing:\n%s", out)
	}
	m = send(m, "n")

	// and so does a write error
	m.flash("boom")
	if out = stripANSI(m.View()); !strings.Contains(out, "boom") {
		t.Fatalf("flash missing:\n%s", out)
	}
}

func TestTaskScreenEmptyFile(t *testing.T) {
	setup(t)
	m, _ := withTaskFile(t, "")
	m.w, m.h = 70, 20
	m = send(m, "T")
	// no items, so toggling and moving are no-ops rather than panics
	m = send(m, " ", "j", "k", "enter")
	if m.scr != scrTasks {
		t.Fatalf("screen left, got %d", m.scr)
	}
}

func TestTaskScreenSurvivesADeletedFile(t *testing.T) {
	setup(t)
	m, path := withTaskFile(t, "- [ ] a\n")
	m = send(m, "T")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	m = send(m, " ")
	if m.fl == nil {
		t.Error("want a flash after a failed write")
	}
	if m.scr != scrTasks {
		t.Errorf("the screen should stay open, got %d", m.scr)
	}
}

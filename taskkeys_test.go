package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

// a one-item cycler whose source is a markdown file on disk
func withTaskFile(t *testing.T, body string) (model, string) {
	t.Helper()
	path := taskFile(t, body)
	c := &config{}
	c.Items = append(c.Items, item{
		ID: newID(), Name: "PHB", Seconds: 60,
		Source: srcMarkdown, SourceConfig: path,
	})
	c.save()
	return newModel(), path
}

const twoDeep = "- [ ] p\n  - [x] A\n  - [ ] E\n"

func TestTaskSourceOnlyForMarkdown(t *testing.T) {
	setup(t)
	m, path := withTaskFile(t, twoDeep)
	id, tree, ok := m.taskSource()
	if !ok || id != m.s.Current || tree.path != path {
		t.Fatalf("markdown source not found: %v %v", id, ok)
	}

	m2 := withItems(t, "PHB")
	if _, _, ok := m2.taskSource(); ok {
		t.Error("a static source has no task tree")
	}
}

func TestTaskConfirmWritesTheCurrentItem(t *testing.T) {
	setup(t)
	m, path := withTaskFile(t, twoDeep)

	m = send(m, "t")
	if m.tp == nil || m.tp.label != "E" {
		t.Fatalf("t should arm the current item, got %+v", m.tp)
	}
	// the pending item renders with its own glyph
	if !strings.Contains(stripANSI(m.View()), boxPending+" E") {
		t.Errorf("pending glyph missing from the view")
	}

	m = send(m, "y")
	if m.tp != nil {
		t.Error("the confirm should close")
	}
	if got := readFile(t, path); got != "- [ ] p\n  - [x] A\n  - [x] E\n" {
		t.Fatalf("got %q", got)
	}
}

func TestTaskConfirmSecondTConfirms(t *testing.T) {
	setup(t)
	m, path := withTaskFile(t, twoDeep)

	m = send(m, "t", "t")
	if m.tp != nil {
		t.Error("the confirm should close")
	}
	if got := readFile(t, path); got != "- [ ] p\n  - [x] A\n  - [x] E\n" {
		t.Fatalf("got %q", got)
	}
}

func TestTaskConfirmCancels(t *testing.T) {
	setup(t)
	m, path := withTaskFile(t, twoDeep)

	m = send(m, "t", "n")
	if m.tp != nil {
		t.Error("n should close the confirm")
	}
	if got := readFile(t, path); got != twoDeep {
		t.Fatalf("the file was touched: %q", got)
	}

	// any other key cancels too, and is not passed on to the timer
	m = send(m, "t", " ")
	if m.tp != nil || m.s.Timer != timerIdle {
		t.Errorf("the confirm should swallow the key: %v %v", m.tp, m.s.Timer)
	}
	if got := readFile(t, path); got != twoDeep {
		t.Fatalf("the file was touched: %q", got)
	}
}

func TestTaskConfirmFlashesOnStaleLine(t *testing.T) {
	setup(t)
	m, path := withTaskFile(t, twoDeep)
	m = send(m, "t")

	// the file is rewritten between the keypress and the answer
	if err := os.WriteFile(path, []byte("- [ ] something else\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m = send(m, "y")
	if m.fl == nil || m.fl.text != flashStale {
		t.Fatalf("want a stale flash, got %+v", m.fl)
	}
	if got := readFile(t, path); got != "- [ ] something else\n" {
		t.Fatalf("the file was overwritten: %q", got)
	}
}

func TestFlashExpires(t *testing.T) {
	setup(t)
	m, _ := withTaskFile(t, twoDeep)
	m.flash("boom")
	if !strings.Contains(stripANSI(m.View()), "boom") {
		t.Error("the flash should be on screen")
	}
	m = runClock(m, int(flashFor/time.Second)+1)
	if m.fl != nil {
		t.Error("the flash should have expired")
	}
}

func TestTaskKeysStandAsideForAPrompt(t *testing.T) {
	setup(t)
	m, _ := withTaskFile(t, twoDeep)
	m = send(m, "s")
	if m.prompt == nil {
		t.Fatal("want the skip prompt")
	}
	m = send(m, "t")
	if m.tp != nil {
		t.Error("t should not arm while a prompt is open")
	}
}

func TestTaskScreenOpensAndReturns(t *testing.T) {
	setup(t)
	m, _ := withTaskFile(t, twoDeep)

	m = send(m, "T")
	if m.scr != scrTasks || m.ts == nil {
		t.Fatalf("T should open the task screen, got %d", m.scr)
	}
	m = send(m, "esc")
	if m.scr != scrCycler || m.ts != nil {
		t.Fatalf("esc should return, got %d", m.scr)
	}
}

func TestTaskScreenTogglesAndWrites(t *testing.T) {
	setup(t)
	m, path := withTaskFile(t, twoDeep)
	m = send(m, "T")

	// the cursor lands on E
	m = send(m, " ")
	if got := readFile(t, path); got != "- [ ] p\n  - [x] A\n  - [x] E\n" {
		t.Fatalf("complete: got %q", got)
	}
	// and toggles back
	m = send(m, " ")
	if got := readFile(t, path); got != twoDeep {
		t.Fatalf("uncomplete: got %q", got)
	}
	// k walks up to A, enter toggles it
	m = send(m, "k", "enter")
	if got := readFile(t, path); got != "- [ ] p\n  - [ ] A\n  - [ ] E\n" {
		t.Fatalf("uncomplete A: got %q", got)
	}
}

func TestTaskScreenPromptsForSubtasks(t *testing.T) {
	setup(t)
	body := "- [ ] p\n  - [ ] a\n    - [ ] a1\n  - [x] b\n"
	m, path := withTaskFile(t, body)
	m = send(m, "T")

	// walk the cursor up to p
	for m.ts.cur > 0 {
		m = send(m, "k")
	}
	m = send(m, " ")
	if m.ts.prompt == nil || m.ts.prompt.prompt != "Complete 2 subtasks?" {
		t.Fatalf("want the subtask prompt, got %+v", m.ts.prompt)
	}
	// n does nothing
	m = send(m, "n")
	if m.ts.prompt != nil || readFile(t, path) != body {
		t.Fatalf("n should leave the file alone: %q", readFile(t, path))
	}
	// y completes every depth
	m = send(m, " ", "y")
	if got := readFile(t, path); got != "- [x] p\n  - [x] a\n    - [x] a1\n  - [x] b\n" {
		t.Fatalf("got %q", got)
	}
}

func TestTaskScreenQuits(t *testing.T) {
	setup(t)
	m, _ := withTaskFile(t, twoDeep)
	m = send(m, "T", "q")
	if !m.quitting {
		t.Error("q should quit from the task screen")
	}
}

func TestTaskHelpEntries(t *testing.T) {
	setup(t)
	m, _ := withTaskFile(t, twoDeep)
	keys := strings.Join(m.cyclerKeys(), " ")
	if !strings.Contains(keys, "t complete") || !strings.Contains(keys, "T tasks") {
		t.Fatalf("want both task keys, got %q", keys)
	}

	// a file with nothing open offers only the screen
	m2, _ := withTaskFile(t, "- [x] done\n")
	keys = strings.Join(m2.cyclerKeys(), " ")
	if strings.Contains(keys, "t complete") || !strings.Contains(keys, "T tasks") {
		t.Fatalf("want only T, got %q", keys)
	}

	// a static source offers neither
	keys = strings.Join(withItems(t, "PHB").cyclerKeys(), " ")
	if strings.Contains(keys, "tasks") {
		t.Fatalf("static source should offer no task keys, got %q", keys)
	}
}

func TestTaskTreeRendersInTheCyclerView(t *testing.T) {
	setup(t)
	m, _ := withTaskFile(t, twoDeep)
	m.w, m.h = 80, 30
	out := stripANSI(m.View())
	for _, want := range []string{boxOpen + " p", boxDone + " A", boxOpen + " E"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q from the view:\n%s", want, out)
		}
	}
}

// a day shaped by one standard block whose source is a markdown file
func blockTaskModel(t *testing.T, body string) (model, string) {
	t.Helper()
	path := taskFile(t, body)
	c := &config{}
	c.Blocks = append(c.Blocks, block{
		ID: newID(), Title: "Deep Work", Type: blkStandard, Color: "blue",
		Start: 13 * 60, End: 16 * 60, Source: srcMarkdown, SourceConfig: path,
	})
	c.save()
	return newModel(), path
}

func TestTaskKeysUnderAStandardBlock(t *testing.T) {
	setup(t)
	m, path := blockTaskModel(t, twoDeep)
	m.w, m.h = 80, 26

	if _, _, ok := m.taskSource(); !ok {
		t.Fatal("a standard block's markdown source should be reachable")
	}
	if keys := strings.Join(m.blockKeys(), " "); !strings.Contains(keys, "t complete") {
		t.Fatalf("block keymap missing the task keys: %q", keys)
	}
	// the tree reaches the block's status space
	if out := stripANSI(m.View()); !strings.Contains(out, boxDone+" A") {
		t.Fatalf("tree missing from the block view:\n%s", out)
	}

	m = send(m, "t", "y")
	if got := readFile(t, path); got != "- [ ] p\n  - [x] A\n  - [x] E\n" {
		t.Fatalf("got %q", got)
	}

	m = send(m, "T")
	if m.scr != scrTasks {
		t.Fatalf("T should open the screen from a block, got %d", m.scr)
	}
}

func TestStatusCapOnlyGrowsForAnOpenTree(t *testing.T) {
	setup(t)
	m, _ := blockTaskModel(t, twoDeep)
	id := m.c.Blocks[0].ID
	if got := m.statusCap(id); got <= srcMainRows+srcSubRows {
		t.Errorf("an open tree should fill the status space, got %d", got)
	}

	m2, _ := blockTaskModel(t, "- [x] all done\n")
	if got := m2.statusCap(m2.c.Blocks[0].ID); got != srcMainRows+srcSubRows {
		t.Errorf("a closed tree keeps the plain cap, got %d", got)
	}
}

func TestNonMarkdownStatusIsUnchanged(t *testing.T) {
	setup(t)
	m := withItems(t, "PHB")
	m.w, m.h = 80, 26
	out := stripANSI(m.View())
	if !strings.Contains(out, "PHB text") {
		t.Fatalf("static source should still render its text:\n%s", out)
	}
	if strings.Contains(out, boxOpen) || strings.Contains(out, boxDone) {
		t.Errorf("a static source should draw no checkboxes")
	}
}

func TestMissingMarkdownFileOffersNoTaskKeys(t *testing.T) {
	setup(t)
	m, path := withTaskFile(t, twoDeep)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	m.refreshSources()
	if _, _, ok := m.taskSource(); ok {
		t.Error("a missing file should offer no task source")
	}
	m = send(m, "t", "T")
	if m.tp != nil || m.scr == scrTasks {
		t.Error("t and T should do nothing")
	}
}

func TestTaskScreenHoldsItsPathAcrossARollover(t *testing.T) {
	setup(t)
	m, path := withTaskFile(t, twoDeep)
	m = send(m, "T")
	before := m.ts.path

	// a tick a day later must not disturb the open screen
	m = runClock(m, 1)
	if m.scr != scrTasks || m.ts.path != before || before != path {
		t.Fatalf("the screen moved: %d %q", m.scr, m.ts.path)
	}
}

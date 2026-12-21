package main

import (
	"strings"
	"testing"
)

// the rendered tree with styling stripped and padding trimmed
func plainRows(body string, pending, cw, rows int) []string {
	out := taskRows(parseTree(body), pending, cw, rows)
	plain := make([]string, len(out))
	for i, l := range out {
		plain[i] = strings.TrimRight(stripANSI(l), " ")
	}
	return plain
}

// drops SGR sequences so a row can be compared as text
func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == 0x1b {
			for i < len(s) && s[i] != 'm' {
				i++
			}
			i++
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// the rows with the centering pad removed from the left
func dedent(rows []string) []string {
	pad := -1
	for _, r := range rows {
		n := len(r) - len(strings.TrimLeft(r, " "))
		if r != "" && (pad < 0 || n < pad) {
			pad = n
		}
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		if len(r) >= pad {
			out[i] = r[pad:]
		}
	}
	return out
}

const ladderBody = "- [ ] Top level item\n  - [x] A\n  - [x] B\n  - [x] C\n  - [x] D\n  - [ ] E\n"

func TestTaskRowsFull(t *testing.T) {
	got := dedent(plainRows(ladderBody, -1, 60, 10))
	want := []string{
		"□ Top level item",
		"  ■ A", "  ■ B", "  ■ C", "  ■ D",
		"  □ E",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
}

func TestTaskRowsCollapsed(t *testing.T) {
	got := dedent(plainRows(ladderBody, -1, 60, 3))
	want := []string{"□ Top level item", "  (4 completed items)", "  □ E"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
}

func TestTaskRowsSingularCollapse(t *testing.T) {
	got := dedent(plainRows("- [ ] p\n  - [x] A\n  - [ ] E\n  - [ ] F\n", -1, 60, 3))
	if got[1] != "  (1 completed item)" {
		t.Fatalf("got %q", got)
	}
}

func TestTaskRowsTrimsFromTheBottom(t *testing.T) {
	// the chain is p/E; F and G are open, so neither collapses
	body := "- [ ] p\n  - [ ] E\n  - [ ] F\n  - [ ] G\n"
	got := dedent(plainRows(body, -1, 60, 3))
	want := []string{"□ p", "  □ E", "  □ F"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
}

func TestTaskRowsNeverCutsTheChain(t *testing.T) {
	// the chain is p/E; F and q are open and off-chain, so both go before E does
	body := "- [ ] p\n  - [ ] E\n  - [ ] F\n- [ ] q\n"
	got := dedent(plainRows(body, -1, 60, 2))
	want := []string{"□ p", "  □ E"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
}

const deepBody = "- [ ] p\n  - [ ] q\n    - [ ] r\n      - [ ] s\n"

func TestTaskRowsChainTail(t *testing.T) {
	// four deep, two rows: the root marked as elided, then the current item at
	// its own indent
	got := dedent(plainRows(deepBody, -1, 60, 2))
	want := []string{"□ p (...)", "      □ s"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}

	got = dedent(plainRows(deepBody, -1, 60, 3))
	want = []string{"□ p (...)", "    □ r", "      □ s"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
}

func TestTaskRowsLone(t *testing.T) {
	got := dedent(plainRows(deepBody, -1, 60, 1))
	if len(got) != 1 || got[0] != "(...) □ s" {
		t.Fatalf("got %q", got)
	}
	// a single-item chain needs no marker
	got = dedent(plainRows("- [ ] only\n", -1, 60, 1))
	if len(got) != 1 || got[0] != "□ only" {
		t.Fatalf("got %q", got)
	}
}

func TestTaskRowsPendingGlyph(t *testing.T) {
	// E sits on file line 5
	got := dedent(plainRows(ladderBody, 5, 60, 3))
	if got[2] != "  ▣ E" {
		t.Fatalf("got %q", got)
	}
	// a line that is not the current item is untouched
	got = dedent(plainRows(ladderBody, 0, 60, 3))
	if got[2] != "  □ E" {
		t.Fatalf("got %q", got)
	}
}

func TestTaskRowsWrapsWithHangingIndent(t *testing.T) {
	long := "- [ ] p\n  - [ ] " + strings.Repeat("word ", 8) + "\n"
	got := dedent(plainRows(long, -1, 30, 10))
	if len(got) < 3 {
		t.Fatalf("expected a wrap, got %q", got)
	}
	// continuations align past the glyph, which sits two columns in
	if !strings.HasPrefix(got[2], "    ") || strings.HasPrefix(got[2], "     ") {
		t.Fatalf("hanging indent wrong: %q", got)
	}
}

func TestTaskRowsCentersTheColumn(t *testing.T) {
	rows := taskRows(parseTree("- [ ] a\n"), -1, 100, 4)
	if len(rows) != 1 {
		t.Fatalf("got %d rows", len(rows))
	}
	// the column is 60 wide inside 100, so it starts 20 columns in
	if n := len(rows[0]) - len(strings.TrimLeft(rows[0], " ")); n != 20 {
		t.Errorf("pad %d, want 20", n)
	}
}

func TestTaskRowsEmpty(t *testing.T) {
	if r := taskRows(parseTree("- [x] a\n"), -1, 60, 4); r != nil {
		t.Errorf("a closed file should render nothing, got %q", r)
	}
	if r := taskRows(nil, -1, 60, 4); r != nil {
		t.Errorf("no tree should render nothing")
	}
	if r := taskRows(parseTree("- [ ] a\n"), -1, 60, 0); r != nil {
		t.Errorf("no rows should render nothing")
	}
}

func TestTaskRowsContinuesPastTheSubtree(t *testing.T) {
	body := "- [x] skipped\n- [ ] p\n  - [ ] E\n- [ ] q\n"
	got := dedent(plainRows(body, -1, 60, 10))
	want := []string{"□ p", "  □ E", "□ q"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
}

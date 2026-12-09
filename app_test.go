package main

import (
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

var testNow = time.Date(2026, 10, 21, 14, 0, 0, 0, time.Local)

// isolates config and pins the clock; the returned func moves the clock
func setup(t *testing.T) func(time.Time) {
	prevDir := configDirFn
	dir := t.TempDir()
	configDirFn = func() string { return dir }
	now := testNow
	nowFn = func() time.Time { return now }
	notifyFn = func(string) {}
	t.Cleanup(func() { nowFn = time.Now; notifyFn = notifyDone; configDirFn = prevDir })
	return func(n time.Time) { now = n }
}

func key(s string) tea.KeyMsg {
	switch s {
	case " ":
		return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune(" ")}
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	case "shift+tab":
		return tea.KeyMsg{Type: tea.KeyShiftTab}
	case "backspace":
		return tea.KeyMsg{Type: tea.KeyBackspace}
	case "right":
		return tea.KeyMsg{Type: tea.KeyRight}
	case "left":
		return tea.KeyMsg{Type: tea.KeyLeft}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func send(m model, keys ...string) model {
	for _, k := range keys {
		next, _ := m.Update(key(k))
		m = next.(model)
	}
	return m
}

func typeText(m model, s string) model {
	for _, r := range s {
		m = send(m, string(r))
	}
	return m
}

// runs the clock forward in one-second ticks, below the sleep threshold
func runClock(m model, secs int) model {
	t := m.lastTick
	for i := 0; i < secs; i++ {
		t = t.Add(time.Second)
		next, _ := m.Update(tickMsg(t))
		m = next.(model)
	}
	return m
}

// walks the form selection to a field; forms are short so a bounded loop is
// cheaper than hard-coding key counts that shift when lines are added
func toField(m model, fl field) model {
	// j is literal text while editing, so the cursor has to come out first
	if m.f.editing {
		m = send(m, "esc")
	}
	for i := 0; i < 2*len(m.f.lines()); i++ {
		if m.f.focus == fl && !m.f.editing {
			return m
		}
		m = send(m, "j")
	}
	return m
}

// selects a field and opens it for editing
func editField(m model, fl field) model {
	return send(toField(m, fl), "enter")
}

// commits the open edit, walks to the buttons and saves
func saveFormKeys(m model) model {
	if m.f.editing {
		m = send(m, "esc")
	}
	return send(toField(m, fButtons), "enter")
}

func withItems(t *testing.T, names ...string) model {
	c := &config{}
	for _, n := range names {
		c.Items = append(c.Items, item{ID: newID(), Name: n, Seconds: 60, Source: srcStatic, SourceConfig: n + " text"})
	}
	c.save()
	return newModel()
}

func TestFirstRunToCycler(t *testing.T) {
	setup(t)
	m := newModel()
	if m.scr != scrFirstRun {
		t.Fatalf("want first run, got %d", m.scr)
	}
	m = send(m, "C")
	if m.scr != scrConfig {
		t.Fatalf("want config")
	}
	m = send(m, "esc")
	if m.scr != scrFirstRun {
		t.Fatalf("empty config esc should return to first run")
	}

	m = send(m, "c", "a")
	m = typeText(m, "PHB")
	m = send(m, "tab")
	m = typeText(m, "1")
	m = send(m, "tab")
	m = typeText(m, "30")
	m = send(m, "esc")
	m = toField(m, fSrcType)
	m = send(m, "right", "right", "right")
	m = editField(m, fSrc)
	m = typeText(m, "hello")
	m = saveFormKeys(m)
	if m.scr != scrConfig || len(m.c.items()) != 1 {
		t.Fatalf("save failed: scr %d items %d", m.scr, len(m.c.items()))
	}
	it := m.c.items()[0]
	if it.Name != "PHB" || it.Seconds != 90 || it.Source != srcStatic || it.SourceConfig != "hello" {
		t.Fatalf("bad item %+v", it)
	}
	if m.s.Current != it.ID || m.s.Remaining != 90 {
		t.Fatalf("first item should become current: %+v", m.s)
	}
	m = send(m, "esc")
	if m.scr != scrCycler {
		t.Fatalf("want cycler")
	}

	// persisted
	m2 := newModel()
	if len(m2.c.items()) != 1 || m2.scr != scrCycler {
		t.Fatalf("not persisted")
	}
}

func TestTimerRunsAndAdvances(t *testing.T) {
	setup(t)
	m := withItems(t, "A", "B")
	m = send(m, " ")
	if m.s.Timer != timerGoing {
		t.Fatal("space should start")
	}
	m = runClock(m, 30)
	if m.s.Remaining != 30 {
		t.Fatalf("remaining %d", m.s.Remaining)
	}
	m = send(m, " ")
	m = runClock(m, 10)
	if m.s.Timer != timerPaused || m.s.Remaining != 30 {
		t.Fatalf("pause should freeze: %+v", m.s)
	}
	m = send(m, " ")
	m = runClock(m, 40)
	if m.s.Timer != timerDone {
		t.Fatalf("want done, got %s", m.s.Timer)
	}
	if !strings.Contains(m.View(), "Next: B: B text") {
		t.Fatal("done view should show next item")
	}
	m = send(m, " ")
	if m.s.Current != m.c.items()[1].ID || m.s.Timer != timerGoing || len(m.s.Log) != 1 {
		t.Fatalf("advance failed: %+v", m.s)
	}
	if !m.s.doneThisCycle(m.c.items()[0].ID) {
		t.Fatal("A should be checked this cycle")
	}

	// enter on done advances without a prompt, wrapping the cycle
	m = runClock(m, 61)
	m = send(m, "enter")
	if m.prompt != nil || m.s.Current != m.c.items()[0].ID || len(m.s.CycleDone) != 0 {
		t.Fatalf("wrap failed: %+v", m.s)
	}
	if !m.s.Log[1].Last || m.s.Log[0].Last {
		t.Fatal("last-of-cycle flags wrong")
	}
}

func TestSleepPauses(t *testing.T) {
	setup(t)
	m := withItems(t, "A")
	m = send(m, " ")
	m = runClock(m, 5)
	next, _ := m.Update(tickMsg(m.lastTick.Add(10 * time.Minute)))
	m = next.(model)
	if m.s.Timer != timerPaused || m.s.Remaining != 55 {
		t.Fatalf("sleep should pause without burning time: %+v", m.s)
	}
}

func TestCompleteKey(t *testing.T) {
	setup(t)
	m := withItems(t, "A", "B")

	m = send(m, "c", "y")
	if len(m.s.Log) != 1 || m.s.Log[0].Skipped {
		t.Fatalf("c should complete like enter: %+v", m.s.Log)
	}
	m = send(m, "C")
	if m.scr != scrConfig {
		t.Fatal("C should open config")
	}
}

func TestPrompts(t *testing.T) {
	setup(t)
	m := withItems(t, "A", "B", "C")

	m = send(m, "enter", "n")
	if len(m.s.Log) != 0 || m.prompt != nil {
		t.Fatal("n should cancel")
	}
	m = send(m, "enter", "y")
	if len(m.s.Log) != 1 || m.s.Log[0].Skipped {
		t.Fatal("complete early failed")
	}
	m = send(m, "s", "y")
	if len(m.s.Log) != 2 || !m.s.Log[1].Skipped {
		t.Fatal("skip failed")
	}
	if !strings.Contains(m.renderCounter(60), "◦") {
		t.Fatal("skip should be hollow in counter")
	}

	m = send(m, "F", "y")
	if m.scr != scrFinish {
		t.Fatal("want finish")
	}
	v := m.View()
	if !strings.Contains(v, "Wednesday, October 21") || !strings.Contains(v, "Finished 1 item (1 skipped)") {
		t.Fatalf("finish view wrong:\n%s", v)
	}
	m = send(m, "x")
	if m.scr != scrCycler || len(m.s.Log) != 0 || m.s.Current != m.c.items()[0].ID {
		t.Fatal("finish should reset")
	}
}

func TestPreviousDayResetsSilently(t *testing.T) {
	setClock := setup(t)
	m := withItems(t, "A", "B")
	m = send(m, "enter", "y")
	m.s.save()

	// yesterday's work is not recapped at startup
	setClock(testNow.Add(24 * time.Hour))
	m = newModel()
	if m.scr != scrCycler || len(m.s.Log) != 0 || m.s.Date != "2026-10-22" {
		t.Fatalf("should reset into today: %+v", m.s)
	}

	setClock(testNow.Add(48 * time.Hour))
	m = newModel()
	if m.scr != scrCycler {
		t.Fatal("empty previous day should not show finish")
	}
}

func TestMidnightRollsOver(t *testing.T) {
	setClock := setup(t)
	m := withItems(t, "A")
	m = send(m, "enter", "y")

	setClock(time.Date(2026, 10, 21, 23, 59, 0, 0, time.Local))
	m = newModel()
	if m.scr != scrCycler || len(m.s.Log) != 1 {
		t.Fatalf("23:59 is still the same day: %+v", m.s)
	}

	setClock(time.Date(2026, 10, 22, 0, 1, 0, 0, time.Local))
	m = newModel()
	if m.scr != scrCycler {
		t.Fatal("past midnight should land on today, not a recap")
	}
	if len(m.s.Log) != 0 {
		t.Fatalf("new day should start empty: %+v", m.s)
	}
}

func TestFormGating(t *testing.T) {
	setup(t)
	m := withItems(t, "A")
	m = send(m, "C", "e")
	m = editField(m, fTimer)
	m = send(m, "backspace")
	m = typeText(m, "999")
	if v := m.f.val(fTimer, 0); v != "99" {
		t.Fatalf("minutes gate: %q", v)
	}
	m = send(m, "tab", "backspace", "backspace")
	m = typeText(m, "7x5")
	if v := m.f.val(fTimer, 1); v != "7" {
		t.Fatalf("seconds gate: %q", v)
	}

	// esc commits the edit rather than reverting it, so cancelling takes a
	// second esc from the selected line
	m = send(m, "esc")
	if m.f.editing {
		t.Fatal("esc should leave edit mode")
	}
	m = send(m, "esc")
	if m.prompt == nil || m.prompt.kind != confirmDiscard || !m.f.cancelSel {
		t.Fatal("dirty esc should prompt discard")
	}
	m = send(m, "n")
	if m.scr != scrForm {
		t.Fatal("n should stay in form")
	}
	m = send(m, "enter", "y")
	if m.scr != scrConfig || m.c.items()[0].Seconds != 60 {
		t.Fatal("discard should leave item unchanged")
	}

	m = send(m, "e", "esc")
	if m.scr != scrConfig {
		t.Fatal("clean esc should exit immediately")
	}

	m = send(m, "e")
	m = editField(m, fName)
	for range 5 {
		m = send(m, "backspace")
	}
	m = saveFormKeys(m)
	if m.f == nil || m.f.err != "Name is required" {
		t.Fatal("empty name should be refused")
	}
}

func TestConfigEdits(t *testing.T) {
	setup(t)
	m := withItems(t, "A", "B", "C")
	a, b, c := m.c.items()[0].ID, m.c.items()[1].ID, m.c.items()[2].ID

	// timer keeps running inside config
	m = send(m, " ", "C")
	m = runClock(m, 10)
	if m.s.Remaining != 50 {
		t.Fatalf("clock should run under config: %d", m.s.Remaining)
	}

	m = send(m, "J")
	if m.c.items()[1].ID != a || m.sel != 1 {
		t.Fatal("J should move item down")
	}
	m = send(m, "esc")
	if m.s.Current != a || m.s.Remaining != 50 {
		t.Fatal("reorder should keep current by id")
	}

	// editing the started current item keeps remaining under a new denominator
	m = send(m, "C", "e")
	m = editField(m, fTimer)
	m = send(m, "backspace")
	m = typeText(m, "2")
	m = saveFormKeys(m)
	if m.c.byID(a).Seconds != 120 || m.s.Remaining != 50 {
		t.Fatalf("duration edit: %+v", m.s)
	}

	// B was moved above A without running, so it is the next open item
	m = send(m, "d", "y")
	if len(m.c.items()) != 2 || m.s.Current != b || m.s.Timer != timerIdle {
		t.Fatalf("deleting current should hand off to next open: %+v", m.s)
	}
	_ = c
}

func TestLayoutFits(t *testing.T) {
	setup(t)
	sizes := [][2]int{{34, 12}, {50, 16}, {80, 24}, {140, 45}}
	m := withItems(t, "Photobucket", "Joojeh", "Secondary tasks with a long name")
	m.c.items()[0].SourceConfig = strings.Repeat("a very long source value ", 20)
	m.c.items()[1].TimesPerDay = 3
	m.c.items()[2].ActiveDays = []int{int(time.Wednesday), int(time.Friday)}
	m.refreshSources()

	screens := map[string]model{}
	screens["cycler"] = m
	screens["paused"] = send(m, " ", " ")
	screens["prompt"] = send(m, "F")
	screens["config"] = send(m, "C")
	screens["delete"] = send(m, "C", "d")
	screens["form"] = send(m, "C", "e")
	screens["formdays"] = toField(send(m, "C", "e"), fDays)
	screens["emptyday"] = withSched(t, item{Name: "A", ActiveDays: []int{}})
	screens["finish"] = send(m, "enter", "y", "F", "y")
	fr := m
	fr.scr = scrFirstRun
	screens["firstrun"] = fr

	// a mode name at its full length, to prove the label never pushes a row
	// past the panel
	named := withModes(t, []string{"Photobucket", "Joojeh"}, []string{"Deep work item"})
	named.c.Modes[1].Name = strings.Repeat("W", maxNameLen)
	named = send(named, "M")
	screens["modecycler"] = named
	screens["modeconfig"] = send(named, "C")
	screens["modeform"] = send(named, "C", "N")
	// its own config, because every copy of a model shares the one pointer and
	// a second `?` would toggle the first one back off
	helped := withModes(t, []string{"Photobucket", "Joojeh"}, []string{"Deep work item"})
	helped.c.Modes[1].Name = strings.Repeat("W", maxNameLen)
	helped.c.HelpFull = true
	helped = send(helped, "M")
	screens["modecyclerhelp"] = helped
	screens["modeconfighelp"] = send(helped, "C")

	bare := withModes(t, []string{"Photobucket"}, nil)
	bare.c.Modes[1].Name = strings.Repeat("W", maxNameLen)
	screens["modeemptyday"] = send(bare, "M")

	for name, s := range screens {
		for _, sz := range sizes {
			s.w, s.h = sz[0], sz[1]
			if s.f != nil {
				s.f.resize(s.w)
			}
			v := s.View()
			lines := strings.Split(v, "\n")
			if len(lines) != sz[1] {
				t.Errorf("%s %v: %d lines", name, sz, len(lines))
			}
			for i, l := range lines {
				if lipgloss.Width(l) > sz[0] {
					t.Errorf("%s %v: line %d is %d wide", name, sz, i, lipgloss.Width(l))
				}
			}
		}
	}
}

func TestReorderKeepsProgress(t *testing.T) {
	setup(t)
	m := withItems(t, "A", "B", "C")
	a, b, c := m.c.items()[0].ID, m.c.items()[1].ID, m.c.items()[2].ID

	// A done, then moved last: still done, C runs next, C closes the cycle
	m = send(m, "enter", "y", "C", "k", "J", "J", "esc")
	if !m.s.doneThisCycle(a) || m.s.Current != b {
		t.Fatalf("progress lost: %+v", m.s)
	}
	m = send(m, "enter", "y")
	if m.s.Current != c {
		t.Fatal("C should run after B")
	}
	m = send(m, "enter", "y")
	if !m.s.Log[2].Last || len(m.s.CycleDone) != 0 {
		t.Fatal("C should close the cycle")
	}

}

func TestReorderOpenAboveCurrent(t *testing.T) {
	setup(t)
	m := withItems(t, "A", "B", "C")
	b, c := m.c.items()[1].ID, m.c.items()[2].ID

	m = send(m, "enter", "y", "C", "j", "K", "esc")
	if m.c.items()[1].ID != c || m.s.Current != b {
		t.Fatalf("setup: %+v", m.s)
	}
	m = send(m, "enter", "y")
	if m.s.Current != c {
		t.Fatal("C moved above B should still run this cycle")
	}
	m = send(m, "enter", "y")
	if !m.s.Log[2].Last {
		t.Fatal("C should close the cycle")
	}
}

func TestSourcesMsg(t *testing.T) {
	setup(t)
	m := withItems(t, "A")
	id := m.c.items()[0].ID
	stale := m.sourcesCmd()
	m.c.items()[0].SourceConfig = "fresh"
	fresh := m.sourcesCmd()

	next, _ := m.Update(fresh())
	m = next.(model)
	next, _ = m.Update(stale())
	m = next.(model)
	if m.src[id].text != "fresh" || m.srcPending != 0 {
		t.Fatalf("stale read applied: %+v pending %d", m.src[id], m.srcPending)
	}
}

func TestLoadConfigRepairsIDs(t *testing.T) {
	setup(t)
	writeJSON(configPath(), &config{Items: []item{
		{Name: "A", Seconds: 60, Source: srcStatic},
		{ID: "x", Name: "B", Seconds: 60, Source: srcStatic},
		{ID: "x", Name: "C", Seconds: 60, Source: srcStatic},
	}})
	c1 := loadConfig()
	c2 := loadConfig()
	ids := map[string]bool{}
	for i, it := range c1.items() {
		if it.ID == "" || ids[it.ID] || c2.items()[i].ID != it.ID {
			t.Fatalf("ids not repaired and persisted: %+v / %+v", c1.items(), c2.items())
		}
		ids[it.ID] = true
	}
}

// items with explicit scheduling; blank fields get workable defaults
func withSched(t *testing.T, items ...item) model {
	c := &config{}
	for _, it := range items {
		it.ID = newID()
		it.Seconds = 60
		it.Source = srcStatic
		it.SourceConfig = it.Name + " text"
		if it.ActiveDays == nil {
			it.ActiveDays = allDays()
		}
		c.Items = append(c.Items, it)
	}
	c.save()
	return newModel()
}

func TestLegacyConfigGetsEveryDay(t *testing.T) {
	setup(t)
	writeJSON(configPath(), &config{Items: []item{
		{ID: "a", Name: "A", Seconds: 60, Source: srcStatic},
	}})
	if got := loadConfig().items()[0].daysLabel(); got != "Every day" {
		t.Fatalf("missing days should mean every day, got %q", got)
	}
	// the repair is written back, so the next load sees it explicitly
	if got := loadConfig().items()[0].ActiveDays; len(got) != 7 {
		t.Fatalf("repair not persisted: %v", got)
	}

	writeJSON(configPath(), &config{Items: []item{
		{ID: "a", Name: "A", Seconds: 60, Source: srcStatic, ActiveDays: []int{}},
	}})
	if got := loadConfig().items()[0].daysLabel(); got != "Never" {
		t.Fatalf("an explicit empty list means never, got %q", got)
	}
}

func TestDaysLabel(t *testing.T) {
	cases := []struct {
		days []int
		want string
	}{
		{allDays(), "Every day"},
		{weekdayDays(), "Weekdays"},
		{[]int{}, "Never"},
		{[]int{int(time.Saturday), int(time.Monday)}, "Mo Sa"},
		{normalizeDays([]int{5, 0, 1, 2, 3}), "Mo Tu We Fr Su"},
	}
	for _, c := range cases {
		if got := (item{ActiveDays: c.days}).daysLabel(); got != c.want {
			t.Errorf("%v: want %q, got %q", c.days, c.want, got)
		}
	}
}

func TestDailyLimitExhausts(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A", TimesPerDay: 1}, item{Name: "B"})
	a, b := m.c.items()[0].ID, m.c.items()[1].ID

	m = send(m, "enter", "y")
	if m.s.Current != b {
		t.Fatal("B should run after A")
	}
	m = send(m, "enter", "y")
	if m.s.Current != b {
		t.Fatalf("A is used up, so B starts the new cycle: %+v", m.s)
	}
	if m.s.eligible(*m.c.byID(a)) {
		t.Fatal("A should be out for the day")
	}
	if cs, _ := m.crumbs(); len(cs) != 1 {
		t.Fatalf("exhausted A should leave the trail: %v", cs)
	}

	// raising the limit puts it straight back in the cycle
	m.c.items()[0].TimesPerDay = 2
	if !m.s.eligible(*m.c.byID(a)) {
		t.Fatal("a raised limit should re-admit the item")
	}
}

func TestSkipCountsAgainstLimit(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A", TimesPerDay: 1}, item{Name: "B"})
	a := m.c.items()[0].ID

	m = send(m, "s", "y")
	if m.s.countToday(a) != 1 || m.s.eligible(*m.c.byID(a)) {
		t.Fatalf("a skip should spend a repeat: %+v", m.s)
	}
}

func TestWeekdayGatingUsesLogicalDay(t *testing.T) {
	setClock := setup(t)
	// the day turns over at midnight, so 1:30am Thursday is Thursday
	setClock(time.Date(2026, 10, 22, 1, 30, 0, 0, time.Local))
	m := withSched(t,
		item{Name: "Thu", ActiveDays: []int{int(time.Thursday)}},
		item{Name: "Wed", ActiveDays: []int{int(time.Wednesday)}},
	)
	if it := m.c.byID(m.s.Current); it == nil || it.Name != "Thu" {
		t.Fatalf("want Thursday's item, got %+v", it)
	}

	// and 23:59 the evening before is still Wednesday
	setClock(time.Date(2026, 10, 21, 23, 59, 0, 0, time.Local))
	m = newModel()
	if it := m.c.byID(m.s.Current); it == nil || it.Name != "Wed" {
		t.Fatalf("want Wednesday's item, got %+v", it)
	}
}

func TestNeverItemNeverRuns(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A", ActiveDays: []int{}}, item{Name: "B"})
	b := m.c.items()[1].ID
	if m.s.Current != b {
		t.Fatal("a Never item should not become current")
	}
	m = send(m, "enter", "y")
	if m.s.Current != b {
		t.Fatalf("the cycle should be B alone: %+v", m.s)
	}
	if cs, _ := m.crumbs(); len(cs) != 1 {
		t.Fatalf("Never item should stay off the trail: %v", cs)
	}
}

func TestEmptyDay(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A", ActiveDays: []int{}})
	if m.s.Current != "" || m.scr != scrCycler {
		t.Fatalf("nothing to run should leave no current item: %+v", m.s)
	}
	if !strings.Contains(m.View(), "Enjoy your day off") {
		t.Fatalf("want the empty-day copy:\n%s", m.View())
	}
	// the timer keys are dead, the day keys are not
	m = send(m, " ", "enter", "s", "p")
	if m.s.Timer != timerIdle || m.prompt != nil || len(m.s.Log) != 0 {
		t.Fatalf("timer keys should be inert: %+v", m.s)
	}
	// the helpline here is fixed, so ? has nothing to toggle
	full := m.c.HelpFull
	m = send(m, "?")
	if m.c.HelpFull != full || loadConfig().HelpFull != full {
		t.Fatal("? should not flip the help preference from the empty day")
	}
	m = send(m, "F", "y")
	if m.scr != scrFinish {
		t.Fatal("finish day should still work")
	}
}

func TestLastRunHasNoNext(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A", TimesPerDay: 1})
	m = send(m, " ")
	m = runClock(m, 61)
	if m.s.Timer != timerDone {
		t.Fatalf("want done: %+v", m.s)
	}
	if v := m.View(); !strings.Contains(v, "Last one today") {
		t.Fatalf("an item on its last repeat cannot be its own next:\n%s", v)
	}
	m = send(m, " ")
	if m.s.Current != "" {
		t.Fatalf("that was the day: %+v", m.s)
	}
}

func TestPassReturnsNextCycle(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A", TimesPerDay: 2}, item{Name: "B"})
	a, b := m.c.items()[0].ID, m.c.items()[1].ID

	m = send(m, "p", "y")
	if m.s.Current != b || len(m.s.Log) != 0 || !m.s.passedThisCycle(a) {
		t.Fatalf("pass should step over A silently: %+v", m.s)
	}
	if m.s.countToday(a) != 0 {
		t.Fatal("a pass should not spend a repeat")
	}

	m = send(m, "enter", "y")
	if m.s.Current != a || len(m.s.Passed) != 0 {
		t.Fatalf("A should come back next cycle: %+v", m.s)
	}
	if !m.s.Log[0].Last {
		t.Fatal("B closed the cycle")
	}

	// B has no limit, so it cannot be passed
	m = send(m, "enter", "y")
	if m.s.Current != b {
		t.Fatal("setup: B should be current")
	}
	m = send(m, "p")
	if m.prompt != nil {
		t.Fatal("pass should be inert on an unrationed item")
	}
}

func TestPassOnSoleItemResets(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A", TimesPerDay: 1})
	a := m.c.items()[0].ID
	m = send(m, " ")
	m = runClock(m, 10)

	m = send(m, "p", "y")
	if m.s.Current != a || m.s.Timer != timerIdle || m.s.Remaining != 60 {
		t.Fatalf("passing the only item should reset its timer: %+v", m.s)
	}
	if len(m.s.Log) != 0 || len(m.s.Passed) != 0 {
		t.Fatalf("nothing should be recorded: %+v", m.s)
	}
}

func TestPassClosingCycleMarksLast(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A"}, item{Name: "B", TimesPerDay: 1})
	a := m.c.items()[0].ID

	m = send(m, "enter", "y")
	m = send(m, "p", "y")
	if m.s.Current != a {
		t.Fatalf("the cycle should restart on A: %+v", m.s)
	}
	if len(m.s.Log) != 1 || !m.s.Log[0].Last {
		t.Fatalf("A was the last thing logged in that cycle: %+v", m.s.Log)
	}
}

func TestEditToNeverHandsOff(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A"}, item{Name: "B"})
	b := m.c.items()[1].ID

	// open A, walk to the day cells, switch all seven off, save
	m = send(m, "C", "e")
	m = toField(m, fDays)
	m = send(m, "right", "right")
	for range 7 {
		m = send(m, " ", "right")
	}
	m = saveFormKeys(m)

	if m.scr != scrConfig || m.c.items()[0].daysLabel() != "Never" {
		t.Fatalf("days not saved: %+v", m.c.items()[0])
	}
	if m.s.Current != b {
		t.Fatalf("scheduling the current item out should hand off: %+v", m.s)
	}
}

func TestFormPresetsAndLimit(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A"})
	m = send(m, "C", "e")
	m = editField(m, fTimes)
	m = typeText(m, "0")
	if v := m.f.val(fTimes, 0); v != "0" {
		t.Fatalf("times input: %q", v)
	}
	m = typeText(m, "9x9")
	if v := m.f.val(fTimes, 0); v != "09" {
		t.Fatalf("times should gate to two digits: %q", v)
	}

	m = send(m, "esc")
	m = toField(m, fDays)
	m = send(m, " ")
	if m.f.dayCur != cellEveryDay || !slices.Equal(m.f.days, allDays()) {
		t.Fatalf("every day preset: %v", m.f.days)
	}
	m = send(m, "right", " ")
	if !slices.Equal(m.f.days, weekdayDays()) {
		t.Fatalf("weekdays preset: %v", m.f.days)
	}
	// toggling one weekend day back on leaves a custom set
	m = send(m, "right", "right", "right", "right", "right", "right", " ")
	if lbl := (item{ActiveDays: m.f.days}).daysLabel(); lbl != "Mo Tu We Th Fr Sa" {
		t.Fatalf("custom set: %q", lbl)
	}

	m = saveFormKeys(m)
	if it := m.c.items()[0]; it.TimesPerDay != 9 || it.daysLabel() != "Mo Tu We Th Fr Sa" {
		t.Fatalf("saved item: %+v", it)
	}
	if m.c.items()[0].limitLabel() != "9" {
		t.Fatal("limit label")
	}
}

func TestZeroLimitSavesAsNoLimit(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A", TimesPerDay: 3})
	m = send(m, "C", "e")
	m = editField(m, fTimes)
	m = send(m, "backspace")
	m = typeText(m, "0")
	m = saveFormKeys(m)
	if it := m.c.items()[0]; it.TimesPerDay != 0 || it.limitLabel() != "no limit" {
		t.Fatalf("0 should clear the limit: %+v", it)
	}
}

func TestZeroLimitIsNotAnEdit(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A"})
	m = send(m, "C", "e")
	m = editField(m, fTimes)
	m = typeText(m, "0")
	if m.f.dirty() {
		t.Fatal("0 on an unlimited item is not a change")
	}
	m = send(m, "esc", "esc")
	if m.scr != scrConfig {
		t.Fatal("esc should exit without a discard prompt")
	}

	// and it blanks back to the gray placeholder on the way out of the field
	m = send(m, "e")
	m = editField(m, fTimes)
	m = typeText(m, "0")
	m = send(m, "tab")
	if v := m.f.val(fTimes, 0); v != "" {
		t.Fatalf("times should blank: %q", v)
	}
	if !strings.Contains(m.View(), "no limit") {
		t.Fatalf("want the no-limit placeholder:\n%s", m.View())
	}
}

func TestHelpTogglesFromNumberFields(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A"})
	m = send(m, "C", "e")
	m = toField(m, fTimes)
	full := m.c.HelpFull
	m = send(m, "?")
	if m.c.HelpFull == full {
		t.Fatal("? should toggle help from the times field")
	}
	if v := m.f.val(fTimes, 0); v != "" {
		t.Fatalf("? should not reach the input: %q", v)
	}
}

func TestUnreadableDaysFallBackToEveryDay(t *testing.T) {
	setup(t)
	writeJSON(configPath(), &config{Items: []item{
		{ID: "a", Name: "A", Seconds: 60, Source: srcStatic, ActiveDays: []int{7, 99}},
	}})
	if got := loadConfig().items()[0].daysLabel(); got != "Every day" {
		t.Fatalf("a day list nothing survives should not silently mean never, got %q", got)
	}
}

func TestStartLoopDefersItem(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A"}, item{Name: "B"}, item{Name: "C"}, item{Name: "D", StartLoop: 1})

	want := []string{"A", "B", "C", "A", "B", "C", "D", "A"}
	var got []string
	for range want {
		got = append(got, m.c.byID(m.s.Current).Name)
		m = send(m, "enter", "y")
	}
	if !slices.Equal(got, want) {
		t.Fatalf("order: %v", got)
	}
	if m.s.Cycle != 2 {
		t.Fatalf("two closed cycles: %d", m.s.Cycle)
	}
}

func TestStartLoopHiddenUntilItsCycle(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A"}, item{Name: "D", StartLoop: 1})

	cs, _ := m.crumbs()
	if len(cs) != 1 || !strings.Contains(cs[0].text, "A") {
		t.Fatalf("D should be out of the first cycle's trail: %v", cs)
	}
	m = send(m, "enter", "y")
	if cs, _ = m.crumbs(); len(cs) != 2 {
		t.Fatalf("D should join the trail in loop 1: %v", cs)
	}
}

// an item whose repeats run out mid-day hands the cycle on to one that only
// opens in the next loop, rather than ending the day
func TestStartLoopOpensAfterLimitExhausts(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A", TimesPerDay: 1}, item{Name: "D", StartLoop: 1})
	d := m.c.items()[1].ID

	m = runClock(send(m, " "), 60)
	if m.s.Timer != timerDone {
		t.Fatalf("timer should finish: %+v", m.s)
	}
	if up := m.s.upcoming(m.c); up < 0 || m.c.items()[up].ID != d {
		t.Fatalf("D is next, in the cycle it opens in: %d", up)
	}
	m = send(m, "enter")
	if m.s.Current != d || m.s.Cycle != 1 {
		t.Fatalf("A is used up, so loop 1 starts on D: %+v", m.s)
	}
}

func TestRaisingStartLoopHandsOff(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A"}, item{Name: "B"})
	b := m.c.items()[1].ID

	m = send(m, "C", "e")
	m = editField(m, fStartLoop)
	m = typeText(m, "1")
	m = saveFormKeys(m)
	m = send(m, "esc")
	if m.c.items()[0].StartLoop != 1 {
		t.Fatalf("start loop should save: %+v", m.c.items()[0])
	}
	if m.s.Current != b {
		t.Fatalf("an item deferred past this loop should hand off: %+v", m.s)
	}
}

func TestZeroStartLoopIsNotAnEdit(t *testing.T) {
	setup(t)
	m := withSched(t, item{Name: "A"})
	m = send(m, "C", "e")
	m = editField(m, fStartLoop)
	m = typeText(m, "0")
	if m.f.dirty() {
		t.Fatal("a typed 0 matches the default")
	}
	m = saveFormKeys(m)
	if m.c.items()[0].StartLoop != 0 {
		t.Fatalf("0 should stay 0: %+v", m.c.items()[0])
	}
}

func TestLoadConfigClampsStartLoop(t *testing.T) {
	setup(t)
	c := &config{Items: []item{
		{ID: newID(), Name: "A", Seconds: 60, Source: srcStatic, StartLoop: -3, ActiveDays: allDays()},
		{ID: newID(), Name: "B", Seconds: 60, Source: srcStatic, StartLoop: 500, ActiveDays: allDays()},
	}}
	c.save()
	got := loadConfig()
	if got.items()[0].StartLoop != 0 || got.items()[1].StartLoop != maxStartLoop {
		t.Fatalf("start loop should clamp: %+v", got.items())
	}
}

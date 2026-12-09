package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// DEFAULT holds def; a second mode named "Deep Work" holds extra. saved and
// reloaded, so every item comes back normalized the way the app sees it.
func withModes(t *testing.T, def, extra []string) model {
	t.Helper()
	c := &config{Modes: []mode{
		{ID: defaultModeID, Name: defaultModeName},
		{ID: newID(), Name: "Deep Work"},
	}}
	for _, n := range def {
		c.Modes[0].Items = append(c.Modes[0].Items, modeItem(n))
	}
	for _, n := range extra {
		c.Modes[1].Items = append(c.Modes[1].Items, modeItem(n))
	}
	c.save()
	return newModel()
}

func modeItem(name string) item {
	return item{ID: newID(), Name: name, Seconds: 60, Source: srcStatic, SourceConfig: name + " text"}
}

// types a whole new-item form and saves it
func addItemKeys(m model, name string) model {
	m = typeText(m, name)
	m = send(m, "tab")
	m = typeText(m, "1")
	m = send(m, "esc")
	return saveFormKeys(m)
}

// renames the mode form's name field, which opens prefilled
func renameKeys(m model, old, name string) model {
	m = editField(m, fName)
	for range old {
		m = send(m, "backspace")
	}
	m = typeText(m, name)
	return saveFormKeys(m)
}

func TestLegacyItemsMigrateToDefaultMode(t *testing.T) {
	setup(t)
	c := &config{}
	c.Items = append(c.Items, item{ID: "keep", Name: "A", Seconds: 60, Source: srcStatic})
	c.save()

	got := loadConfig()
	if len(got.Modes) != 1 || got.Modes[0].ID != defaultModeID || got.Modes[0].Name != defaultModeName {
		t.Fatalf("DEFAULT not created: %+v", got.Modes)
	}
	if len(got.items()) != 1 || got.items()[0].ID != "keep" {
		t.Fatalf("items not migrated: %+v", got.items())
	}
	if got.Items != nil || got.ActiveMode != defaultModeID {
		t.Fatalf("legacy list or live mode wrong: %+v / %q", got.Items, got.ActiveMode)
	}

	// the repair rewrites the file, so the legacy key is gone from disk too
	raw, err := os.ReadFile(configPath())
	if err != nil {
		t.Fatal(err)
	}
	var shape struct {
		Items []item `json:"items"`
		Modes []mode `json:"modes"`
	}
	if json.Unmarshal(raw, &shape) != nil {
		t.Fatalf("unreadable config: %s", raw)
	}
	if shape.Items != nil || len(shape.Modes) != 1 || len(shape.Modes[0].Items) != 1 {
		t.Fatalf("saved in the wrong shape: %s", raw)
	}
}

func TestUnknownLiveModeFallsBack(t *testing.T) {
	setup(t)
	c := &config{ActiveMode: "ghost", Modes: []mode{{ID: defaultModeID, Name: defaultModeName}}}
	c.save()
	if got := loadConfig(); got.ActiveMode != defaultModeID {
		t.Fatalf("an unknown live mode should fall back: %q", got.ActiveMode)
	}
}

func TestBlankModeNameIsRepaired(t *testing.T) {
	setup(t)
	c := &config{Modes: []mode{
		{ID: defaultModeID, Name: defaultModeName},
		{ID: "", Name: "   "},
	}}
	c.save()
	got := loadConfig()
	if len(got.Modes) != 2 || got.Modes[1].ID == "" || got.Modes[1].Name != "Mode 1" {
		t.Fatalf("blank mode not repaired: %+v", got.Modes)
	}
}

func TestModeSwitchWhenIdleDoesNotPrompt(t *testing.T) {
	setup(t)
	m := withModes(t, []string{"A", "B"}, []string{"X"})
	if m.c.activeIndex() != 0 {
		t.Fatalf("should start on DEFAULT")
	}
	m = send(m, "M")
	if m.prompt != nil {
		t.Fatalf("an idle switch should not prompt")
	}
	if m.c.activeIndex() != 1 || len(m.c.items()) != 1 || m.c.items()[0].Name != "X" {
		t.Fatalf("should be live on Deep Work: %+v", m.c.items())
	}
	if m.s.Current != m.c.items()[0].ID || m.s.Timer != timerIdle {
		t.Fatalf("should land on the new mode's first item: %+v", m.s)
	}
	m = send(m, "M")
	if m.c.activeIndex() != 0 {
		t.Fatalf("should wrap back to DEFAULT")
	}
}

func TestModeSwitchPromptsWhileRunning(t *testing.T) {
	setup(t)
	m := withModes(t, []string{"A", "B"}, []string{"X"})
	m = send(m, " ")
	m = send(m, "M")
	if m.prompt == nil || m.prompt.kind != confirmModeSwitch {
		t.Fatalf("a running timer should prompt: %+v", m.prompt)
	}
	m = send(m, "n")
	if m.c.activeIndex() != 0 || m.s.Timer != timerGoing {
		t.Fatalf("refusing should change nothing: %+v", m.s)
	}
	m = send(m, "M", "y")
	if m.c.activeIndex() != 1 || m.s.Timer != timerIdle {
		t.Fatalf("accepting should switch and cancel the timer: %+v", m.s)
	}
}

func TestModeSwitchResetsCycleAndMarksLog(t *testing.T) {
	setup(t)
	m := withModes(t, []string{"A", "B"}, []string{"X"})
	first := m.c.items()[0].ID
	m = send(m, "enter", "y")
	if len(m.s.Log) != 1 || len(m.s.CycleDone) != 1 {
		t.Fatalf("expected one logged item: %+v", m.s)
	}

	m = send(m, "M")
	if len(m.s.CycleDone) != 0 || len(m.s.Passed) != 0 || m.s.Cycle != 0 {
		t.Fatalf("cycle position should clear: %+v", m.s)
	}
	if len(m.s.Log) != 2 || !m.s.Log[1].Break {
		t.Fatalf("the switch should mark the log: %+v", m.s.Log)
	}
	if !strings.Contains(m.renderCounter(60), modeBreakGlyph) {
		t.Fatalf("the counter should draw the separator")
	}

	// nothing was done in between, so the trip back stacks no second break
	m = send(m, "M")
	if len(m.s.Log) != 2 {
		t.Fatalf("breaks should not stack: %+v", m.s.Log)
	}
	if m.s.Current != first {
		t.Fatalf("coming back should start the mode over, not resume it")
	}
	if done, skipped := m.s.counts(); done != 1 || skipped != 0 {
		t.Fatalf("a break must not be counted: %d done, %d skipped", done, skipped)
	}
}

func TestModeSwitchResetsTheLoopCounter(t *testing.T) {
	setup(t)
	m := withModes(t, []string{"A"}, []string{"X", "Late"})
	m.c.Modes[1].Items[1].StartLoop = 2
	m.c.save()

	// DEFAULT holds one item, so each completion closes a loop
	m = send(m, "enter", "y", "enter", "y")
	if m.s.Cycle != 2 {
		t.Fatalf("expected two closed loops: %d", m.s.Cycle)
	}

	m = send(m, "M")
	if m.s.Cycle != 0 {
		t.Fatalf("a new mode should start on its first loop: %d", m.s.Cycle)
	}
	if late := m.c.items()[1]; m.s.eligible(late) {
		t.Fatalf("a start loop must not inherit the loops of the mode you left")
	}
	if m.s.Current != m.c.items()[0].ID {
		t.Fatalf("should land on the first open item: %+v", m.s)
	}
}

func TestBreakEntriesAreInvisibleToTallies(t *testing.T) {
	s := &dayState{Date: "2026-10-21", Log: []entry{
		{ItemID: "a", Name: "A"}, {Break: true}, {ItemID: "a", Name: "A", Skipped: true},
	}}
	if done, skipped := s.counts(); done != 1 || skipped != 1 {
		t.Fatalf("a break was counted: %d done, %d skipped", done, skipped)
	}
	if s.countToday("a") != 2 || s.countToday("") != 0 {
		t.Fatalf("countToday wrong: %d / %d", s.countToday("a"), s.countToday(""))
	}

	s2 := &dayState{Date: "2026-10-21", Log: []entry{{ItemID: "a"}, {Break: true}}}
	s2.closeCycle()
	if s2.Log[1].Last {
		t.Fatalf("a break must never take the large dot")
	}
	s2.logModeBreak()
	if len(s2.Log) != 2 {
		t.Fatalf("breaks must not stack")
	}

	s3 := &dayState{Date: "2026-10-21"}
	s3.logModeBreak()
	if len(s3.Log) != 0 {
		t.Fatalf("an empty log takes no break")
	}
}

func TestConfigModeCreateRenameDelete(t *testing.T) {
	setup(t)
	m := send(withItems(t, "A", "B"), "C")

	m = send(m, "E")
	if m.scr != scrConfig {
		t.Fatalf("E must be inert on DEFAULT")
	}
	m = send(m, "D")
	if m.prompt != nil || len(m.c.Modes) != 1 {
		t.Fatalf("D must be inert on DEFAULT")
	}

	m = send(m, "N")
	if m.scr != scrForm || m.f.kind != formMode {
		t.Fatalf("N should open the mode form")
	}
	// the first esc leaves the input, the second abandons the form
	m = send(m, "esc", "esc")
	if m.scr != scrConfig || len(m.c.Modes) != 1 {
		t.Fatalf("esc should abandon the new mode")
	}

	m = saveFormKeys(send(m, "N"))
	if m.scr != scrForm || m.f.err == "" {
		t.Fatalf("an empty name should be refused")
	}
	m = typeText(editField(m, fName), "Deep Work")
	m = saveFormKeys(m)
	if len(m.c.Modes) != 2 || m.c.Modes[1].Name != "Deep Work" {
		t.Fatalf("mode not created: %+v", m.c.Modes)
	}
	if m.modeSel != 1 {
		t.Fatalf("the cursor should follow the new mode: %d", m.modeSel)
	}
	if m.c.activeIndex() != 0 {
		t.Fatalf("creating a mode must not change the live one")
	}

	m = renameKeys(send(m, "E"), "Deep Work", "Admin")
	if m.c.Modes[1].Name != "Admin" {
		t.Fatalf("rename failed: %+v", m.c.Modes)
	}

	m = send(m, "D")
	if m.prompt == nil || m.prompt.kind != confirmModeDelete {
		t.Fatalf("D should prompt: %+v", m.prompt)
	}
	m = send(m, "n")
	if len(m.c.Modes) != 2 {
		t.Fatalf("refusing should keep the mode")
	}
	m = send(m, "D", "y")
	if len(m.c.Modes) != 1 || m.modeSel != 0 || m.sel != 0 {
		t.Fatalf("delete failed: %d modes, cursor %d/%d", len(m.c.Modes), m.modeSel, m.sel)
	}
}

// TestLayoutFits only forbids overflow, so it passes just as happily when a
// keymap silently collapses to `? help`. this asserts the mode keys are really
// drawn at a normal terminal size, and so fails loudly if a later entry pushes
// the wrap past maxHelpLines.
func TestModeKeysReachTheHelpline(t *testing.T) {
	setup(t)
	m := withModes(t, []string{"Photobucket", "Joojeh"}, []string{"Deep work"})
	m.w, m.h = 80, 24
	m.c.HelpFull = true

	if v := m.View(); !strings.Contains(v, "M mode") {
		t.Fatalf("the cycler keymap should carry the mode key:\n%s", v)
	}
	v := send(m, "C").View()
	for _, want := range []string{"M mode", "N new mode", "E rename", "D del mode"} {
		if !strings.Contains(v, want) {
			t.Fatalf("the config keymap should carry %q:\n%s", want, v)
		}
	}
}

func TestDeletePromptShowsOnAnEmptyMode(t *testing.T) {
	setup(t)
	m := withModes(t, []string{"A"}, nil)
	m.w, m.h = 80, 24
	m = send(m, "C", "M")
	if len(m.selItems()) != 0 {
		t.Fatalf("the cursor should be on the empty mode")
	}
	m = send(m, "D")
	if m.prompt == nil {
		t.Fatalf("D should prompt on an empty mode")
	}
	if v := m.View(); !strings.Contains(v, "Delete mode?") {
		t.Fatalf("the prompt must reach the screen, not just the model:\n%s", v)
	}
	m = send(m, "y")
	if len(m.c.Modes) != 1 {
		t.Fatalf("the empty mode should be gone: %+v", m.c.Modes)
	}
}

func TestConfigModeCursorIsIndependentOfLiveMode(t *testing.T) {
	setup(t)
	m := withModes(t, []string{"A", "B"}, []string{"X"})
	live := m.s.Current

	m = send(m, "C")
	if m.modeSel != 0 {
		t.Fatalf("config should open on the live mode")
	}
	m = send(m, "M")
	if m.modeSel != 1 || m.c.activeIndex() != 0 {
		t.Fatalf("config M must move only the cursor: cursor %d, live %d", m.modeSel, m.c.activeIndex())
	}
	if len(m.selItems()) != 1 || m.selItems()[0].Name != "X" {
		t.Fatalf("the list should show the cursor's items: %+v", m.selItems())
	}

	m = addItemKeys(send(m, "a"), "Y")
	if len(m.c.modeItems(1)) != 2 || len(m.c.modeItems(0)) != 2 {
		t.Fatalf("the item should land only in the cursor's mode: %d / %d",
			len(m.c.modeItems(0)), len(m.c.modeItems(1)))
	}
	if m.s.Current != live {
		t.Fatalf("a parked edit must not disturb the running cycle")
	}

	m = send(m, "d", "y")
	if len(m.c.modeItems(1)) != 1 || m.s.Current != live {
		t.Fatalf("a parked delete must not disturb the running cycle")
	}

	m = send(m, "esc")
	if m.c.activeIndex() != 0 || m.s.Current != live {
		t.Fatalf("leaving config must not change the live mode")
	}
}

func TestDeleteLiveModeFallsBackToDefault(t *testing.T) {
	setup(t)
	m := withModes(t, []string{"A", "B"}, []string{"X"})
	m = send(m, "M")
	if m.c.activeIndex() != 1 {
		t.Fatalf("should be live on Deep Work")
	}
	m = send(m, "C")
	if m.modeSel != 1 {
		t.Fatalf("config should open on the live mode")
	}
	m = send(m, "D", "y")
	if len(m.c.Modes) != 1 || m.c.ActiveMode != defaultModeID {
		t.Fatalf("the session should fall back to DEFAULT: %+v", m.c.Modes)
	}
	if m.modeSel != 0 || m.sel != 0 {
		t.Fatalf("the cursor should land on DEFAULT")
	}
	if m.s.Current != m.c.items()[0].ID || m.s.Timer != timerIdle {
		t.Fatalf("DEFAULT should be at its start state: %+v", m.s)
	}
}

func TestModeLabelOnlyShowsOffDefault(t *testing.T) {
	setup(t)
	m := withModes(t, []string{"A"}, []string{"X"})
	m.w, m.h = 80, 24
	if strings.Contains(m.View(), "Deep Work") {
		t.Fatalf("DEFAULT must show no label")
	}
	m = send(m, "M")
	if !strings.Contains(m.View(), "Deep Work") {
		t.Fatalf("the live mode should show on the cycler view")
	}

	v := send(m, "C").View()
	if !strings.Contains(v, defaultModeName) || !strings.Contains(v, "Deep Work") {
		t.Fatalf("the config strip should list every mode:\n%s", v)
	}
}

func TestEmptyModeShowsEmptyDay(t *testing.T) {
	setup(t)
	m := withModes(t, []string{"A"}, nil)
	m.w, m.h = 80, 24
	m = send(m, "M")
	if m.s.Current != "" {
		t.Fatalf("an empty mode has nothing to run: %q", m.s.Current)
	}
	v := m.View()
	if !strings.Contains(v, "Enjoy your day off") || !strings.Contains(v, "Deep Work") {
		t.Fatalf("the empty day should still name the live mode:\n%s", v)
	}
	// an empty live mode is a day off, not a fresh install
	m = send(m, "C", "esc")
	if m.scr != scrCycler {
		t.Fatalf("an empty mode must not land on first run: scr %d", m.scr)
	}

	m = send(m, "M")
	if m.c.activeIndex() != 0 || m.s.Current != m.c.items()[0].ID {
		t.Fatalf("should switch back out of an empty mode: %+v", m.s)
	}
}

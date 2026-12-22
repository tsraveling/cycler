package main

import (
	"fmt"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// @region app:model -- ROOT MODEL, CLOCK + SCREEN ROUTING

type screen int

const (
	scrFirstRun screen = iota
	scrCycler
	scrConfig
	scrForm
	scrFinish
	scrTasks
)

const (
	tickEvery = 200 * time.Millisecond
	// a gap this long between ticks means the machine slept
	sleepGap  = 5 * time.Second
	saveEvery = 10 * time.Second
	pollEvery = 3 * time.Second
	// how long a write error stays on screen
	flashFor = 3 * time.Second
)

type tickMsg time.Time

func tickCmd() tea.Cmd {
	return tea.Tick(tickEvery, func(t time.Time) tea.Msg { return tickMsg(t) })
}

type finishInfo struct {
	date          time.Time
	done, skipped int
}

type model struct {
	scr screen
	c   *config
	s   *dayState
	src map[string]sourceResult

	w, h   int
	prompt *confirm

	// the item awaiting a `t` confirmation, the open task screen, and a
	// transient write error
	tp *taskPending
	ts *taskScreen
	fl *flashNote

	lastTick time.Time
	lastSave time.Time
	lastPoll time.Time
	carry    float64
	// paused-state blink phase, flipped every tick
	blink bool

	// newest source read issued, and reads still running
	srcGen     int
	srcPending int
	srcIssued  time.Time

	// config list selections, one per tab
	sel      int
	selBlock int
	// the mode the config screen edits. independent of the live mode: moving
	// it changes what you are configuring, never what the day is running.
	modeSel int
	// where a new item lands in the list; len(Items) appends
	insertAt int
	tab      configTab

	// the open extend control
	ext *extendState

	// what the phase watcher last saw
	mark phaseMark

	f *form

	fin finishInfo

	quitting bool
}

func newModel() model {
	now := nowFn()
	today := logicalDate(now)
	m := model{c: loadConfig(), w: 80, h: 24, lastTick: now, lastSave: now, lastPoll: now}

	s := loadState()
	// a stale day is reset silently: startup lands on today's work, not on a
	// recap of yesterday
	if s == nil || s.Date != today {
		s = freshState(today, m.c)
	}
	s.reconcile(m.c)
	m.s = s
	m.s.save()
	m.refreshSources()
	m.rebase()

	m.scr = m.homeScreen()
	return m
}

func finishFor(s *dayState) finishInfo {
	d, err := time.ParseInLocation(dateLayout, s.Date, time.Local)
	if err != nil {
		d = nowFn()
	}
	done, skipped := s.counts()
	return finishInfo{date: d, done: done, skipped: skipped}
}

// where to land when no other screen claims the session. first run means
// nothing is configured anywhere, not merely that the live mode is empty: an
// empty mode is a day off, which the cycler itself says better.
func (m model) homeScreen() screen {
	if len(m.c.Blocks) > 0 {
		return scrCycler
	}
	for _, md := range m.c.Modes {
		if len(md.Items) > 0 {
			return scrCycler
		}
	}
	return scrFirstRun
}

func (m model) Init() tea.Cmd { return tickCmd() }

type sourcesMsg struct {
	gen     int
	results map[string]sourceResult
	// the open form's preview and the input it was read for
	preview *sourceResult
	from    previewKey
}

// a read still running after this long no longer holds back the poll, up to
// maxSrcPending stuck reads
const (
	srcStaleAfter = 10 * time.Second
	maxSrcPending = 3
)

func readSources(items []item, blocks []block) map[string]sourceResult {
	out := make(map[string]sourceResult, len(items)+len(blocks))
	for _, it := range items {
		out[it.ID] = readSource(it.Source, it.SourceConfig)
	}
	for _, b := range blocks {
		if b.Type != blkCycler {
			out[b.ID] = readSource(b.Source, b.SourceConfig)
		}
	}
	return out
}

// the items whose sources are worth reading: the live mode's, plus the ones
// on screen while config is open. a parked mode costs no file reads.
func (m model) liveItems() []item {
	items := m.c.items()
	if (m.scr == scrConfig || m.scr == scrForm) && !m.editingLive() {
		items = append(slices.Clone(items), m.selItems()...)
	}
	return items
}

// reads every source inline; only for startup
func (m *model) refreshSources() {
	m.src = readSources(m.liveItems(), m.c.Blocks)
}

// reads every source off the update loop. only the newest read is applied.
func (m *model) sourcesCmd() tea.Cmd {
	m.srcGen++
	m.srcPending++
	m.srcIssued = nowFn()
	gen := m.srcGen
	items := slices.Clone(m.liveItems())
	blocks := slices.Clone(m.c.Blocks)
	var key *previewKey
	if m.f != nil && m.f.kind != formMode {
		k := m.f.key()
		key = &k
	}
	return func() tea.Msg {
		msg := sourcesMsg{gen: gen, results: readSources(items, blocks)}
		if key != nil {
			r := readSource(key.typ, key.cfg)
			msg.preview, msg.from = &r, *key
		}
		return msg
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		if m.f != nil {
			m.f.resize(m.w)
		}
		return m, nil

	case tickMsg:
		cmd := m.tick(time.Time(msg))
		return m, tea.Batch(tickCmd(), cmd)

	case sourcesMsg:
		m.srcPending = max(0, m.srcPending-1)
		if msg.gen != m.srcGen {
			return m, nil
		}
		m.src = msg.results
		m.dropStaleTaskConfirm()
		if m.f != nil && msg.preview != nil && m.f.key() == msg.from {
			m.f.preview = *msg.preview
		}
		return m, nil

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m.quit()
		}
		switch m.scr {
		case scrFirstRun:
			return m.updateFirstRun(msg)
		case scrCycler:
			return m.updateMain(msg)
		case scrConfig:
			return m.updateConfig(msg)
		case scrForm:
			return m.updateForm(msg)
		case scrTasks:
			return m.updateTasks(msg)
		case scrFinish:
			m.scr = m.homeScreen()
			return m, nil
		}
	}

	if m.f != nil {
		return m, m.f.passThrough(msg)
	}
	return m, nil
}

// advances the clock by real elapsed time, under every screen
func (m *model) tick(now time.Time) tea.Cmd {
	delta := max(0, now.Sub(m.lastTick))
	m.lastTick = now
	m.blink = !m.blink

	if m.fl != nil && now.Sub(m.fl.at) >= flashFor {
		m.fl = nil
	}

	// a sleep leaves every clock-driven conclusion stale: the timer freezes,
	// and the phase watcher starts over rather than announcing a boundary
	// crossed hours ago
	slept := delta > sleepGap
	if slept {
		m.rebase()
	}

	if m.s.Timer == timerGoing {
		if slept {
			m.s.Timer = timerPaused
			m.carry = 0
			m.s.save()
		} else {
			m.carry += delta.Seconds()
			whole := int(m.carry)
			m.carry -= float64(whole)
			m.s.Remaining -= whole
			if m.s.Remaining <= 0 {
				m.s.Remaining = 0
				m.s.Timer = timerDone
				if it := m.c.byID(m.s.Current); it != nil {
					notifyFn(it.Name)
				}
				m.s.save()
			} else if now.Sub(m.lastSave) >= saveEvery {
				m.lastSave = now
				m.s.save()
			}
		}
	}

	if now.Sub(m.lastPoll) >= pollEvery {
		m.lastPoll = now
		m.checkRollover(now)
		// only while the day is on screen: an edit in progress must not trip
		// the overrun watch against the window it is halfway through changing
		if m.scr == scrCycler {
			m.checkBlocks()
			m.dropStaleTaskConfirm()
		}
		m.checkPhase()
		stale := now.Sub(m.srcIssued) > srcStaleAfter && m.srcPending < maxSrcPending
		if m.srcPending == 0 || stale {
			return m.sourcesCmd()
		}
	}
	return nil
}

// a new logical day arriving mid-session silently resets into it, but never
// under an open prompt. a running timer no longer holds it off: the day now turns at
// midnight, so holding off would leave s.Date on yesterday while every block
// decision resolves against today's wall clock.
func (m *model) checkRollover(now time.Time) {
	if m.scr != scrCycler || m.prompt != nil {
		return
	}
	today := logicalDate(now)
	if m.s.Date == today {
		return
	}
	m.s = freshState(today, m.c)
	m.carry = 0
	m.ext = nil
	m.tp = nil
	m.s.save()
	m.rebase()
}

// a running timer freezes on the way out, so its remaining time is kept
func (m model) quit() (tea.Model, tea.Cmd) {
	if m.s.Timer == timerGoing {
		m.s.Timer = timerPaused
	}
	m.s.save()
	m.quitting = true
	return m, tea.Quit
}

func (m *model) toggleHelp() {
	m.c.HelpFull = !m.c.HelpFull
	m.c.save()
}

// @region app:screens -- FIRST RUN + FINISH

func (m model) updateFirstRun(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		return m.quit()
	case "c", "C":
		cmd := m.openConfig()
		return m, cmd
	}
	return m, nil
}

func (m model) View() string {
	if m.quitting {
		return ""
	}
	if tooSmall(m.w, m.h) {
		return tooSmallView(m.w, m.h)
	}
	switch m.scr {
	case scrFirstRun:
		return m.firstRunView()
	case scrConfig:
		return m.configView()
	case scrForm:
		return m.formView()
	case scrFinish:
		return m.finishView()
	case scrTasks:
		return m.taskScreenView()
	}
	return m.mainView()
}

// the main screen is the cycler until blocks give the day a shape
func (m model) mainView() string {
	if m.blocksOff() {
		return m.cyclerView()
	}
	ph, b, idx := m.phase()
	switch ph {
	case phaseNoBlocks:
		return m.freeTimeView(0, 0, false)
	case phaseSleep:
		return m.sleepView(b)
	case phaseGap:
		return m.freeTimeView(m.gapStart(idx), b.start, true)
	case phaseDone:
		return m.dayDoneView()
	}
	if b.Type == blkCycler {
		return m.cyclerView()
	}
	return m.standardBlockView(b)
}

// when the free time before block idx began: the end of the last block that ran
func (m model) gapStart(idx int) int {
	bs := m.s.dayBlocks(m.c)
	at := 0
	for i := 0; i < idx && i < len(bs); i++ {
		if !bs[i].cancelled {
			at = max(at, bs[i].end)
		}
	}
	return at
}

func (m model) firstRunView() string {
	cw := contentWidth(m.w)
	var body []string
	for _, l := range wrapText("Press C to set up your Cycler.", cw) {
		body = append(body, center(textStyle.Render(l), cw))
	}
	return centeredPanel(body, fixedHelp(firstRunHelp, cw), m.w, m.h, gray)
}

func (m model) finishView() string {
	cw := contentWidth(m.w)
	noun := "items"
	if m.fin.done == 1 {
		noun = "item"
	}
	line := fmt.Sprintf("Finished %d %s", m.fin.done, noun)
	if m.fin.skipped > 0 {
		line += fmt.Sprintf(" (%d skipped)", m.fin.skipped)
	}
	body := []string{
		center(boldStyle.Render(truncWidth(m.fin.date.Format("Monday, January 2"), cw)), cw),
		center(textStyle.Render(truncWidth(line, cw)), cw),
	}
	return centeredPanel(body, fixedHelp(finishHelp, cw), m.w, m.h, gray)
}

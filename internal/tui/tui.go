package tui

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/thatDelta/hayha-ffcs/internal/captcha"
	. "github.com/thatDelta/hayha-ffcs/internal/vtop"
)

// The TUI is a guided wizard: after login it asks "What do you want to
// do?", and each choice walks through a few steps — pick, tick, confirm (y),
// watch. Keys everywhere: ↑↓ move, enter choose, space tick, esc back,
// y/n on the one confirm. No capital-letter or multi-level shortcuts.

type step int

const (
	stLogin step = iota
	stHome
	stCats     // seat flow: pick a category
	stCourses  // seat flow: pick a course
	stMine     // change flow: pick one of your courses
	stSections // tick sections (both flows)
	stPreview  // simulated: your timetable with this section instead (nothing sent)
	stConfirm  // one y/n before anything is sent
	stLive     // sniper running / finished
	stResetPick
	stResetRun
	stOverview // my courses + timetable
	stSettings
	stLog
)

// what the sections screen is for
const (
	modeAdd     = "add"     // a course you don't hold: register when a seat opens
	modeModify  = "modify"  // a course you hold: switch in place (no drop)
	modeReseat  = "reseat"  // a course you hold that the portal won't Modify: drop → take or put back
	modeCredits = "credits" // sections read by a quick-peek (category credits complete)
)

type secRow struct {
	Sec      Section
	You      bool     // your current section
	Clash    string   // held course it clashes with (that a snipe would NOT replace)
	Swap     string   // held course a snipe would replace (display: "BCSE309L + lab")
	SwapCode string   // its course code (what the sniper gives up)
	Lab      *Section // lab chosen in the preview (nil = the same teacher's, picked when registering)
}

type model struct {
	step   step
	back   []step // esc goes to the previous step
	cfg    Config
	client *Client
	logs   *LogBuf
	demo   bool
	width  int
	height int
	spin   spinner.Model
	busy   string
	note   string // one-line message under the current screen

	// login
	inputs     []textinput.Model
	focus      int
	captchaSrc string
	preview    string
	solved     captcha.Result
	loginErr   string
	autoTried  bool
	remember   bool

	// shared list cursor (reset when a screen opens)
	cur    int
	filter textinput.Model

	courses    []Course
	coursesErr string

	// seat flow
	cats   []Category
	cat    Category
	list   []ListedCourse
	course Course // course whose sections are shown
	held   bool

	// sections
	mode    string
	page    *CoursePage
	mod     *ModifyPage
	rows    []secRow
	ticked  map[int]bool
	secErr  string
	readAt  time.Time // sections read during a brief drop (reseat/peek)
	ask     string    // pending y/n question on the sections screen
	askKind string    // "peek-own", "peek-cat"
	donor   Course    // credits flow: held course dropped for a peek / swap
	prevRow int       // row shown in the preview
	labCur  int       // lab highlighted in the preview

	// sniper
	sniper   *Squad
	targets  []SnipeTarget
	live     map[string]string // status line per target
	liveKeys []string
	liveLog  []string
	liveDone bool
	liveOK   bool
	liveMsg  string
	started  time.Time

	// reset
	resetSel   map[string]bool
	resetList  []Course
	steps      []OpStep
	opCh       chan OpStep
	opErr      error
	opRunning  bool
	resetStart time.Time
	resetEnd   time.Time

	// a one-shot job (peek, swap now) finished: its steps
	jobSteps []OpStep

	keepAliveStop chan struct{}
}

func newInput(ph string, width, limit int) textinput.Model {
	t := textinput.New()
	t.Placeholder = ph
	t.Width = width
	t.CharLimit = limit
	return t
}

func initialModel(cfg Config, client *Client, logs *LogBuf, demo bool) model {
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = accentStyle
	un := newInput("VTOP nick name", 30, 30)
	un.SetValue(cfg.Username)
	pw := newInput("password", 30, 64)
	pw.EchoMode = textinput.EchoPassword
	pw.EchoCharacter = '•'
	pw.SetValue(cfg.Password)
	cp := newInput("6 letters", 10, 6)
	f := newInput("type to search", 30, 40)
	m := model{step: stLogin, cfg: cfg, client: client, logs: logs, demo: demo, spin: sp, filter: f,
		remember: cfg.Username != "" && cfg.Password != "" && SavedPassword(),
		inputs:   []textinput.Model{un, pw, cp}, live: map[string]string{}}
	switch {
	case cfg.Username == "":
		m.focus = 0
	case cfg.Password == "":
		m.focus = 1
	default:
		m.focus = 2
	}
	m.inputs[m.focus].Focus()
	if demo {
		m.step = stHome
		m.courses = demoCourses()
		m.cats = BuiltinCategories()
	} else {
		m.busy = "loading captcha…"
	}
	return m
}

func (m model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.spin.Tick, tick()}
	if !m.demo {
		cmds = append(cmds, loadCaptchaCmd(m.client, false))
	}
	return tea.Batch(cmds...)
}

type tickMsg time.Time

func tick() tea.Cmd {
	return tea.Tick(200*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// go moves to a step, remembering where esc should return.
func (m *model) goTo(s step) {
	if m.step != s {
		m.back = append(m.back, m.step)
	}
	m.step, m.cur, m.note = s, 0, ""
	m.filter.SetValue("")
}

func (m *model) goBack() {
	if len(m.back) == 0 {
		m.step = stHome
	} else {
		m.step = m.back[len(m.back)-1]
		m.back = m.back[:len(m.back)-1]
	}
	m.cur, m.note, m.ask = 0, "", ""
	m.filter.SetValue("")
}

func (m *model) home() {
	m.step, m.back, m.cur, m.note, m.ask = stHome, nil, 0, "", ""
	m.filter.SetValue("")
}

// ---------- home menu ----------

type menuItem struct{ key, title, desc string }

func (m model) menu() []menuItem {
	var items []menuItem
	if m.sniper != nil && (m.sniper.Running() || !m.liveDone) {
		items = append(items, menuItem{"live", "Sniper is running — watch it", fmt.Sprintf("%d target(s), started %s ago", len(m.targets), time.Since(m.started).Round(time.Second))})
	}
	items = append(items,
		menuItem{"seat", "Get a seat in a course", "pick a course and sections; registers the moment a seat opens (replaces a same-slot course if needed)"},
		menuItem{"change", "Change the section of a course I have", "another slot or teacher for one of your courses; switches the moment a seat opens"},
		menuItem{"reset", "Reset attendance", "drop and re-add your courses in the same class, one at a time"},
		menuItem{"mine", "My courses and timetable", "everything you're registered in, with the weekly grid"},
		menuItem{"settings", "Settings", fmt.Sprintf("check every %.1fs · drops %s · saved login", float64(m.cfg.PollMs)/1000, onOff(m.cfg.AllowDrop))},
		menuItem{"quit", "Quit", ""},
	)
	return items
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func (m model) chooseHome() (tea.Model, tea.Cmd) {
	items := m.menu()
	if m.cur >= len(items) {
		return m, nil
	}
	switch items[m.cur].key {
	case "live":
		m.goTo(stLive)
	case "seat":
		m.goTo(stCats)
		if len(m.cats) == 0 {
			m.busy = "reading categories…"
			return m, catsCmd(m.client, m.demo)
		}
	case "change":
		m.goTo(stMine)
		return m, m.refreshCourses()
	case "reset":
		m.resetSel = map[string]bool{}
		m.goTo(stResetPick)
		return m, m.refreshCourses()
	case "mine":
		m.goTo(stOverview)
		return m, m.refreshCourses()
	case "settings":
		m.goTo(stSettings)
	case "quit":
		m.stopAll()
		return m, tea.Quit
	}
	return m, nil
}

func (m *model) stopAll() {
	if m.sniper != nil {
		m.sniper.Stop()
	}
	if m.keepAliveStop != nil {
		close(m.keepAliveStop)
		m.keepAliveStop = nil
	}
}

func (m model) refreshCourses() tea.Cmd {
	if m.demo {
		return nil
	}
	return coursesCmd(m.client)
}

// ---------- update ----------

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tickMsg:
		return m, tick()
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd

	case captchaMsg:
		m.busy = ""
		if msg.err != nil {
			m.loginErr = "network: " + msg.err.Error()
			return m, nil
		}
		m.captchaSrc, m.preview, m.solved = msg.src, captcha.Preview(msg.src), msg.solved
		m.inputs[2].SetValue("")
		if m.cfg.AutoCaptcha && msg.solved.Text != "" && msg.solved.Confidence >= captcha.SubmitThreshold {
			m.inputs[2].SetValue(msg.solved.Text)
		}
		if m.cfg.AutoCaptcha && !m.autoTried && m.inputs[0].Value() != "" && m.inputs[1].Value() != "" {
			m.autoTried = true
			m.busy = "logging in (solving the captcha)…"
			return m, autoLoginCmd(m.client, m.inputs[0].Value(), m.inputs[1].Value())
		}
		return m, nil

	case loginMsg:
		m.busy = ""
		if msg.err != nil {
			m.loginErr = msg.err.Error()
			m.logs.Printf("login: %v", msg.err)
			if errors.Is(msg.err, ErrBadCredentials) {
				m.setFocus(1)
			} else {
				m.setFocus(2)
			}
			if src := m.client.CaptchaSrc(); src != "" && src != m.captchaSrc {
				res, _ := captcha.Solve(src)
				return m.Update(captchaMsg{src: src, solved: res})
			}
			m.busy = "loading captcha…"
			return m, loadCaptchaCmd(m.client, false)
		}
		m.loginErr = ""
		if m.remember && !m.demo {
			if err := RememberLogin(m.inputs[0].Value(), m.inputs[1].Value()); err != nil {
				m.logs.Printf("save login: %v", err)
			}
		}
		m.home()
		m.keepAliveStop = make(chan struct{})
		go m.client.KeepAlive(time.Duration(m.cfg.KeepAliveSec)*time.Second, m.keepAliveStop)
		m.busy = "loading your courses…"
		return m, tea.Batch(coursesCmd(m.client), catsCmd(m.client, false))

	case coursesMsg:
		m.busy = ""
		if msg.err != nil {
			m.coursesErr = msg.err.Error()
			m.logs.Printf("courses: %v", msg.err)
		} else {
			m.coursesErr, m.courses = "", msg.courses
		}
		return m, nil

	case catsMsg:
		if m.busy == "reading categories…" {
			m.busy = ""
		}
		m.cats = msg.cats
		return m, nil

	case listMsg:
		m.busy = ""
		m.list = msg.list
		if msg.err != nil {
			m.note = errStyle.Render("✗ " + msg.err.Error())
		}
		return m, nil

	case secMsg:
		m.busy = ""
		return m.onSections(msg), nil

	case jobMsg:
		return m.onJob(msg)

	case labsMsg:
		m.busy = ""
		if msg.err != nil {
			m.note = warnStyle.Render("couldn't read its labs: " + msg.err.Error())
			return m, nil
		}
		if m.page != nil {
			if m.page.LabsBy == nil {
				m.page.LabsBy = map[string][]Section{}
			}
			m.page.LabsBy[BareClassID(msg.theory)] = msg.labs
		}
		return m, nil

	case opStepMsg:
		m.steps = append(m.steps, OpStep(msg))
		m.logs.Printf("reset %s: %s %s", msg.Step, msg.Status, msg.Detail)
		return m, waitOp(m.opCh)

	case opDoneMsg:
		m.opRunning = false
		m.resetEnd = time.Now()
		m.opErr = msg.err
		return m, m.refreshCourses()

	case sniperMsg:
		return m.onSniper(SniperEvent(msg))

	case tea.KeyMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m *model) setFocus(i int) {
	m.focus = i
	for j := range m.inputs {
		if j == i {
			m.inputs[j].Focus()
		} else {
			m.inputs[j].Blur()
		}
	}
}

func (m model) onSniper(ev SniperEvent) (tea.Model, tea.Cmd) {
	if ev.Level == "status" {
		if _, ok := m.live[ev.Key]; !ok {
			m.liveKeys = append(m.liveKeys, ev.Key)
		}
		m.live[ev.Key] = ev.Msg
	} else {
		m.liveLog = append(m.liveLog, formatEvent(ev))
		if len(m.liveLog) > 200 {
			m.liveLog = m.liveLog[len(m.liveLog)-200:]
		}
		m.logs.Printf("sniper: %s", ev.Msg)
	}
	var cmds []tea.Cmd
	if ev.Done && ev.Success {
		m.liveOK, m.liveMsg = true, ev.Msg
		cmds = append(cmds, m.refreshCourses())
	}
	if m.sniper != nil && (m.sniper.Running() || len(m.sniper.Events) > 0) {
		cmds = append(cmds, waitSniper(m.sniper.Events))
	} else {
		m.liveDone = true
		if !m.liveOK && m.liveMsg == "" {
			m.liveMsg = ev.Msg
		}
	}
	return m, tea.Batch(cmds...)
}

// ---------- keys ----------

func (m model) key(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := k.String()
	if key == "ctrl+c" {
		if m.opRunning {
			return m, nil // never interrupt a drop/re-add
		}
		m.stopAll()
		return m, tea.Quit
	}
	if m.opRunning || (m.busy != "" && m.step != stLogin) {
		return m, nil // a request is in flight; keys wait
	}
	switch m.step {
	case stLogin:
		return m.keyLogin(k)
	case stHome:
		switch key {
		case "up", "k":
			m.cur = max(0, m.cur-1)
		case "down", "j":
			m.cur = min(len(m.menu())-1, m.cur+1)
		case "enter", " ":
			return m.chooseHome()
		case "q":
			m.stopAll()
			return m, tea.Quit
		}
		return m, nil
	case stCats:
		return m.keyCats(key)
	case stCourses:
		return m.keyCourses(k)
	case stMine:
		return m.keyMine(key)
	case stSections:
		return m.keySections(key)
	case stPreview:
		return m.keyPreview(key)
	case stConfirm:
		return m.keyConfirm(key)
	case stLive:
		return m.keyLive(key)
	case stResetPick:
		return m.keyResetPick(key)
	case stResetRun:
		if key == "enter" || key == "esc" {
			m.home()
		}
		return m, nil
	case stOverview, stLog:
		if key == "esc" || key == "enter" || key == "q" {
			m.goBack()
		}
		return m, nil
	case stSettings:
		return m.keySettings(key)
	}
	return m, nil
}

func (m model) keyLogin(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "esc":
		return m, tea.Quit
	case "tab", "down":
		m.setFocus((m.focus + 1) % len(m.inputs))
		return m, nil
	case "shift+tab", "up":
		m.setFocus((m.focus + len(m.inputs) - 1) % len(m.inputs))
		return m, nil
	case "ctrl+s":
		m.remember = !m.remember
		return m, nil
	case "ctrl+r":
		m.busy = "new captcha…"
		return m, loadCaptchaCmd(m.client, true)
	case "enter":
		if m.focus < 2 && m.inputs[m.focus+1].Value() == "" {
			m.setFocus(m.focus + 1)
			return m, nil
		}
		u, p, c := m.inputs[0].Value(), m.inputs[1].Value(), m.inputs[2].Value()
		if u == "" || p == "" {
			m.loginErr = "nick name and password are needed"
			return m, nil
		}
		m.loginErr = ""
		if len(c) != 6 {
			m.busy = "logging in (solving the captcha)…"
			return m, autoLoginCmd(m.client, u, p)
		}
		m.busy = "logging in…"
		return m, loginCmd(m.client, u, p, c)
	}
	if m.busy != "" {
		return m, nil
	}
	var cmd tea.Cmd
	m.inputs[m.focus], cmd = m.inputs[m.focus].Update(k)
	if m.focus == 2 {
		m.inputs[2].SetValue(strings.ToUpper(m.inputs[2].Value()))
	}
	return m, cmd
}

func (m model) keyCats(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc":
		m.goBack()
	case "up", "k":
		m.cur = max(0, m.cur-1)
	case "down", "j":
		m.cur = min(len(m.cats)-1, m.cur+1)
	case "enter", " ":
		if m.cur < len(m.cats) {
			m.cat = m.cats[m.cur]
			m.list = nil
			m.goTo(stCourses)
			m.filter.Focus()
			m.busy = "reading " + FirstNonEmpty(m.cat.Label, m.cat.Code) + "…"
			return m, listCmd(m.client, m.cat.Code, m.demo)
		}
	}
	return m, nil
}

func (m model) visibleList() []ListedCourse {
	f := strings.ToUpper(strings.TrimSpace(m.filter.Value()))
	var out []ListedCourse
	for _, l := range m.list {
		if f == "" || strings.Contains(strings.ToUpper(l.Code+" "+l.Title), f) {
			out = append(out, l)
		}
	}
	return out
}

func (m model) heldCourse(code string) *Course {
	for i := range m.courses {
		if m.courses[i].CourseCode == code {
			return &m.courses[i]
		}
	}
	return nil
}

func (m model) keyCourses(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	vis := m.visibleList()
	switch k.String() {
	case "esc":
		m.filter.Blur()
		m.goBack()
		return m, nil
	case "up":
		m.cur = max(0, m.cur-1)
		return m, nil
	case "down":
		m.cur = min(len(vis)-1, m.cur+1)
		return m, nil
	case "enter":
		if m.cur >= len(vis) {
			return m, nil
		}
		l := vis[m.cur]
		m.filter.Blur()
		if h := m.heldCourse(l.Code); h != nil {
			// you have it: this is the change-section flow
			return m.openSections(*h, true)
		}
		return m.openSections(Course{CourseCode: l.Code, CourseTitle: l.Title, CourseType: l.Type, CourseID: l.CourseID, CourseCat: m.cat.Label}, false)
	}
	var cmd tea.Cmd
	before := m.filter.Value()
	m.filter, cmd = m.filter.Update(k)
	if m.filter.Value() != before {
		m.cur = 0
	}
	return m, cmd
}

// mineList: your courses, one line per theory+lab pair (the lab rides along).
func (m model) mineList() []Course {
	return ResetTargets(m.courses, nil)
}

func (m model) keyMine(key string) (tea.Model, tea.Cmd) {
	list := m.mineList()
	switch key {
	case "esc":
		m.goBack()
	case "up", "k":
		m.cur = max(0, m.cur-1)
	case "down", "j":
		m.cur = min(len(list)-1, m.cur+1)
	case "enter", " ":
		if m.cur < len(list) {
			return m.openSections(list[m.cur], true)
		}
	}
	return m, nil
}

func (m model) openSections(c Course, held bool) (tea.Model, tea.Cmd) {
	m.course, m.held = c, held
	m.page, m.mod, m.rows, m.ticked, m.secErr, m.readAt, m.ask = nil, nil, nil, map[int]bool{}, "", time.Time{}, ""
	m.jobSteps = nil
	m.goTo(stSections)
	m.busy = "reading sections of " + c.CourseCode + "…"
	return m, sectionsCmd(m.client, c, held, m.demo)
}

// onSections fills the sections screen from what was read.
func (m model) onSections(msg secMsg) model {
	m.page, m.mod, m.secErr, m.readAt = msg.page, msg.mod, "", msg.readAt
	m.rows, m.ticked, m.cur = nil, map[int]bool{}, 0
	switch {
	case msg.mod != nil:
		m.mode = modeModify
		for _, o := range msg.mod.Options {
			m.rows = append(m.rows, secRow{Sec: Section{ClassID: o.ClassID, Slot: o.Slot, Venue: o.Venue, Faculty: o.Faculty, Seats: o.Seats, SeatsKnown: true, Full: o.Full},
				You: BareClassID(o.ClassID) == BareClassID(msg.mod.OldClassID)})
		}
		m.markClashes()
	case msg.page != nil && m.held:
		m.mode = modeReseat
		m.fillRows(msg.page)
	case msg.page != nil && !msg.readAt.IsZero():
		m.mode = modeCredits
		m.fillRows(msg.page)
	case msg.page != nil:
		m.mode = modeAdd
		m.fillRows(msg.page)
	}
	if msg.err != nil {
		m.secErr = msg.err.Error()
		switch {
		case m.held && msg.mod != nil && !msg.mod.Allowed(), m.held && msg.refused:
			m.mode = modeReseat
			m.secErr = ""
			m.ask = fmt.Sprintf("VTOP won't move %s in place (theory+lab courses must be dropped and re-added). To see its sections, the app drops your class for 1–2 seconds, reads them and their labs, and puts your same class straight back. Then you can preview any section in your timetable before deciding. Read them now?", m.course.CourseCode)
			m.askKind = "peek-own"
		case IsCreditsDone(m.secErr):
			if d, ok := PeekDonor(m.client, m.cat.Code, m.courses); ok {
				m.donor = d
				m.ask = fmt.Sprintf("You've completed this category's credits (you hold %s), so VTOP hides every course here. The app can drop %s for about a second, read %s's sections, and put %s straight back. Read them now?", d.CourseCode, d.CourseCode, m.course.CourseCode, d.CourseCode)
				m.askKind = "peek-cat"
				m.secErr = ""
			} else {
				m.secErr += "\n\nVTOP hides every course in a category whose credits you've completed, and none of your courses here could be dropped to look."
			}
		case errors.Is(msg.err, ErrSectionsHidden):
			m.secErr = "You already have this course; VTOP hides its sections. Use “Change the section of a course I have”."
		}
	}
	sort.SliceStable(m.rows, func(i, j int) bool { return rowLess(m.rows[i], m.rows[j], m.course.Slot) })
	return m
}

func (m *model) fillRows(p *CoursePage) {
	own := ""
	if m.held && len(m.course.ClassIDs) > 0 {
		own = BareClassID(m.course.ClassIDs[0])
	}
	for _, s := range p.Theory {
		r := secRow{Sec: s, You: own != "" && BareClassID(s.ClassID) == own}
		m.rows = append(m.rows, r)
	}
	m.markClashes()
}

// markClashes labels rows that clash with a course you hold: Swap when a
// snipe would replace exactly that one course (and its lab), Clash otherwise.
func (m *model) markClashes() {
	for i := range m.rows {
		r := &m.rows[i]
		r.Clash, r.Swap, r.SwapCode = "", "", ""
		if r.You {
			continue
		}
		var hits []string
		for _, h := range m.courses {
			if h.CourseCode == m.course.CourseCode || CoreqPartner(m.course.CourseCode, []Course{h}) != nil {
				continue
			}
			if SlotsClash(h.Slot, r.Sec.Slot) {
				hits = append(hits, h.CourseCode)
			}
		}
		switch {
		case len(hits) == 0:
		case len(hits) == 1 || (len(hits) == 2 && CoreqPartner(hits[0], []Course{{CourseCode: hits[1]}}) != nil):
			if m.mode == modeAdd {
				r.Swap, r.SwapCode = pairName(hits[0], m.courses), hits[0]
			} else {
				r.Clash = strings.Join(hits, ", ")
			}
		default:
			r.Clash = strings.Join(hits, ", ")
		}
	}
}

// rowLess: your slot first, then free seats, then the rest.
func rowLess(a, b secRow, slot string) bool {
	pa := strings.Join(SplitSlot(a.Sec.Slot), "+") == strings.Join(SplitSlot(slot), "+")
	pb := strings.Join(SplitSlot(b.Sec.Slot), "+") == strings.Join(SplitSlot(slot), "+")
	if pa != pb {
		return pa
	}
	if (a.Sec.Seats > 0) != (b.Sec.Seats > 0) {
		return a.Sec.Seats > 0
	}
	return a.Sec.Slot < b.Sec.Slot
}

func (m model) keySections(key string) (tea.Model, tea.Cmd) {
	if m.ask != "" {
		switch key {
		case "y", "enter":
			ask := m.askKind
			m.ask = ""
			if !m.cfg.AllowDrop {
				m.note = warnStyle.Render("Drops are off in Settings, so the app won't drop anything to look.")
				return m, nil
			}
			switch ask {
			case "peek-own":
				m.busy = "reading sections and their labs (your class is dropped for 1–2 seconds)…"
				var first []string
				for i := range m.ticked {
					first = append(first, BareClassID(m.rows[i].Sec.ClassID))
				}
				if m.cur < len(m.rows) {
					first = append([]string{BareClassID(m.rows[m.cur].Sec.ClassID)}, first...)
				}
				return m, peekOwnCmd(m.client, m.course, m.courses, first)
			case "peek-cat":
				m.busy = "reading sections (" + m.donor.CourseCode + " is dropped for about a second)…"
				return m, peekCatCmd(m.client, m.donor, m.courses, ListedCourse{CourseID: m.course.CourseID, Code: m.course.CourseCode})
			}
		case "n", "esc":
			m.ask = ""
			m.goBack()
		}
		return m, nil
	}
	switch key {
	case "esc":
		m.goBack()
	case "up", "k":
		m.cur = max(0, m.cur-1)
	case "down", "j":
		m.cur = min(len(m.rows)-1, m.cur+1)
	case " ":
		if m.cur < len(m.rows) {
			r := m.rows[m.cur]
			switch {
			case r.You:
				m.note = dimStyle.Render("that's your current section")
			case r.Clash != "":
				m.note = warnStyle.Render("clashes with " + r.Clash + " — can't be taken without giving up more than one course")
			case m.mode == modeCredits && m.page.NeedsLab():
				m.note = warnStyle.Render("theory+lab courses can't be taken from a peek")
			default:
				if m.mode == modeCredits {
					m.ticked = map[int]bool{} // one at a time: it's taken right now
				}
				m.ticked[m.cur] = !m.ticked[m.cur]
				if !m.ticked[m.cur] {
					delete(m.ticked, m.cur)
				}
				m.note = ""
				if m.cur < len(m.rows)-1 {
					m.cur++
				}
			}
		}
	case "enter":
		// preview the highlighted section in your timetable (nothing is sent)
		if m.cur >= len(m.rows) {
			return m, nil
		}
		r := m.rows[m.cur]
		if r.You {
			m.note = dimStyle.Render("that's your current section")
			return m, nil
		}
		m.prevRow, m.labCur = m.cur, 0
		labs := m.page.LabsFor(r.Sec)
		if r.Lab != nil {
			for i, l := range labs {
				if l.Slot == r.Lab.Slot && l.Faculty == r.Lab.Faculty {
					m.labCur = i
				}
			}
		}
		m.goTo(stPreview)
		m.cur = m.prevRow
		if m.mode == modeAdd && m.page != nil && m.page.NeedsLab() && r.Sec.ClassID != "" {
			if _, ok := m.page.LabsBy[BareClassID(r.Sec.ClassID)]; !ok {
				m.busy = "reading its labs…"
				return m, labsCmd(m.client, r.Sec, m.demo)
			}
		}
	case "r":
		if m.mode == modeReseat || m.mode == modeCredits {
			m.ask = "Read the sections again? Same as before: a drop of 1–2 seconds (labs of the highlighted and ticked sections are read first), then your class is put back."
			if m.mode == modeReseat {
				m.askKind = "peek-own"
			} else {
				m.askKind = "peek-cat"
			}
			return m, nil
		}
		return m.openSections(m.course, m.held)
	}
	return m, nil
}

// pickedTargets turns the ticked rows into sniper targets. A course you
// hold that VTOP won't Modify gets ONE target with every choice, so each
// check is a single brief drop.
func (m model) pickedTargets() []SnipeTarget {
	var idx []int
	for i := range m.ticked {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	var out []SnipeTarget
	if m.mode == modeReseat {
		t := SnipeTarget{CourseCode: m.course.CourseCode, CourseID: m.course.CourseID}
		var labels []string
		for _, i := range idx {
			r := m.rows[i]
			ch := SnipeChoice{ClassID: r.Sec.ClassID, Label: rowLabel(r)}
			if r.Lab != nil {
				ch.LabClassID, ch.LabSlot = r.Lab.ClassID, r.Lab.Slot
			}
			t.Choices = append(t.Choices, ch)
			labels = append(labels, r.Sec.Slot)
		}
		t.Label = "any of " + strings.Join(labels, ", ")
		return []SnipeTarget{t}
	}
	for _, i := range idx {
		r := m.rows[i]
		t := SnipeTarget{CourseCode: m.course.CourseCode, CourseID: m.course.CourseID, ClassID: r.Sec.ClassID,
			SlotPref: r.Sec.Slot, FacultyPref: r.Sec.Faculty, SwapOut: r.SwapCode, Label: rowLabel(r)}
		if r.Lab != nil {
			t.LabClassID, t.LabSlotPref = r.Lab.ClassID, r.Lab.Slot
		}
		out = append(out, t)
	}
	return out
}

func rowLabel(r secRow) string {
	s := r.Sec.Slot + " · " + r.Sec.Venue + " · " + r.Sec.Faculty
	if r.Lab != nil {
		s += " + lab " + r.Lab.Slot
	}
	return s
}

// keyPreview: ↑↓ picks the lab, y goes for it (with anything else ticked),
// esc keeps your course as it is. Nothing is sent from here.
func (m model) keyPreview(key string) (tea.Model, tea.Cmd) {
	r := m.rows[m.prevRow]
	labs := m.page.LabsFor(r.Sec)
	switch key {
	case "up", "k":
		m.labCur = max(0, m.labCur-1)
	case "down", "j":
		m.labCur = min(len(labs)-1, m.labCur+1)
	case "esc", "n":
		m.goBack()
		m.cur = m.prevRow
		m.note = dimStyle.Render("nothing changed — you keep your course")
	case "y", "enter":
		if r.Clash != "" {
			m.note = warnStyle.Render("clashes with " + r.Clash + " — can't be taken")
			return m, nil
		}
		if len(labs) > 0 && m.labCur < len(labs) {
			l := labs[m.labCur]
			m.rows[m.prevRow].Lab = &l
		}
		if m.mode == modeCredits {
			if r.Sec.Seats <= 0 {
				m.note = warnStyle.Render("that section had no seat when read — it can only be taken when it has one")
				return m, nil
			}
			m.ticked = map[int]bool{}
		}
		m.ticked[m.prevRow] = true
		m.goBack() // confirm's esc returns to the list, not the preview
		m.goTo(stConfirm)
	}
	return m, nil
}

func (m model) keyConfirm(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "y", "enter":
		if m.mode == modeCredits {
			i := -1
			for k := range m.ticked {
				i = k
			}
			if i < 0 {
				return m, nil
			}
			m.busy = "swapping " + m.donor.CourseCode + " for " + m.course.CourseCode + "…"
			return m, swapNowCmd(m.client, SwapOp{Out: m.donor, Registered: m.courses, Target: m.page, Theory: m.rows[i].Sec, AllowDrop: m.cfg.AllowDrop})
		}
		return m.startSniper(m.pickedTargets())
	case "n", "esc":
		m.goBack()
	}
	return m, nil
}

func (m model) startSniper(targets []SnipeTarget) (tea.Model, tea.Cmd) {
	if len(targets) == 0 {
		return m, nil
	}
	if m.demo {
		m.note = warnStyle.Render("demo mode: nothing is sent")
		return m, nil
	}
	if m.sniper != nil {
		m.sniper.Stop()
	}
	m.targets = targets
	m.live, m.liveKeys, m.liveLog = map[string]string{}, nil, nil
	m.liveDone, m.liveOK, m.liveMsg = false, false, ""
	m.started = time.Now()
	m.sniper = NewSquad(m.client, m.cfg, targets, m.courses)
	m.sniper.Start()
	m.back = []step{stHome}
	m.step, m.cur = stLive, 0
	return m, waitSniper(m.sniper.Events)
}

func (m model) keyLive(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "x":
		if m.sniper != nil && m.sniper.Running() {
			m.sniper.Stop()
			m.note = dimStyle.Render("stopping…")
		}
	case "esc", "enter":
		m.home() // the sniper keeps running in the background
	}
	return m, nil
}

// ---------- reset ----------

func (m model) keyResetPick(key string) (tea.Model, tea.Cmd) {
	list := m.mineList()
	switch key {
	case "esc":
		m.goBack()
	case "up", "k":
		m.cur = max(0, m.cur-1)
	case "down", "j":
		m.cur = min(len(list)-1, m.cur+1)
	case " ":
		if m.cur < len(list) {
			c := list[m.cur].CourseCode
			if m.resetSel[c] {
				delete(m.resetSel, c)
			} else {
				m.resetSel[c] = true
			}
			if m.cur < len(list)-1 {
				m.cur++
			}
		}
	case "a":
		all := len(m.resetSel) == len(list)
		m.resetSel = map[string]bool{}
		if !all {
			for _, c := range list {
				m.resetSel[c.CourseCode] = true
			}
		}
	case "t":
		m.resetSel = map[string]bool{}
		for _, c := range ResetTargets(CoursesOnDay(m.courses, Today()), nil) {
			m.resetSel[c.CourseCode] = true
		}
	case "enter":
		if len(m.resetSel) == 0 {
			m.note = warnStyle.Render("tick at least one course with space (a = all, t = today's classes)")
			return m, nil
		}
		var targets []Course
		for _, c := range list {
			if m.resetSel[c.CourseCode] {
				targets = append(targets, c)
			}
		}
		m.resetList = targets
		m.ask = "reset"
		m.note = ""
	case "y":
		if m.ask == "reset" {
			m.ask = ""
			return m.startReset()
		}
	case "n":
		m.ask = ""
	}
	return m, nil
}

func (m model) startReset() (tea.Model, tea.Cmd) {
	m.steps, m.opErr, m.opRunning = nil, nil, true
	m.resetStart, m.resetEnd = time.Now(), time.Time{}
	m.goTo(stResetRun)
	m.opCh = make(chan OpStep, 64)
	targets, allow, dry := m.resetList, m.cfg.AllowDrop, m.demo
	return m, runOpCmd(m.client, func(c *Client, emit func(OpStep)) error {
		return ResetBatch(c, targets, allow, dry, emit)
	}, m.opCh)
}

// ---------- settings ----------

var pollChoices = []int{500, 1000, 2000, 3000, 5000}

func (m model) settingsItems() []menuItem {
	login := "no saved login"
	if SavedPassword() {
		login = "forget the saved login"
	}
	return []menuItem{
		{"poll", fmt.Sprintf("Check every %.1f s", float64(m.cfg.PollMs)/1000), "how often the sniper looks (±25% random). Slower is gentler on your account; grabbing a seat is never delayed"},
		{"drops", "Drops: " + onOff(m.cfg.AllowDrop), "on: theory+lab resets, swaps and section changes may drop a course for about a second. off: nothing is ever dropped"},
		{"login", strings.ToUpper(login[:1]) + login[1:], "the password is kept in ~/.vtop-sniper.json (readable only by you)"},
		{"log", "View the log", "every request and result this session"},
	}
}

func (m model) keySettings(key string) (tea.Model, tea.Cmd) {
	items := m.settingsItems()
	switch key {
	case "esc":
		m.goBack()
	case "up", "k":
		m.cur = max(0, m.cur-1)
	case "down", "j":
		m.cur = min(len(items)-1, m.cur+1)
	case "enter", " ":
		switch items[m.cur].key {
		case "poll":
			next := pollChoices[0]
			for i, v := range pollChoices {
				if v == m.cfg.PollMs && i+1 < len(pollChoices) {
					next = pollChoices[i+1]
				}
			}
			m.cfg.PollMs = next
			m.saveSettings()
		case "drops":
			m.cfg.DropsOff = !m.cfg.DropsOff
			m.cfg.AllowDrop = !m.cfg.DropsOff
			m.saveSettings()
		case "login":
			if err := ForgetLogin(); err != nil {
				m.note = errStyle.Render("✗ " + err.Error())
			} else {
				m.note = successStyle.Render("✓ saved login removed")
			}
		case "log":
			m.goTo(stLog)
		}
	}
	return m, nil
}

func (m *model) saveSettings() {
	if m.demo {
		return
	}
	cfg, err := LoadConfig()
	if err != nil {
		m.note = errStyle.Render("✗ " + err.Error())
		return
	}
	cfg.PollMs, cfg.DropsOff = m.cfg.PollMs, m.cfg.DropsOff
	if err := SaveConfig(cfg); err != nil {
		m.note = errStyle.Render("✗ " + err.Error())
		return
	}
	m.note = successStyle.Render("✓ saved")
}

// ---------- jobs (peek / swap now) ----------

func (m model) onJob(msg jobMsg) (tea.Model, tea.Cmd) {
	m.busy = ""
	m.jobSteps = msg.steps
	for _, s := range msg.steps {
		m.logs.Printf("%s %s: %s %s", msg.kind, s.Step, s.Status, s.Detail)
	}
	switch msg.kind {
	case "peek-own", "peek-cat":
		if msg.page != nil {
			mm := m.onSections(secMsg{page: msg.page, readAt: time.Now()})
			if msg.kind == "peek-own" {
				mm.mode = modeReseat
			} else {
				mm.mode = modeCredits
			}
			mm.markClashes()
			mm.jobSteps = msg.steps
			if msg.err != "" && msg.err != ErrReseatNoSeat.Error() {
				mm.note = errStyle.Render("✗ " + msg.err + " — check My courses")
			}
			return mm, m.refreshCourses()
		}
		m.note = errStyle.Render("✗ couldn't read the sections: " + FirstNonEmpty(msg.err, "no page") + " — check My courses")
	case "swap":
		if msg.err == "" {
			m.liveOK, m.liveDone = true, true
			m.liveMsg = "✓ " + m.course.CourseCode + " registered; " + m.donor.CourseCode + " given up"
		} else {
			m.liveOK, m.liveDone = false, true
			m.liveMsg = "✗ " + msg.err
		}
		m.liveLog = nil
		for _, s := range msg.steps {
			m.liveLog = append(m.liveLog, fmtStep(s))
		}
		m.sniper, m.targets = nil, nil
		m.back = []step{stHome}
		m.step = stLive
	}
	return m, m.refreshCourses()
}

// pairName: "BCSE309L + lab" for a theory+lab pair (either code), else the code.
func pairName(code string, held []Course) string {
	if p := CoreqPartner(code, held); p != nil {
		th := code
		if strings.HasSuffix(code, "P") {
			th = p.CourseCode
		}
		return th + " + lab"
	}
	return code
}

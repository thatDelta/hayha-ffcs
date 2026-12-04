package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type screen int

const (
	screenLogin screen = iota
	screenHome
	screenTimetable
	screenCourses
	screenReset
	screenSniper
	screenLog
	screenSections
	screenBrowseCats
	screenBrowseList
)

var (
	cPurple = lipgloss.Color("141")
	cCyan   = lipgloss.Color("86")
	cGreen  = lipgloss.Color("114")
	cYellow = lipgloss.Color("221")
	cRed    = lipgloss.Color("203")
	cDim    = lipgloss.Color("244")
	cPink   = lipgloss.Color("212")

	titleStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("98")).Padding(0, 1)
	brandStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("54")).Padding(0, 1)
	headerStyle  = lipgloss.NewStyle().Bold(true).Foreground(cCyan)
	successStyle = lipgloss.NewStyle().Foreground(cGreen)
	warnStyle    = lipgloss.NewStyle().Foreground(cYellow)
	errStyle     = lipgloss.NewStyle().Foreground(cRed).Bold(true)
	dimStyle     = lipgloss.NewStyle().Foreground(cDim)
	accentStyle  = lipgloss.NewStyle().Foreground(cPurple).Bold(true)
	keyStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("231")).Background(lipgloss.Color("60")).Padding(0, 1)
	boxStyle     = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(cPurple).Padding(0, 1)
	frameStyle   = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("60")).Padding(0, 1)
	selStyle     = lipgloss.NewStyle().Background(lipgloss.Color("98")).Foreground(lipgloss.Color("231")).Bold(true)
	occTheory    = lipgloss.NewStyle().Background(lipgloss.Color("29")).Foreground(lipgloss.Color("231"))
	occLab       = lipgloss.NewStyle().Background(lipgloss.Color("136")).Foreground(lipgloss.Color("231"))
	occCart      = lipgloss.NewStyle().Background(cPink).Foreground(lipgloss.Color("16")).Bold(true)
	occClash     = lipgloss.NewStyle().Background(cRed).Foreground(lipgloss.Color("231")).Bold(true)
	lunchStyle   = lipgloss.NewStyle().Foreground(cYellow)
)

// ---------- messages ----------

type captchaMsg struct {
	src    string
	solved CaptchaResult
	err    error
}
type loginMsg struct{ err error }
type coursesMsg struct {
	courses []Course
	err     error
}

// sectionsMsg: a course's choosable sections — via Modify (held) or the
// course page (not held).
type sectionsMsg struct {
	course   Course
	held     bool
	mod      *ModifyPage
	page     *CoursePage
	err      error
	peekedAt time.Time // non-zero: sections from a quick-peek, not live
}
type switchMsg struct {
	res RegisterResult
	err error
}
type opStepMsg OpStep
type opDoneMsg struct{ err error }
type sniperMsg SniperEvent
type tickMsg time.Time

// ---------- model ----------

type model struct {
	screen screen
	cfg    Config
	client *Client
	logs   *logBuf
	demo   bool
	width  int
	height int
	spin   spinner.Model
	busy   string // non-empty = spinner + message
	status string

	// login
	inputs     []textinput.Model
	focus      int
	captchaSrc string
	preview    string
	solved     CaptchaResult
	loginErr   string
	autoTried  bool
	remember   bool // save username+password after a successful login

	// home
	menu int

	// courses
	courses    []Course
	coursesErr string
	cur        int

	// reset
	resetCourse Course
	resetList   []Course // theory-led targets for the batch
	sel         map[string]bool
	resetStart  time.Time
	resetEnd    time.Time
	resetStage  int // 1 review, 2 confirm, 3 running, 4 done
	resetDry    bool
	steps       []OpStep
	opCh        chan OpStep
	opErr       error

	// sniper
	snipeIn    []textinput.Model
	snipeFocus int
	snipeCur   int
	sniper     *Squad
	queue      []SnipeTarget
	snipeLog   []string

	// sections browser
	secCourse  Course
	secHeld    bool
	secMod     *ModifyPage
	secPage    *CoursePage
	secFilter  textinput.Model
	secCur     int
	secConfirm bool
	secErr     string
	secMsg     string
	secAsk     string   // "peek" / "reseat": waiting for Y (held course the portal won't Modify)
	secSteps   []string // last reseat run

	// sections: chosen theory (course page, not held) and its labs
	secBack   screen
	secTheory string
	secSel    *CoursePage
	secLabCur int
	secAction string

	// browse
	cats       []Category
	catCur     int
	list       []ListedCourse
	listCat    Category
	listCur    int
	listFilter textinput.Model
	listErr    string
	listMark   map[string]bool // courses marked for a quick-peek
	peekAsk    string          // confirmation text while waiting for Y
	peekDonor  Course
	peekLines  []string

	// cart (timetable preview only)
	cart      []cartItem
	ttPreview bool

	keepAliveStop chan struct{}
}

var menuItems = []string{"◷  Timetable", "▤  My Courses", "⌕  Browse courses", "⌖  Sniper", "≡  Log", "⏻  Logout"}

func newInput(ph string, width, limit int) textinput.Model {
	t := textinput.New()
	t.Placeholder = ph
	t.Width = width
	t.CharLimit = limit
	return t
}

func initialModel(cfg Config, client *Client, logs *logBuf, demo bool) model {
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = accentStyle

	un := newInput("VTOP nick name", 30, 30)
	un.SetValue(cfg.Username)
	pw := newInput("password", 30, 64)
	pw.EchoMode = textinput.EchoPassword
	pw.EchoCharacter = '•'
	pw.SetValue(cfg.Password)
	cp := newInput("6 chars", 10, 6)

	si := []textinput.Model{
		newInput("course code, e.g. BCSE332L", 30, 15),
		newInput("faculty name contains (optional)", 30, 40),
		newInput("slot, e.g. A2 (optional)", 20, 20),
		newInput("lab slot, e.g. L31 (optional)", 20, 20),
		newInput("held course to give up if it clashes, e.g. BCSE419L (optional)", 30, 15),
	}
	if len(cfg.Targets) > 0 {
		t := cfg.Targets[0]
		si[0].SetValue(t.CourseCode)
		si[1].SetValue(t.FacultyPref)
		si[2].SetValue(t.SlotPref)
		si[3].SetValue(t.LabSlotPref)
		si[4].SetValue(t.SwapOut)
	}
	sf := newInput("slot filter, e.g. F2 (blank = all)", 24, 20)
	lf := newInput("code or title", 30, 40)

	m := model{screen: screenLogin, cfg: cfg, client: client, logs: logs, demo: demo, spin: sp,
		remember: cfg.Username != "" && cfg.Password != "" && savedPassword(),
		inputs:   []textinput.Model{un, pw, cp}, snipeIn: si, secFilter: sf, listFilter: lf}
	if cfg.Username == "" {
		m.focus = 0
	} else if cfg.Password == "" {
		m.focus = 1
	} else {
		m.focus = 2
	}
	m.inputs[m.focus].Focus()
	if demo {
		m.screen = screenHome
		m.courses = demoCourses()
		m.status = warnStyle.Render("DEMO MODE — offline sample data, nothing is sent")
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

func tick() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// ---------- commands ----------

func loadCaptchaCmd(c *Client, refresh bool) tea.Cmd {
	return func() tea.Msg {
		var src string
		var err error
		if refresh {
			src, err = c.RefreshCaptcha()
		} else {
			src, err = c.LoadLoginPage()
		}
		if err != nil {
			return captchaMsg{err: err}
		}
		res, _ := solveCaptchaImage(src)
		return captchaMsg{src: src, solved: res}
	}
}

func loginCmd(c *Client, u, p, cap string) tea.Cmd {
	return func() tea.Msg { return loginMsg{err: c.Login(u, p, cap)} }
}

func autoLoginCmd(c *Client, u, p string) tea.Cmd {
	return func() tea.Msg { return loginMsg{err: c.AutoLogin(u, p, 4)} }
}

func coursesCmd(c *Client) tea.Cmd {
	return func() tea.Msg {
		cs, _, err := c.RegisteredCourses()
		return coursesMsg{courses: cs, err: err}
	}
}

// sectionsCmd loads choosable sections: Modify screen for a held course
// (falls back to explaining why not), course page otherwise.
func sectionsCmd(c *Client, course Course, held bool, demo bool) tea.Cmd {
	return func() tea.Msg {
		if demo {
			return sectionsMsg{course: course, held: held, mod: demoModify(course), err: nil}
		}
		if held {
			mod, err := c.ModifyPage(course)
			if err != nil && mod != nil { // Modify refused: show the last read of its sections, if any
				if r, ok := lastPeek(course.CourseID); ok {
					return sectionsMsg{course: course, held: true, page: r.Page, peekedAt: r.At}
				}
				mod = nil
			}
			return sectionsMsg{course: course, held: true, mod: mod, err: err}
		}
		id := firstNonEmpty(course.CourseID, defaultCourseID(course.CourseCode))
		p, err := c.CoursePage(id)
		if err != nil && isCreditsDone(err.Error()) {
			if r, ok := lastPeek(id); ok {
				return sectionsMsg{course: course, page: r.Page, peekedAt: r.At}
			}
		}
		return sectionsMsg{course: course, page: p, err: err}
	}
}

func switchCmd(c *Client, course Course, mod *ModifyPage, opt ModOption) tea.Cmd {
	return func() tea.Msg {
		res, err := c.UpdateSlot(course, mod, opt, nil)
		return switchMsg{res: res, err: err}
	}
}

func runOpCmd(c *Client, run func(*Client, func(OpStep)) error, ch chan OpStep) tea.Cmd {
	return func() tea.Msg {
		go func() {
			err := run(c, func(s OpStep) { ch <- s })
			ch <- OpStep{Step: "__done__", Detail: errString(err)}
			close(ch)
		}()
		return waitOp(ch)()
	}
}

func waitOp(ch chan OpStep) tea.Cmd {
	return func() tea.Msg {
		s, ok := <-ch
		if !ok {
			return nil
		}
		if s.Step == "__done__" {
			if s.Detail != "" {
				return opDoneMsg{err: errors.New(s.Detail)}
			}
			return opDoneMsg{}
		}
		return opStepMsg(s)
	}
}

func waitSniper(ch chan SniperEvent) tea.Cmd {
	return func() tea.Msg { return sniperMsg(<-ch) }
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// ---------- update ----------

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case tickMsg:
		return m, tick() // re-render live log / sniper state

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
		m.captchaSrc, m.preview, m.solved = msg.src, captchaPreview(msg.src), msg.solved
		m.inputs[2].SetValue("")
		if m.cfg.AutoCaptcha && msg.solved.Text != "" && msg.solved.Confidence >= captchaSubmitThreshold {
			m.inputs[2].SetValue(msg.solved.Text)
		}
		// First load with saved credentials: log straight in.
		if m.cfg.AutoCaptcha && !m.autoTried && m.inputs[0].Value() != "" && m.inputs[1].Value() != "" {
			m.autoTried = true
			m.busy = "auto-login (solving captcha)…"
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
			// the failed attempt left a fresh captcha on this session
			if src := m.client.CaptchaSrc(); src != "" && src != m.captchaSrc {
				res, _ := solveCaptchaImage(src)
				return m.Update(captchaMsg{src: src, solved: res})
			}
			m.busy = "loading captcha…"
			return m, loadCaptchaCmd(m.client, false)
		}
		m.loginErr = ""
		m.screen = screenHome
		if m.remember && !m.demo {
			if err := rememberLogin(m.inputs[0].Value(), m.inputs[1].Value()); err != nil {
				m.logs.Printf("save login: %v", err)
			}
		}
		m.status = successStyle.Render("logged in as " + strings.ToUpper(m.inputs[0].Value()))
		m.keepAliveStop = make(chan struct{})
		go m.client.KeepAlive(time.Duration(m.cfg.KeepAliveSec)*time.Second, m.keepAliveStop)
		m.busy = "loading courses…"
		return m, coursesCmd(m.client)

	case coursesMsg:
		m.busy = ""
		if msg.err != nil {
			m.coursesErr = msg.err.Error()
			m.logs.Printf("courses: %v", msg.err)
		} else {
			m.coursesErr = ""
			m.courses = msg.courses
			if m.cur >= len(m.courses) {
				m.cur = 0
			}
		}
		return m, nil

	case sectionsMsg:
		m.busy = ""
		m.secMod, m.secPage, m.secErr = msg.mod, msg.page, ""
		if !msg.peekedAt.IsZero() {
			// a note, not an error: the sections read are still listed
			if msg.held {
				m.secMsg = warnStyle.Render(fmt.Sprintf("Read at %s while your class was dropped — seats may have changed. p reads again; enter switches (drop → take it or put yours back).", msg.peekedAt.Format("15:04:05")))
			} else {
				m.secMsg = warnStyle.Render(fmt.Sprintf("Read by quick-peek at %s — seats may have changed since. Taking one of these needs the category's credits freed first (drop your course there), so add/swap from here will be refused by the portal.", msg.peekedAt.Format("15:04:05")))
			}
		}
		if msg.err != nil {
			m.secErr = msg.err.Error()
			if errors.Is(msg.err, ErrSectionsHidden) {
				m.secErr = "you already hold this course; the portal hides its sections"
			} else if isCreditsDone(m.secErr) {
				m.secErr += "\n\nThe portal hides sections for every course in a category whose credits you have already completed.\nThat check runs on VIT's server, and no other portal view shows them either (tested). It's the same in the browser.\nTo see or take a course here, drop the course in this category first."
			}
		}
		m.secCur = 0
		return m, nil

	case switchMsg:
		m.busy = ""
		m.secConfirm = false
		switch {
		case msg.err != nil:
			m.secMsg = errStyle.Render("✗ " + msg.err.Error())
		case msg.res.OK:
			m.secMsg = successStyle.Render("✓ switched — verified on View/Modify (" + msg.res.Took.Round(time.Millisecond).String() + ")")
			m.status = m.secMsg
		default:
			m.secMsg = warnStyle.Render("portal didn't switch: " + msg.res.Msg + " — you're still in your original section")
		}
		m.logs.Printf("switch: %s", m.secMsg)
		if !m.demo {
			return m, tea.Batch(coursesCmd(m.client), sectionsCmd(m.client, m.secCourse, true, false))
		}
		return m, nil

	case opStepMsg:
		m.steps = append(m.steps, OpStep(msg))
		m.logs.Printf("op %s: %s %s", msg.Step, msg.Status, msg.Detail)
		return m, waitOp(m.opCh)

	case opDoneMsg:
		m.busy = ""
		m.resetEnd = time.Now()
		m.opErr = msg.err
		m.resetStage = 4
		if !m.demo {
			return m, coursesCmd(m.client)
		}
		return m, nil

	case sniperMsg:
		ev := SniperEvent(msg)
		m.snipeLog = append(m.snipeLog, formatEvent(ev))
		if len(m.snipeLog) > 300 {
			m.snipeLog = m.snipeLog[len(m.snipeLog)-300:]
		}
		m.logs.Printf("sniper: %s", ev.Msg)
		var cmds []tea.Cmd
		if ev.Done && ev.Success {
			m.status = successStyle.Render(ev.Msg)
			cmds = append(cmds, coursesCmd(m.client))
		}
		if m.sniper != nil && (!ev.Done || m.sniper.Running() || len(m.sniper.Events) > 0) {
			cmds = append(cmds, waitSniper(m.sniper.Events))
		}
		return m, tea.Batch(cmds...)

	case catsMsg:
		m.busy = ""
		m.cats = msg.cats
		return m, nil

	case listMsg:
		m.busy = ""
		m.list, m.listErr = msg.list, errString(msg.err)
		return m, nil

	case selectMsg:
		m.busy = ""
		if msg.err != nil {
			m.secMsg = errStyle.Render("✗ " + msg.err.Error())
			return m, nil
		}
		m.secSel, m.secLabCur = msg.page, 0
		return m, nil

	case reseatMsg:
		return m.onReseat(msg)

	case peekMsg:
		m.busy = ""
		m.peekLines = nil
		for _, s := range msg.steps {
			m.peekLines = append(m.peekLines, fmtStep(s))
		}
		if msg.err != "" {
			m.peekLines = append(m.peekLines, errStyle.Render("✗ "+msg.err))
		} else {
			m.peekLines = append(m.peekLines, successStyle.Render("✓ peek done — enter on a marked course shows what was read"))
		}
		m.listMark = nil
		if !m.demo {
			return m, coursesCmd(m.client)
		}
		return m, nil

	case actionMsg:
		m.busy = ""
		var lines []string
		for _, s := range msg.steps {
			lines = append(lines, fmtStep(s))
		}
		if msg.ok {
			lines = append(lines, successStyle.Render("✓ "+msg.msg))
			m.status = successStyle.Render("✓ " + msg.msg)
		} else {
			lines = append(lines, errStyle.Render("✗ "+msg.msg))
		}
		m.secMsg = strings.Join(lines, "\n")
		m.logs.Printf("action: %s", msg.msg)
		if !m.demo {
			return m, coursesCmd(m.client)
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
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

func (m *model) setSnipeFocus(i int) {
	m.snipeFocus = i
	for j := range m.snipeIn {
		if j == i {
			m.snipeIn[j].Focus()
		} else {
			m.snipeIn[j].Blur()
		}
	}
}

func (m model) handleKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := k.String()
	if key == "ctrl+c" {
		if m.sniper != nil {
			m.sniper.Stop()
		}
		return m, tea.Quit
	}
	// Never let a keypress interrupt a running drop/re-add.
	if m.screen == screenReset && m.resetStage == 3 {
		return m, nil
	}
	// D toggles drops anywhere without a text box to type in.
	if key == "D" {
		switch m.screen {
		case screenHome, screenCourses, screenTimetable, screenReset, screenBrowseCats, screenLog:
			return m.toggleDrops()
		case screenSniper:
			if m.sniper == nil || !m.sniper.Running() {
				return m.toggleDrops()
			}
		}
	}

	switch m.screen {
	case screenLogin:
		switch key {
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
		case "ctrl+f":
			m.remember = false
			if err := forgetLogin(); err != nil {
				m.loginErr = "couldn't clear saved login: " + err.Error()
			} else {
				m.loginErr = ""
				m.inputs[1].SetValue("")
				m.status = dimStyle.Render("saved login removed")
			}
			return m, nil
		case "ctrl+r":
			m.busy = "refreshing captcha…"
			return m, loadCaptchaCmd(m.client, true)
		case "ctrl+a":
			if m.inputs[0].Value() == "" || m.inputs[1].Value() == "" {
				m.loginErr = "username and password needed for auto-login"
				return m, nil
			}
			m.busy = "auto-login (solving captcha)…"
			m.loginErr = ""
			return m, autoLoginCmd(m.client, m.inputs[0].Value(), m.inputs[1].Value())
		case "enter":
			if m.focus < 2 {
				m.setFocus(m.focus + 1)
				return m, nil
			}
			u, p, c := m.inputs[0].Value(), m.inputs[1].Value(), m.inputs[2].Value()
			if u == "" || p == "" || len(c) != 6 {
				m.loginErr = "username, password and the 6-char captcha are required"
				return m, nil
			}
			m.busy = "logging in…"
			m.loginErr = ""
			return m, loginCmd(m.client, u, p, c)
		}
		var cmd tea.Cmd
		m.inputs[m.focus], cmd = m.inputs[m.focus].Update(k)
		if m.focus == 2 {
			m.inputs[2].SetValue(strings.ToUpper(m.inputs[2].Value()))
		}
		return m, cmd

	case screenHome:
		switch key {
		case "D":
			return m.toggleDrops()
		case "q", "esc":
			if m.sniper != nil {
				m.sniper.Stop()
			}
			return m, tea.Quit
		case "up", "k":
			if m.menu > 0 {
				m.menu--
			}
		case "down", "j":
			if m.menu < len(menuItems)-1 {
				m.menu++
			}
		case "enter", " ":
			return m.selectMenu()
		}
		return m, nil

	case screenTimetable, screenLog:
		switch key {
		case "q", "esc", "b":
			m.screen = screenHome
		case "p":
			if m.screen == screenTimetable {
				m.ttPreview = !m.ttPreview
			}
		case "x":
			if m.screen == screenTimetable {
				m.cart, m.ttPreview = nil, false
			}
		case "r":
			if !m.demo {
				m.busy = "loading courses…"
				return m, coursesCmd(m.client)
			}
		}
		return m, nil

	case screenCourses:
		switch key {
		case "q", "esc", "b":
			m.screen = screenHome
		case "up", "k":
			if m.cur > 0 {
				m.cur--
			}
		case "down", "j":
			if m.cur < len(m.courses)-1 {
				m.cur++
			}
		case "r":
			if !m.demo {
				m.busy = "loading courses…"
				return m, coursesCmd(m.client)
			}
		case " ":
			if len(m.courses) > 0 {
				m.toggleSel(m.courses[m.cur].CourseCode, !m.sel[m.courses[m.cur].CourseCode])
				if m.cur < len(m.courses)-1 {
					m.cur++
				}
			}
		case "t":
			m.sel = map[string]bool{}
			for _, c := range coursesOnDay(m.courses, today()) {
				m.toggleSel(c.CourseCode, true)
			}
			m.status = accentStyle.Render(fmt.Sprintf("selected %d course(s) with a class today", len(m.sel)))
		case "A":
			if len(m.sel) == len(m.courses) {
				m.sel = map[string]bool{}
			} else {
				for _, c := range m.courses {
					m.toggleSel(c.CourseCode, true)
				}
			}
		case "a":
			if len(m.courses) == 0 {
				return m, nil
			}
			pick := m.sel
			if len(pick) == 0 {
				pick = map[string]bool{m.courses[m.cur].CourseCode: true}
			}
			m.resetList = resetTargets(m.courses, pick)
			if len(m.resetList) == 0 {
				return m, nil
			}
			m.resetCourse = m.resetList[0]
			m.resetStage, m.steps, m.opErr, m.resetDry = 1, nil, nil, false
			m.screen = screenReset
			return m, nil
		case "s", "enter":
			if len(m.courses) == 0 {
				return m, nil
			}
			m.secBack = screenCourses
			return m.openSections(m.courses[m.cur], true)
		}
		return m, nil

	case screenSections:
		if m.secTheory != "" {
			return m.keyPicked(key)
		}
		opts := m.visibleOptions()
		if mm, cmd, ok := m.keyReseat(key, opts); ok {
			return mm, cmd
		}
		if m.secConfirm {
			if key == "Y" && m.secCur < len(opts) && m.secMod != nil {
				m.busy = "switching (in place)…"
				return m, switchCmd(m.client, m.secCourse, m.secMod, opts[m.secCur])
			}
			m.secConfirm = false
			return m, nil
		}
		switch key {
		case "esc":
			m.screen = m.secBack
			if m.screen == 0 {
				m.screen = screenCourses
			}
			return m, nil
		case "up":
			if m.secCur > 0 {
				m.secCur--
			}
			return m, nil
		case "down":
			if m.secCur < len(opts)-1 {
				m.secCur++
			}
			return m, nil
		case "ctrl+r":
			m.busy = "reloading sections…"
			return m, sectionsCmd(m.client, m.secCourse, m.secHeld, m.demo)
		case "enter":
			if m.secPage != nil && m.secCur < len(opts) {
				if opts[m.secCur].Full {
					m.secMsg = warnStyle.Render("full — ctrl+w watches it and grabs it when a seat opens")
					return m, nil
				}
				if th := m.secPage.FindClass(opts[m.secCur].ClassID); th != nil {
					m.secTheory, m.secSel, m.secLabCur, m.secMsg, m.secAction = th.ClassID, nil, 0, "", ""
					if m.secPage.needsLab() && !m.demo {
						m.busy = "loading compatible labs…"
						return m, selectCmd(m.client, *th)
					}
				}
				return m, nil
			}
			if m.secMod != nil && m.secCur < len(opts) && !m.demo {
				if bareClassID(opts[m.secCur].ClassID) == bareClassID(m.secMod.OldClassID) {
					m.secMsg = dimStyle.Render("that's your current section")
				} else if opts[m.secCur].Seats <= 0 {
					m.secMsg = warnStyle.Render("no seat right now — press ctrl+w to watch it")
				} else {
					m.secConfirm = true
				}
			}
			return m, nil
		case "ctrl+w":
			if m.secCur < len(opts) {
				o := opts[m.secCur]
				t := SnipeTarget{CourseCode: m.secCourse.CourseCode, CourseID: m.secCourse.CourseID, SlotPref: o.Slot, ClassID: o.ClassID,
					Label: o.Slot + " · " + o.Venue + " · " + o.Faculty}
				if o.ClassID == "" { // full row listed without a class id: match by slot + faculty
					t.FacultyPref = o.Faculty
				}
				m.queueTarget(t)
				m.secMsg = successStyle.Render(fmt.Sprintf("⌖ added to the sniper list (%d) — Sniper → enter starts them all", len(m.queue)))
			}
			return m, nil
		}
		var cmd tea.Cmd
		before := m.secFilter.Value()
		m.secFilter, cmd = m.secFilter.Update(k)
		if m.secFilter.Value() != before {
			m.secCur = 0
		}
		return m, cmd

	case screenReset:
		switch m.resetStage {
		case 1: // review
			switch key {
			case "esc", "b", "n":
				m.screen = screenCourses
			case "d":
				return m.startReset(true)
			case "enter", "y":
				if m.resetRunnable() > 0 {
					m.resetStage = 2
				}
			case "D":
				return m.toggleDrops()
			}
		case 2: // final confirm: must type uppercase Y
			switch key {
			case "Y":
				return m.startReset(m.demo)
			default:
				m.resetStage = 1
			}
		case 4:
			if key == "esc" || key == "b" || key == "enter" || key == "q" {
				m.screen = screenCourses
			}
		default:
			if key == "esc" {
				m.screen = screenCourses
			}
		}
		return m, nil

	case screenSniper:
		running := m.sniper != nil && m.sniper.Running()
		if running {
			if key == "esc" || key == "x" || key == "ctrl+x" {
				m.sniper.Stop()
			}
			return m, nil
		}
		switch key {
		case "esc", "b":
			m.screen = screenHome
		case "n", "a":
			return m.openBrowse()
		case "up", "k":
			if m.snipeCur > 0 {
				m.snipeCur--
			}
		case "down", "j":
			if m.snipeCur < len(m.queue)-1 {
				m.snipeCur++
			}
		case "d", "delete", "backspace":
			if m.snipeCur < len(m.queue) {
				m.queue = append(m.queue[:m.snipeCur:m.snipeCur], m.queue[m.snipeCur+1:]...)
				if m.snipeCur >= len(m.queue) && m.snipeCur > 0 {
					m.snipeCur--
				}
			}
		case "c":
			m.queue, m.snipeCur = nil, 0
		case "enter", "s", "ctrl+s":
			if len(m.queue) == 0 {
				m.snipeLog = append(m.snipeLog, warnStyle.Render("list is empty — press n, pick a section in Browse and press w"))
				return m, nil
			}
			return m.startSquad(m.queue)
		}
		return m, nil

	case screenBrowseCats:
		return m.keyBrowseCats(key)

	case screenBrowseList:
		return m.keyBrowseList(k)
	}
	return m, nil
}

func (m model) selectMenu() (tea.Model, tea.Cmd) {
	switch m.menu {
	case 0:
		m.screen = screenTimetable
	case 1:
		m.screen = screenCourses
	case 2:
		return m.openBrowse()
	case 3:
		m.screen = screenSniper
		m.setSnipeFocus(m.snipeFocus)
	case 4:
		m.screen = screenLog
	case 5:
		if m.sniper != nil {
			m.sniper.Stop()
		}
		if m.keepAliveStop != nil {
			close(m.keepAliveStop)
			m.keepAliveStop = nil
		}
		if m.demo {
			return m, tea.Quit
		}
		m.client.Logout()
		m.courses = nil
		m.screen = screenLogin
		m.autoTried = true // don't auto-login straight back in
		m.setFocus(2)
		m.busy = "loading captcha…"
		return m, loadCaptchaCmd(m.client, false)
	}
	return m, nil
}

func (m model) resetOp(dry bool) DropOp {
	return DropOp{Held: m.resetCourse, Registered: m.courses, AllowDrop: m.cfg.AllowDrop && !m.demo, DryRun: dry}
}

func (m model) startReset(dry bool) (tea.Model, tea.Cmd) {
	m.resetStage = 3
	m.resetDry = dry
	m.steps = nil
	m.busy = "running"
	m.opCh = make(chan OpStep, 256)
	m.resetStart, m.resetEnd = time.Now(), time.Time{}
	list, allow := m.resetList, m.cfg.AllowDrop && !m.demo
	if m.demo {
		return m, runOpCmd(m.client, m.resetOp(true).Run, m.opCh)
	}
	return m, runOpCmd(m.client, func(c *Client, emit func(OpStep)) error {
		return ResetBatch(c, list, allow, dry, emit)
	}, m.opCh)
}

func (m model) openSections(c Course, held bool) (tea.Model, tea.Cmd) {
	m.screen = screenSections
	m.secCourse, m.secHeld = c, held
	m.secMod, m.secPage, m.secErr, m.secMsg, m.secConfirm, m.secCur = nil, nil, "", "", false, 0
	m.secAsk, m.secSteps = "", nil
	m.secTheory, m.secSel, m.secAction = "", nil, ""
	m.secFilter.SetValue("")
	m.secFilter.Focus()
	m.busy = "loading sections…"
	return m, sectionsCmd(m.client, c, held, m.demo)
}

// visibleOptions: sections after the slot/faculty filter, current slot first.
func (m model) visibleOptions() []ModOption {
	var opts []ModOption
	switch {
	case m.secMod != nil:
		opts = m.secMod.Options
	case m.secPage != nil:
		for _, s := range m.secPage.Theory {
			opts = append(opts, ModOption{ClassID: s.ClassID, Slot: s.Slot, Venue: s.Venue, Faculty: s.Faculty, Seats: s.Seats, Clash: s.ClashSlot, Full: s.Full})
		}
	}
	f := strings.TrimSpace(m.secFilter.Value())
	slotF, facF := "", ""
	if f != "" {
		if findSlot(strings.ToUpper(f)) != "" {
			slotF = f
		} else {
			facF = f
		}
	}
	return SortModOptions(FilterModOptions(opts, slotF, facF), m.secCourse.Slot)
}

func (m model) startSniper() (tea.Model, tea.Cmd) {
	targets := append([]SnipeTarget(nil), m.queue...)
	if t := m.formTarget(); t.CourseCode != "" {
		targets = append(targets, t)
	}
	return m.startSquad(targets)
}

func describeTarget(t SnipeTarget) string {
	s := t.CourseCode
	for _, p := range []string{t.FacultyPref, t.SlotPref, t.LabSlotPref} {
		if p != "" {
			s += " / " + p
		}
	}
	if t.SwapOut != "" {
		s += " (swap out " + t.SwapOut + ")"
	}
	return s
}

func (m model) formTarget() SnipeTarget {
	t := SnipeTarget{
		CourseCode:  strings.ToUpper(strings.TrimSpace(m.snipeIn[0].Value())),
		FacultyPref: strings.TrimSpace(m.snipeIn[1].Value()),
		SlotPref:    strings.ToUpper(strings.TrimSpace(m.snipeIn[2].Value())),
		LabSlotPref: strings.ToUpper(strings.TrimSpace(m.snipeIn[3].Value())),
		SwapOut:     strings.ToUpper(strings.TrimSpace(m.snipeIn[4].Value())),
	}
	for _, ct := range m.cfg.Targets {
		if strings.EqualFold(ct.CourseCode, t.CourseCode) {
			t.CourseID, t.ClassID, t.CourseType = ct.CourseID, ct.ClassID, ct.CourseType
		}
	}
	return t
}

func (m model) startSniperWith(t SnipeTarget) (tea.Model, tea.Cmd) {
	return m.startSquad([]SnipeTarget{t})
}

func (m model) startSquad(targets []SnipeTarget) (tea.Model, tea.Cmd) {
	if len(targets) == 0 {
		m.snipeLog = append(m.snipeLog, errStyle.Render("course code required"))
		return m, nil
	}
	if m.demo {
		m.snipeLog = append(m.snipeLog, warnStyle.Render("demo mode: sniper disabled"))
		return m, nil
	}
	if m.sniper != nil {
		m.sniper.Stop()
	}
	m.sniper = newSquad(m.client, m.cfg, targets, m.courses)
	for _, t := range targets {
		m.snipeLog = append(m.snipeLog, accentStyle.Render("hunting "+describeTarget(t)))
	}
	m.sniper.Start()
	return m, waitSniper(m.sniper.Events)
}

// ---------- views ----------

func (m model) View() string {
	var body string
	switch m.screen {
	case screenLogin:
		body = m.viewLogin()
	case screenHome:
		body = m.viewHome()
	case screenTimetable:
		body = m.viewTimetable()
	case screenCourses:
		body = m.viewCourses()
	case screenReset:
		body = m.viewReset()
	case screenSniper:
		body = m.viewSniper()
	case screenBrowseCats:
		body = m.viewBrowseCats()
	case screenBrowseList:
		body = m.viewBrowseList()
	case screenLog:
		body = m.viewLog()
	case screenSections:
		body = m.viewSections()
	}
	if m.busy != "" && m.screen != screenReset {
		body += "\n\n" + m.spin.View() + " " + accentStyle.Render(m.busy)
	}
	body += "\n\n" + m.statusBar()
	if m.width > 20 {
		return frameStyle.Width(m.width - 2).Render(body)
	}
	return body
}

func (m model) statusBar() string {
	var parts []string
	if u := strings.ToUpper(m.inputs[0].Value()); u != "" && m.screen != screenLogin {
		parts = append(parts, successStyle.Render("● ")+u)
	}
	if m.demo {
		parts = append(parts, warnStyle.Render("DEMO"))
	}
	if len(m.courses) > 0 {
		parts = append(parts, fmt.Sprintf("▤ %d courses", len(m.courses)))
	}
	if len(m.cart) > 0 {
		parts = append(parts, lipgloss.NewStyle().Foreground(cPink).Render(fmt.Sprintf("◆ cart %d", len(m.cart))))
	}
	if m.sniper != nil && m.sniper.Running() {
		parts = append(parts, accentStyle.Render(fmt.Sprintf("⌖ hunting %d", len(m.sniper.Snipers))))
	}
	if m.cfg.AllowDrop {
		parts = append(parts, warnStyle.Render("⚠ drops enabled"))
	} else {
		parts = append(parts, dimStyle.Render("drops off"))
	}
	return dimStyle.Render("─ ") + strings.Join(parts, dimStyle.Render("  │  "))
}

func header(title, help string) string {
	s := brandStyle.Render("◆ HÄYHÄ") + titleStyle.Render(title) + "\n"
	if help != "" {
		s += keyHints(help) + "\n"
	}
	return s + "\n"
}

// keyHints renders "enter select  esc back" as key chips.
func keyHints(help string) string {
	var parts []string
	for _, item := range strings.Split(help, "  ") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		k, rest, _ := strings.Cut(item, " ")
		parts = append(parts, keyStyle.Render(k)+" "+dimStyle.Render(rest))
	}
	return strings.Join(parts, "  ")
}

func (m model) viewLogin() string {
	var b strings.Builder
	b.WriteString(header("Login", "enter next/login  tab field  ctrl+r new-captcha  ctrl+a auto-login  ctrl+s remember  esc quit"))
	b.WriteString(dimStyle.Render("vtopregcc.vit.ac.in/AddDrop") + "\n\n")
	if m.preview != "" {
		b.WriteString(boxStyle.Render(m.preview) + "\n")
		if m.solved.Text != "" {
			conf := fmt.Sprintf("solver: %s (confidence %.0f%%)", m.solved.Text, m.solved.Confidence*100)
			if m.solved.Confidence >= captchaSubmitThreshold {
				b.WriteString(successStyle.Render(conf) + "\n")
			} else {
				b.WriteString(dimStyle.Render(conf+" — low, type it yourself or ctrl+r") + "\n")
			}
		}
		b.WriteString("\n")
	}
	labels := []string{"Username", "Password", "Captcha"}
	for i, in := range m.inputs {
		p := "  "
		if i == m.focus {
			p = accentStyle.Render("› ")
		}
		b.WriteString(fmt.Sprintf("%s%-9s %s\n", p, headerStyle.Render(labels[i]), in.View()))
	}
	box := "[ ]"
	if m.remember {
		box = successStyle.Render("[x]")
	}
	b.WriteString("\n  " + box + " remember login" + dimStyle.Render("  (ctrl+s; saved in ~/.vtop-sniper.json, readable only by you; ctrl+f forgets it)") + "\n")
	if m.loginErr != "" {
		b.WriteString("\n" + errStyle.Render("✗ "+m.loginErr) + "\n")
	}
	return b.String()
}

func (m model) viewHome() string {
	var b strings.Builder
	b.WriteString(header("Menu", "↑↓ move  enter open  D drops-on/off  q quit"))
	var menu strings.Builder
	for i, it := range menuItems {
		label := it
		if i == 0 && len(m.cart) > 0 {
			label += lipgloss.NewStyle().Foreground(cPink).Render(fmt.Sprintf("  ◆ cart %d", len(m.cart)))
		}
		if i == 3 && len(m.queue) > 0 {
			label += accentStyle.Render(fmt.Sprintf("  ⌖ %d queued", len(m.queue)))
		}
		if i == m.menu {
			menu.WriteString(selStyle.Render(" ▸ "+it+" ") + strings.TrimPrefix(label, it) + "\n")
		} else {
			menu.WriteString("   " + label + "\n")
		}
	}
	b.WriteString(boxStyle.Render(strings.TrimRight(menu.String(), "\n")) + "\n")
	b.WriteString(dropsLine(m.cfg.AllowDrop) + "\n")
	if m.sniper != nil && m.sniper.Running() {
		b.WriteString("\n" + accentStyle.Render("● sniper running"))
	}
	if m.coursesErr != "" {
		b.WriteString("\n" + warnStyle.Render("courses: "+m.coursesErr))
	} else if len(m.courses) > 0 {
		b.WriteString("\n" + dimStyle.Render(fmt.Sprintf("%d registered courses", len(m.courses))))
	}
	if m.status != "" {
		b.WriteString("\n" + m.status)
	}
	return b.String()
}

func (m model) viewTimetable() string {
	var b strings.Builder
	b.WriteString(header("Timetable", "p cart-preview  x clear-cart  r refresh  b back"))
	if len(m.cart) > 0 && !m.ttPreview {
		b.WriteString(lipgloss.NewStyle().Foreground(cPink).Render(fmt.Sprintf("◆ %d in cart — press p to preview", len(m.cart))) + "\n\n")
	}
	b.WriteString(renderTimetable(m.courses, m.cartIf(), m.width-4))
	if len(m.courses) == 0 {
		b.WriteString("\n" + warnStyle.Render("no courses loaded"))
		if m.coursesErr != "" {
			b.WriteString(" — " + m.coursesErr)
		}
	}
	return b.String()
}

func (m model) cartIf() []cartItem {
	if m.ttPreview {
		return m.cart
	}
	return nil
}

// renderTimetable draws the VIT grid: each day has a THEORY and a LAB row,
// 12 periods with lunch between 6 and 7. With a cart, courses a cart item
// would replace are hidden, cart slots are pink, and overlaps are red.
func renderTimetable(courses []Course, cart []cartItem, width int) string {
	gone := map[string]bool{}
	for _, it := range cart {
		for _, r := range it.Replaces {
			gone[r] = true
		}
		gone[it.Course.CourseCode] = true // a cart pick replaces your own section of it
	}
	slotOwner := map[string]Course{}
	for _, c := range courses {
		if len(cart) > 0 && gone[c.CourseCode] {
			continue
		}
		for _, p := range c.SlotParts() {
			slotOwner[p] = c
		}
	}
	cartOwner := map[string]Course{}
	cartClash := map[string]bool{}
	for _, it := range cart {
		for _, p := range splitSlot(it.Course.Slot) {
			if _, dup := cartOwner[p]; dup {
				cartClash[p] = true
			}
			cartOwner[p] = it.Course
		}
	}
	cw := 9
	if width > 0 {
		cw = (width - 12) / 13
		if cw > 12 {
			cw = 12
		}
		if cw < 5 {
			cw = 5
		}
	}
	pad := func(s string, w int) string {
		r := []rune(s)
		if len(r) > w-1 {
			r = r[:w-1]
		}
		return string(r) + strings.Repeat(" ", w-len(r))
	}
	short := func(code string) string {
		if len(code) > cw-2 && cw > 3 {
			return code[len(code)-(cw-2):] // "332L" beats "BCS"
		}
		return code
	}
	var b strings.Builder
	b.WriteString(strings.Repeat(" ", 10))
	for i, t := range theoryTimes {
		if i == 6 {
			b.WriteString(lunchStyle.Render(pad("", cw)))
		}
		b.WriteString(headerStyle.Render(pad(t.Start, cw)))
	}
	b.WriteString("\n")
	days := []string{"MON", "TUE", "WED", "THU", "FRI", "SAT", "SUN"}
	for d, day := range days {
		for row, kind := range []string{"TH", "LAB"} {
			sm := theorySlotMap
			if row == 1 {
				sm = labSlotMap
			}
			label := "    "
			if row == 0 {
				label = day + " "
			}
			b.WriteString(accentStyle.Render(label) + dimStyle.Render(pad(kind, 6)))
			for pi, pk := range periodKeys {
				if pi == 6 {
					b.WriteString(lunchStyle.Render(pad("┊", cw)))
				}
				slot := sm[pk][d]
				c, mine := slotOwner[slot]
				k, inCart := cartOwner[slot]
				switch {
				case slot == "-":
					b.WriteString(dimStyle.Render(pad("·", cw)))
				case (mine && inCart) || cartClash[slot]:
					b.WriteString(occClash.Render(pad("✗"+short(k.CourseCode), cw-1)) + " ")
				case inCart:
					b.WriteString(occCart.Render(pad(short(k.CourseCode), cw-1)) + " ")
				case mine:
					st := occTheory
					if row == 1 {
						st = occLab
					}
					b.WriteString(st.Render(pad(short(c.CourseCode), cw-1)) + " ")
				default:
					b.WriteString(dimStyle.Render(pad(slot, cw)))
				}
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("\n" + occTheory.Render(" theory ") + " " + occLab.Render(" lab "))
	if len(cart) > 0 {
		b.WriteString(" " + occCart.Render(" cart ") + " " + occClash.Render(" ✗ clash "))
	}
	b.WriteString("\n\n")
	for _, c := range courses {
		mark := successStyle.Render("●")
		if len(cart) > 0 && gone[c.CourseCode] {
			mark = errStyle.Render("−")
		}
		b.WriteString(fmt.Sprintf(" %s %-9s %-14s %-10s %s\n", mark, c.CourseCode, c.Slot, c.Venue, dimStyle.Render(c.Faculty)))
	}
	for _, it := range cart {
		note := ""
		if len(it.Replaces) > 0 {
			note = warnStyle.Render("  replaces " + strings.Join(it.Replaces, ","))
		}
		b.WriteString(fmt.Sprintf(" %s %-9s %-14s %-10s %s%s\n", lipgloss.NewStyle().Foreground(cPink).Render("◆"), it.Course.CourseCode, it.Course.Slot, it.Course.Venue, dimStyle.Render(it.Course.Faculty), note))
	}
	return b.String()
}

func (m model) viewCourses() string {
	var b strings.Builder
	b.WriteString(header("My Courses", "space select  t today's-classes  A all  a reset-selected  enter sections  r refresh  b back"))
	if m.coursesErr != "" {
		b.WriteString(errStyle.Render(m.coursesErr) + "\n\n")
	}
	if len(m.courses) == 0 {
		b.WriteString(dimStyle.Render("no courses loaded (r to refresh)"))
		return b.String()
	}
	b.WriteString(headerStyle.Render(fmt.Sprintf("      %-9s %-28s %-5s %-14s %-9s %s", "CODE", "TITLE", "TYPE", "SLOT", "VENUE", "FACULTY")) + "\n")
	for i, c := range m.courses {
		title := c.CourseTitle
		if len(title) > 27 {
			title = title[:26] + "…"
		}
		box := dimStyle.Render("[ ]")
		if m.sel[c.CourseCode] {
			box = successStyle.Render("[x]")
		}
		line := fmt.Sprintf("%-9s %-28s %-5s %-14s %-9s %s", c.CourseCode, title, c.CourseType, c.Slot, c.Venue, c.Faculty)
		if i == m.cur {
			line = selStyle.Render(line)
		}
		b.WriteString("  " + box + " " + line + "\n")
	}
	if len(m.sel) > 0 {
		b.WriteString("\n" + successStyle.Render(fmt.Sprintf("%d selected", len(m.sel))) + dimStyle.Render(" — a resets them one after another (theory+lab pairs together)"))
	}
	c := m.courses[m.cur]
	note := ""
	if p := coreqPartner(c.CourseCode, m.courses); p != nil {
		note = "  · co-requisite with " + p.CourseCode + " (portal won't modify these in place)"
	}
	b.WriteString("\n" + dimStyle.Render(fmt.Sprintf("courseId=%s  classId=%v%s", orDash(c.CourseID), c.ClassIDs, note)))
	return b.String()
}

func orDash(s string) string {
	if s == "" {
		return "?"
	}
	return s
}

func (m model) viewSections() string {
	var b strings.Builder
	c := m.secCourse
	mode := "read-only view of the course page — nothing changes until you confirm an action"
	if m.secHeld {
		mode = "in-place Modify — you keep your seat until the switch succeeds"
		if m.reseatable() {
			mode = "the portal won't Modify this course: reading or switching sections drops your class briefly (it's re-registered unless the switch succeeds)"
		}
	}
	b.WriteString(header("Sections · "+c.CourseCode+" "+trunc(c.CourseTitle, 30), ""))
	b.WriteString(dimStyle.Render(mode) + "\n")
	if m.secHeld {
		b.WriteString(fmt.Sprintf("current: %s %s %s\n", accentStyle.Render(orDash(c.Slot)), c.Venue, dimStyle.Render(c.Faculty)))
	}
	if m.secTheory != "" {
		b.WriteString("\n" + m.viewPicked())
		return b.String()
	}
	b.WriteString(headerStyle.Render("filter ") + m.secFilter.View() + dimStyle.Render("  (slot like F2, or faculty/venue text)") + "\n\n")
	if m.secErr != "" {
		b.WriteString(warnStyle.Render(m.secErr) + "\n")
		hint := "esc back  ctrl+r reload"
		if m.reseatable() {
			b.WriteString(dimStyle.Render("Its sections are hidden while you hold it. p reads them: drops your class, reads the page, re-registers the same class.") + "\n")
			b.WriteString(m.secMsg + "\n" + m.reseatHelp())
			hint = "p read sections (drops briefly)  " + hint
		}
		b.WriteString("\n" + dimStyle.Render(hint))
		return b.String()
	}
	opts := m.visibleOptions()
	cur := ""
	if m.secMod != nil {
		cur = bareClassID(m.secMod.OldClassID)
	} else if m.reseatable() {
		cur = m.ownClass()
	}
	b.WriteString(headerStyle.Render(fmt.Sprintf("  %-10s %-9s %-24s %5s", "SLOT", "VENUE", "FACULTY", "SEATS")) + "\n")
	n := m.height - 14
	if n < 8 {
		n = 8
	}
	start := 0
	if m.secCur >= n {
		start = m.secCur - n + 1
	}
	for i := start; i < len(opts) && i < start+n; i++ {
		o := opts[i]
		tag := ""
		switch {
		case bareClassID(o.ClassID) == cur:
			tag = " ◀ you"
		case strings.Join(splitSlot(o.Slot), "+") == strings.Join(splitSlot(c.Slot), "+"):
			tag = " ≡ same slot"
		}
		if h := clashingHeld(o.Slot, c.CourseCode, m.courses); h != "" && tag == "" {
			tag = " ⚠ clashes " + h
		}
		fac := o.Faculty
		if len(fac) > 24 {
			fac = fac[:23] + "…"
		}
		seats := fmt.Sprintf("%5d", o.Seats)
		if o.Full {
			seats = " full"
		}
		line := fmt.Sprintf("  %-10s %-9s %-24s %s%s", o.Slot, o.Venue, fac, seats, tag)
		switch {
		case i == m.secCur:
			line = selStyle.Render(line)
		case o.Seats <= 0 || strings.Contains(tag, "clashes"):
			line = dimStyle.Render(line)
		case strings.Contains(tag, "same slot"):
			line = successStyle.Render(line)
		}
		b.WriteString(line + "\n")
	}
	if len(opts) == 0 {
		b.WriteString(dimStyle.Render("  nothing matches the filter") + "\n")
	}
	b.WriteString("\n")
	if m.secMsg != "" {
		b.WriteString(m.secMsg + "\n")
	}
	if m.secConfirm && m.secCur < len(opts) {
		o := opts[m.secCur]
		b.WriteString(errStyle.Render(fmt.Sprintf("Switch %s to %s %s (%s)? Press Y to confirm, any other key cancels.", c.CourseCode, o.Slot, o.Venue, o.Faculty)))
		return b.String()
	}
	if m.reseatable() {
		b.WriteString(m.reseatHelp())
	}
	help := "type filter  ctrl+w add-to-sniper  ctrl+r reload  esc back"
	switch {
	case m.reseatable():
		help = "enter switch (drop → take it or put yours back)  p read again  " + help
	case m.secMod != nil:
		help = "enter switch-now  " + help
	case m.secPage != nil:
		help = "enter choose (labs · add · swap · cart)  " + help
	}
	b.WriteString(keyHints("↑↓ select  " + help))
	return b.String()
}

func clashingHeld(slot, except string, held []Course) string {
	for _, h := range held {
		if h.CourseCode != except && slotsClash(h.Slot, slot) {
			return h.CourseCode
		}
	}
	return ""
}

func (m model) viewReset() string {
	var b strings.Builder
	b.WriteString(header(fmt.Sprintf("Attendance Reset · %d course(s)", len(m.resetList)), ""))
	switch m.resetStage {
	case 1, 2:
		var list strings.Builder
		for _, c := range m.resetList {
			method := m.methodFor(c)
			list.WriteString(fmt.Sprintf("%-9s %-14s %s\n", c.CourseCode, c.Slot, method))
		}
		b.WriteString(boxStyle.Render(strings.TrimRight(list.String(), "\n")) + "\n")
		b.WriteString(dimStyle.Render("One course at a time, so only one seat is ever open. ⇄ Modify switches to a free section and straight back (never dropped). ↻ Drop deletes and re-registers the same class (a theory takes its lab with it). A snapshot is saved before each course; it stops at the first course that doesn't come back cleanly.") + "\n\n")
		b.WriteString(dropsLine(m.cfg.AllowDrop) + "\n\n")
		switch {
		case m.resetRunnable() == 0:
			b.WriteString(warnStyle.Render("nothing can run with drops off") + "\n" + keyHints("D drops-on/off  d dry-run  b back"))
		case m.resetStage == 1:
			b.WriteString(keyHints("enter continue  d dry-run  D drops-on/off  b back"))
		default:
			b.WriteString(errStyle.Render(fmt.Sprintf("Reset %d course(s) now? Press Y (shift+y) to confirm, any other key cancels.", m.resetRunnable())))
		}
	case 3, 4:
		end := m.resetEnd
		if end.IsZero() {
			end = time.Now()
		}
		timer := fmt.Sprintf("⏱ %s", end.Sub(m.resetStart).Round(10*time.Millisecond))
		if m.resetStage == 3 {
			b.WriteString(m.spin.View() + " " + accentStyle.Render(timer) + dimStyle.Render("  working — keys are locked until this finishes") + "\n\n")
		} else {
			b.WriteString(accentStyle.Render(timer) + "\n\n")
		}
		n := m.height - 12
		if n < 10 {
			n = 10
		}
		steps := m.steps
		if len(steps) > n {
			steps = steps[len(steps)-n:]
		}
		for _, s := range steps {
			switch s.Step {
			case "course":
				if s.Status == "ok" {
					b.WriteString(headerStyle.Render("▸ "+s.Detail) + "\n")
					continue
				}
			case "seat free":
				b.WriteString("  " + lipgloss.NewStyle().Foreground(cPink).Render(fmt.Sprintf("⏱ seat open %s", s.Took.Round(time.Millisecond))) + "\n")
				continue
			case "total":
				b.WriteString("\n" + fmtStep(s) + "\n")
				continue
			}
			b.WriteString("  " + fmtStep(s) + "\n")
		}
		if m.resetStage == 4 {
			b.WriteString("\n")
			switch {
			case m.opErr != nil:
				b.WriteString(errStyle.Render("ended with error: " + m.opErr.Error()))
			case m.resetDry:
				b.WriteString(successStyle.Render("dry run complete — nothing was sent"))
			default:
				b.WriteString(successStyle.Render("✓ done"))
			}
			b.WriteString("\n" + keyHints("enter back"))
		}
	}
	return b.String()
}

func fmtStep(s OpStep) string {
	icon := successStyle.Render("✓")
	switch s.Status {
	case "warn":
		icon = warnStyle.Render("!")
	case "failed":
		icon = errStyle.Render("✗")
	case "CRITICAL":
		icon = errStyle.Render("‼")
	case "skip":
		icon = dimStyle.Render("–")
	}
	took := ""
	if s.Took > 0 {
		took = dimStyle.Render(" " + s.Took.Round(time.Millisecond).String())
	}
	d := s.Detail
	if s.Status == "CRITICAL" {
		d = errStyle.Render(d)
	}
	return fmt.Sprintf("%s %-12s %s%s", icon, s.Step, d, took)
}

func (m model) viewSniper() string {
	var b strings.Builder
	running := m.sniper != nil && m.sniper.Running()
	if running {
		b.WriteString(header("Sniper", "x stop  esc stop"))
		b.WriteString(m.spin.View() + accentStyle.Render(fmt.Sprintf(" hunting %d target(s) on one session", len(m.sniper.Snipers))) + "\n\n")
	} else {
		b.WriteString(header("Sniper", "n add-from-Browse  enter start-all  ↑↓ move  d remove  c clear  esc back"))
	}
	var list strings.Builder
	if len(m.queue) == 0 {
		list.WriteString(dimStyle.Render("No targets yet.\n") +
			"Press " + keyStyle.Render("n") + " → pick a category, course and section → press " + keyStyle.Render("w") + " to add it here.\n" +
			dimStyle.Render("Add as many as you like (several sections of one course too: the first one won stops the rest)."))
	}
	for i, t := range m.queue {
		label := firstNonEmpty(t.Label, t.SlotPref, "any section")
		line := fmt.Sprintf("⌖ %-9s %s", t.CourseCode, label)
		swap := ""
		if t.SwapOut != "" {
			swap = warnStyle.Render("  ⇄ gives up " + t.SwapOut)
			if !m.cfg.AllowDrop {
				swap += dimStyle.Render(" (alert only: drops off)")
			}
		}
		if i == m.snipeCur && !running {
			list.WriteString(selStyle.Render("▸ "+line) + swap + "\n")
		} else {
			list.WriteString("  " + line + swap + "\n")
		}
	}
	b.WriteString(boxStyle.Render(strings.TrimRight(list.String(), "\n")) + "\n")
	b.WriteString(dimStyle.Render(fmt.Sprintf("Watching is read-only (poll %dms). A course you don't hold is registered the moment a seat opens; one you hold is switched in place. A swap target drops its clashing course only after the seat and lab are re-confirmed.", m.cfg.PollMs)) + "\n\n")
	n := m.height - 18 - len(m.queue)
	if n < 6 {
		n = 6
	}
	start := 0
	if len(m.snipeLog) > n {
		start = len(m.snipeLog) - n
	}
	for _, l := range m.snipeLog[start:] {
		b.WriteString(l + "\n")
	}
	return b.String()
}

func formatEvent(ev SniperEvent) string {
	t := dimStyle.Render(ev.At.Format("15:04:05.000"))
	switch ev.Level {
	case "ok":
		return t + " " + successStyle.Render(ev.Msg)
	case "warn":
		return t + " " + warnStyle.Render(ev.Msg)
	case "err":
		return t + " " + errStyle.Render(ev.Msg)
	}
	return t + " " + ev.Msg
}

func (m model) viewLog() string {
	var b strings.Builder
	b.WriteString(header("Log", "b back"))
	n := m.height - 4
	if n < 10 {
		n = 10
	}
	for _, l := range m.logs.Tail(n) {
		b.WriteString(l + "\n")
	}
	return b.String()
}

// demoCourses mirrors a real timetable, for --demo (offline UI check).
func demoCourses() []Course {
	mk := func(code, typ, slot, venue string) Course {
		return Course{CourseCode: code, CourseType: typ, Slot: slot, Venue: venue,
			CourseID: "CH_" + code + "_00100", CourseCat: "PCC", ClassIDs: []string{"CH20262705" + fmt.Sprintf("%05d", len(code+slot)*137)}}
	}
	return []Course{
		mk("BCSE332L", "TH", "A2+TA2", "AB3-603"),
		mk("BSTS302P", "SS", "F2+TF2", "AB3-509"),
		mk("BCSE309L", "TH", "D2+TD2", "AB3-604"),
		mk("BCSE307L", "TH", "B2+TB2", "AB3-604"),
		mk("BCSE418L", "TH", "G2", "AB3-513"),
		mk("BMGT102L", "TH", "E2+TE2", "AB3-503"),
		mk("BCSE419L", "TH", "C2+TC2", "AB3-513"),
		mk("BCSE419P", "LO", "L3+L4", "AB1-208"),
		mk("BCSE332P", "LO", "L9+L10", "AB1-307"),
		mk("BCSE307P", "LO", "L15+L16", "AB1-208"),
		mk("BCSE309P", "LO", "L27+L28", "AB1-210"),
	}
}

// demoModify fakes a Modify screen (shape copied from a live soft-skills course).
func demoModify(c Course) *ModifyPage {
	rows := []struct {
		slot, venue, fac string
		seats            int
	}{
		{"C2+TC2", "AB2-304", "FACE (APT)", 42}, {"D2+TD2", "AB3-504", "FACE (APT)", 38},
		{"D1+TD1", "AB3-503", "FACE (APT)", 25}, {"F2+TF2", "AB3-605", "FACE (APT)", 4},
		{"F2+TF2", "AB3-603", "FACE (APT)", 2}, {"F2+TF2", "AB3-609", "FACE (APT)", 1},
		{"D1+TD1", "AB3-406", "ETHNUS (APT)", 1}, {c.Slot, c.Venue, "CURRENT", 0},
	}
	m := &ModifyPage{OldClassID: "CH2026270500000", GCourseType: c.CourseType, MailOTP: "x"}
	for i, r := range rows {
		id := fmt.Sprintf("CH20262705%05d", i+1)
		if r.fac == "CURRENT" {
			id = m.OldClassID
		}
		m.Options = append(m.Options, ModOption{Value: id + "," + c.CourseID + ",SS,", ClassID: id, Slot: r.slot, Venue: r.venue, Faculty: r.fac, Seats: r.seats})
	}
	return m
}

// methodFor describes how a course would be reset.
func (m model) methodFor(c Course) string {
	if coreqPartner(c.CourseCode, m.courses) == nil {
		if c.CourseType == "SS" {
			return accentStyle.Render("⇄ Modify") + dimStyle.Render(" (skipped if no free section)")
		}
		fb := dimStyle.Render(" (drop + re-add if no free section)")
		if !m.cfg.AllowDrop {
			fb = dimStyle.Render(" (skipped if no free section: drops off)")
		}
		return accentStyle.Render("⇄ Modify") + fb
	}
	p := coreqPartner(c.CourseCode, m.courses)
	if !m.cfg.AllowDrop {
		return dimStyle.Render("↻ drop + re-add with " + p.CourseCode + " — skipped: drops off")
	}
	return warnStyle.Render("↻ drop + re-add") + " with " + p.CourseCode
}

// resetRunnable counts courses that can run with the current drops setting.
func (m model) resetRunnable() int {
	n := 0
	for _, c := range m.resetList {
		if m.cfg.AllowDrop || coreqPartner(c.CourseCode, m.courses) == nil {
			n++
		}
	}
	return n
}

// toggleSel selects/deselects a course together with its theory/lab partner.
func (m *model) toggleSel(code string, on bool) {
	if m.sel == nil {
		m.sel = map[string]bool{}
	}
	codes := []string{code}
	if p := coreqPartner(code, m.courses); p != nil {
		codes = append(codes, p.CourseCode)
	}
	for _, c := range codes {
		if on {
			m.sel[c] = true
		} else {
			delete(m.sel, c)
		}
	}
}

// toggleDrops flips allow_drop and saves it.
func (m model) toggleDrops() (tea.Model, tea.Cmd) {
	m.cfg.AllowDrop = !m.cfg.AllowDrop
	if !m.demo {
		if cfg, err := loadConfig(); err == nil {
			cfg.AllowDrop = m.cfg.AllowDrop
			if err := saveConfig(cfg); err != nil {
				m.logs.Printf("save drops setting: %v", err)
			}
		}
	}
	m.status = dropsLine(m.cfg.AllowDrop)
	return m, nil
}

func dropsLine(on bool) string {
	if on {
		return warnStyle.Render("[x] drops ON") + dimStyle.Render(" — resets of theory+lab pairs and swaps may drop a course for ~a second (D to turn off)")
	}
	return dimStyle.Render("[ ] drops off — only Modify resets and plain adds run; theory+lab resets and swaps are skipped/alert-only (D to turn on)")
}

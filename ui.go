package main

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/table"
	"github.com/charmbracelet/lipgloss"
)

// --- Screens ---
type screen int

const (
	screenLogin screen = iota
	screenHome
	screenTimetable
	screenCourses
	screenSniper
	screenReset
	screenDebug
)

// --- Messages ---
type loginResultMsg struct{ err error }
type coursesLoadedMsg struct{ courses []Course; err error }
type captchaLoadedMsg struct{ src string; err error }
type sniperTickMsg SniperEvent
type resetDoneMsg struct{ steps []ResetStep }

// --- Styles ---
var (
	titleStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12")).Padding(0, 1)
	headerStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	successStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	warnStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
	errStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	dimStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	accentStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("14"))
	boxStyle      = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1)
	activeCell    = lipgloss.NewStyle().Background(lipgloss.Color("4")).Foreground(lipgloss.Color("15")).Bold(true)
	occupiedCell  = lipgloss.NewStyle().Background(lipgloss.Color("2")).Foreground(lipgloss.Color("15"))
	emptyCell     = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	lunchCell     = lipgloss.NewStyle().Background(lipgloss.Color("3")).Foreground(lipgloss.Color("0"))
)

// --- Model ---
type model struct {
	screen      screen
	cfg         Config
	client      *Client
	width       int
	height      int

	// login
	inputs      []textinput.Model
	focused     int
	captchaSrc  string
	captchaASCII string
	loginErr    string
	logging     bool

	// courses
	courses     []Course
	courseTable table.Model
	coursesErr  string

	// sniper
	sniper      *SniperState
	sniperLog   []string
	sniperCfg   []textinput.Model
	sniperFocus int
	sniperRunning bool

	// reset
	resetSteps  []ResetStep
	resetDone   bool
	resetCourse Course
	resetConfirm bool

	// ui state
	spin        spinner.Model
	loading     bool
	loadMsg     string
	status      string
	err         string
	menuIdx     int
	debugLines  []string
}

var menuItems = []string{
	"Timetable",
	"My Courses",
	"Sniper",
	"Attendance Reset",
	"Debug Log",
	"Logout",
}

func initialModel(cfg Config, debug bool) model {
	sp := spinner.New()
	sp.Spinner = spinner.Dot
	sp.Style = accentStyle

	// Login inputs: username, password, captcha
	un := textinput.New()
	un.Placeholder = "VTOP Nick Name"
	un.CharLimit = 30
	un.Width = 30
	if cfg.Username != "" {
		un.SetValue(cfg.Username)
	}
	un.Focus()

	pw := textinput.New()
	pw.Placeholder = "VTOP Password"
	pw.EchoMode = textinput.EchoPassword
	pw.EchoCharacter = '•'
	pw.CharLimit = 50
	pw.Width = 30
	if cfg.Password != "" {
		pw.SetValue(cfg.Password)
	}

	cap := textinput.New()
	cap.Placeholder = "Captcha (6 chars)"
	cap.CharLimit = 6
	cap.Width = 20

	// Sniper config inputs: course code, slot, faculty pref
	sc := textinput.New()
	sc.Placeholder = "Course code (e.g. BCSE332L)"
	sc.Width = 30
	sc.Focus()

	ss := textinput.New()
	ss.Placeholder = "Target slot (e.g. A1, L3+L4)"
	ss.Width = 20

	sf := textinput.New()
	sf.Placeholder = "Faculty pref (partial, optional)"
	sf.Width = 30

	m := model{
		screen:      screenLogin,
		cfg:         cfg,
		inputs:      []textinput.Model{un, pw, cap},
		sniperCfg:   []textinput.Model{sc, ss, sf},
		spin:        sp,
		loading:     true,
		loadMsg:     "Loading captcha...",
	}
	m.client = newClient(debug)

	// Pre-populate sniper from first target
	if len(cfg.Targets) > 0 {
		m.sniperCfg[0].SetValue(cfg.Targets[0].CourseCode)
		m.sniperCfg[1].SetValue(cfg.Targets[0].SlotName)
		m.sniperCfg[2].SetValue(cfg.Targets[0].FacultyPref)
	}

	return m
}

func (m model) Init() tea.Cmd {
	return tea.Batch(
		m.spin.Tick,
		loadCaptchaCmd(m.client),
	)
}

func loadCaptchaCmd(c *Client) tea.Cmd {
	return func() tea.Msg {
		src, _, err := c.getLoginPage()
		return captchaLoadedMsg{src: src, err: err}
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

	case tea.KeyMsg:
		return m.handleKey(msg)

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spin, cmd = m.spin.Update(msg)
		return m, cmd

	case captchaLoadedMsg:
		m.loading = false
		if msg.err != nil {
			m.loginErr = "Network error: " + msg.err.Error()
			return m, nil
		}
		m.captchaSrc = msg.src
		m.captchaASCII = captchaToASCII(msg.src)
		// Auto-solve if tesseract available
		if solved := solveCaptcha(msg.src); solved != "" {
			m.inputs[2].SetValue(solved)
		}
		return m, nil

	case loginResultMsg:
		m.loading = false
		if msg.err != nil {
			m.loginErr = msg.err.Error()
			// Reload captcha
			return m, tea.Batch(m.spin.Tick, loadCaptchaCmd(m.client))
		}
		m.screen = screenHome
		m.status = "Logged in"
		return m, coursesCmd(m.client)

	case coursesLoadedMsg:
		if msg.err != nil {
			m.coursesErr = msg.err.Error()
		} else {
			m.courses = msg.courses
			m.courseTable = buildCourseTable(msg.courses, m.width)
		}
		return m, nil

	case sniperTickMsg:
		ev := SniperEvent(msg)
		line := formatSniperEvent(ev)
		m.sniperLog = append(m.sniperLog, line)
		if len(m.sniperLog) > 200 {
			m.sniperLog = m.sniperLog[len(m.sniperLog)-200:]
		}
		if ev.Found {
			m.sniperRunning = false
			m.status = successStyle.Render("SNIPED: " + ev.Course + " @ " + ev.Slot + " (" + ev.Faculty + ")")
		}
		if m.sniper != nil && m.sniper.Running.Load() {
			return m, waitSniperCmd(m.sniper.Events)
		}
		return m, nil

	case resetDoneMsg:
		m.loading = false
		m.resetSteps = msg.steps
		m.resetDone = true
		return m, nil
	}

	// Delegate to focused input
	return m.updateInputs(msg)
}

func (m model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.screen {

	case screenLogin:
		switch msg.String() {
		case "ctrl+c", "q":
			return m, tea.Quit
		case "tab", "down":
			m.focused = (m.focused + 1) % len(m.inputs)
			nm, cmd := m.focusInput()
			return nm, cmd
		case "shift+tab", "up":
			m.focused = (m.focused - 1 + len(m.inputs)) % len(m.inputs)
			nm, cmd := m.focusInput()
			return nm, cmd
		case "ctrl+r":
			m.loading = true
			m.loadMsg = "Refreshing captcha..."
			m.inputs[2].SetValue("")
			return m, tea.Batch(m.spin.Tick, refreshCaptchaCmd(m.client))
		case "enter":
			if m.focused == len(m.inputs)-1 || msg.String() == "enter" {
				return m.doLogin()
			}
		}

	case screenHome:
		switch msg.String() {
		case "ctrl+c", "q":
			return m, tea.Quit
		case "up", "k":
			if m.menuIdx > 0 {
				m.menuIdx--
			}
		case "down", "j":
			if m.menuIdx < len(menuItems)-1 {
				m.menuIdx++
			}
		case "enter", " ":
			return m.selectMenu()
		}

	case screenTimetable, screenCourses, screenDebug:
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "q", "b", "esc":
			m.screen = screenHome
		case "r":
			return m, coursesCmd(m.client)
		}

	case screenSniper:
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "q", "b", "esc":
			if m.sniper != nil {
				m.sniper.Stop()
			}
			m.screen = screenHome
		case "tab", "down":
			if !m.sniperRunning {
				m.sniperFocus = (m.sniperFocus + 1) % len(m.sniperCfg)
				nm, cmd := m.focusSniperInput()
				return nm, cmd
			}
		case "shift+tab", "up":
			if !m.sniperRunning {
				m.sniperFocus = (m.sniperFocus - 1 + len(m.sniperCfg)) % len(m.sniperCfg)
				nm, cmd := m.focusSniperInput()
				return nm, cmd
			}
		case "s":
			if !m.sniperRunning {
				return m.startSniper()
			}
		case "x":
			if m.sniperRunning && m.sniper != nil {
				m.sniper.Stop()
				m.sniperRunning = false
				m.sniperLog = append(m.sniperLog, dimStyle.Render("[stopped]"))
			}
		}

	case screenReset:
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "q", "b", "esc":
			m.screen = screenCourses
			m.resetDone = false
			m.resetConfirm = false
		case "y", "enter":
			if m.resetConfirm && !m.resetDone {
				m.loading = true
				m.loadMsg = "Resetting attendance..."
				course := m.resetCourse
				client := m.client
				return m, tea.Batch(m.spin.Tick, func() tea.Msg {
					return resetDoneMsg{steps: attendanceReset(client, course)}
				})
			}
		case "n":
			m.screen = screenCourses
		}
	}

	return m, nil
}

func (m model) doLogin() (tea.Model, tea.Cmd) {
	un := m.inputs[0].Value()
	pw := m.inputs[1].Value()
	cap := m.inputs[2].Value()
	if un == "" || pw == "" || cap == "" {
		m.loginErr = "All fields required"
		return m, nil
	}
	m.loading = true
	m.loadMsg = "Logging in..."
	m.loginErr = ""
	client := m.client
	return m, tea.Batch(m.spin.Tick, func() tea.Msg {
		err := client.login(un, pw, cap)
		return loginResultMsg{err: err}
	})
}

func (m model) selectMenu() (tea.Model, tea.Cmd) {
	switch m.menuIdx {
	case 0:
		m.screen = screenTimetable
	case 1:
		m.screen = screenCourses
	case 2:
		m.screen = screenSniper
	case 3:
		if len(m.courses) > 0 {
			m.screen = screenReset
			m.resetCourse = m.courses[0]
			m.resetDone = false
			m.resetConfirm = false
		} else {
			m.status = warnStyle.Render("Load courses first (My Courses)")
		}
	case 4:
		m.screen = screenDebug
	case 5:
		m.screen = screenLogin
		m.inputs[2].SetValue("")
		m.loading = true
		m.loadMsg = "Loading captcha..."
		return m, tea.Batch(m.spin.Tick, loadCaptchaCmd(m.client))
	}
	return m, nil
}

func (m model) startSniper() (tea.Model, tea.Cmd) {
	target := SnipeTarget{
		CourseCode:  m.sniperCfg[0].Value(),
		SlotName:    m.sniperCfg[1].Value(),
		FacultyPref: m.sniperCfg[2].Value(),
	}
	if target.CourseCode == "" || target.SlotName == "" {
		m.sniperLog = append(m.sniperLog, errStyle.Render("Course code and slot required"))
		return m, nil
	}
	if m.sniper != nil {
		m.sniper.Stop()
	}
	m.sniper = newSniper(m.client, target, m.cfg.PollMs)
	m.sniperRunning = true
	m.sniperLog = append(m.sniperLog, accentStyle.Render(fmt.Sprintf("Starting sniper: %s @ %s (every %dms)", target.CourseCode, target.SlotName, m.cfg.PollMs)))
	m.sniper.Start()
	return m, waitSniperCmd(m.sniper.Events)
}

func waitSniperCmd(ch <-chan SniperEvent) tea.Cmd {
	return func() tea.Msg {
		return sniperTickMsg(<-ch)
	}
}

func coursesCmd(c *Client) tea.Cmd {
	return func() tea.Msg {
		courses, err := c.getRegisteredCourses()
		return coursesLoadedMsg{courses: courses, err: err}
	}
}

func refreshCaptchaCmd(c *Client) tea.Cmd {
	return func() tea.Msg {
		src, _, err := c.getLoginPage()
		return captchaLoadedMsg{src: src, err: err}
	}
}

func (m model) focusInput() (model, tea.Cmd) {
	for i := range m.inputs {
		if i == m.focused {
			m.inputs[i].Focus()
		} else {
			m.inputs[i].Blur()
		}
	}
	return m, nil
}

func (m model) focusSniperInput() (model, tea.Cmd) {
	for i := range m.sniperCfg {
		if i == m.sniperFocus {
			m.sniperCfg[i].Focus()
		} else {
			m.sniperCfg[i].Blur()
		}
	}
	return m, nil
}

func (m model) updateInputs(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	switch m.screen {
	case screenLogin:
		for i := range m.inputs {
			var cmd tea.Cmd
			m.inputs[i], cmd = m.inputs[i].Update(msg)
			cmds = append(cmds, cmd)
		}
	case screenSniper:
		if !m.sniperRunning {
			for i := range m.sniperCfg {
				var cmd tea.Cmd
				m.sniperCfg[i], cmd = m.sniperCfg[i].Update(msg)
				cmds = append(cmds, cmd)
			}
		}
	}
	return m, tea.Batch(cmds...)
}

// --- View ---

func (m model) View() string {
	switch m.screen {
	case screenLogin:
		return m.viewLogin()
	case screenHome:
		return m.viewHome()
	case screenTimetable:
		return m.viewTimetable()
	case screenCourses:
		return m.viewCourses()
	case screenSniper:
		return m.viewSniper()
	case screenReset:
		return m.viewReset()
	case screenDebug:
		return m.viewDebug()
	}
	return ""
}

func (m model) viewLogin() string {
	var b strings.Builder

	b.WriteString(titleStyle.Render("VTOP Sniper") + " " + dimStyle.Render("vtopregcc.vit.ac.in") + "\n\n")

	if m.loading {
		b.WriteString(m.spin.View() + " " + m.loadMsg + "\n\n")
	}

	if m.captchaASCII != "" {
		b.WriteString(boxStyle.Render(m.captchaASCII) + "\n")
		b.WriteString(dimStyle.Render("Ctrl+R: refresh captcha") + "\n\n")
	}

	for i, inp := range m.inputs {
		label := []string{"Username", "Password", "Captcha"}[i]
		prefix := "  "
		if i == m.focused {
			prefix = "> "
		}
		b.WriteString(prefix + headerStyle.Render(label) + "\n")
		b.WriteString("  " + inp.View() + "\n\n")
	}

	if m.loginErr != "" {
		b.WriteString(errStyle.Render("✗ " + m.loginErr) + "\n")
	}

	b.WriteString(dimStyle.Render("Tab: next field  Enter: login  Ctrl+R: new captcha  q: quit"))
	return b.String()
}

func (m model) viewHome() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("VTOP Sniper") + " " + dimStyle.Render("— "+m.cfg.Username) + "\n\n")

	for i, item := range menuItems {
		if i == m.menuIdx {
			b.WriteString(activeCell.Render(" › " + item + " ") + "\n")
		} else {
			b.WriteString("   " + item + "\n")
		}
	}

	b.WriteString("\n" + dimStyle.Render("↑↓/jk: navigate  Enter: select  q: quit"))
	if m.status != "" {
		b.WriteString("\n" + m.status)
	}
	return b.String()
}

func (m model) viewTimetable() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("Timetable") + " " + dimStyle.Render("b: back  r: refresh") + "\n\n")

	days := []string{"MON", "TUE", "WED", "THU", "FRI", "SAT", "SUN"}
	periods := []string{"p1", "p2", "p3", "p4", "p5", "p6", "", "p7", "p8", "p9", "p10", "p11", "p12"}

	// Build a slot→course map from loaded courses
	slotCourse := map[string]string{}
	for _, c := range m.courses {
		if c.SlotName != "" {
			label := c.CourseCode
			if len(label) > 8 {
				label = label[:8]
			}
			slotCourse[c.SlotName] = label
		}
	}

	// Render theory rows
	b.WriteString(headerStyle.Render("THEORY") + "\n")
	b.WriteString(renderTimetableGrid(days, periods, theorySlotMap, theoryTimes, slotCourse))

	b.WriteString("\n" + headerStyle.Render("LAB") + "\n")
	b.WriteString(renderTimetableGrid(days, periods, labSlotMap, labTimes, slotCourse))

	if len(m.courses) == 0 {
		b.WriteString("\n" + warnStyle.Render("No courses loaded. Go to My Courses (r to refresh)."))
	}
	return b.String()
}

func renderTimetableGrid(days, periods []string, slotMap map[string][7]string, times []SlotTime, slotCourse map[string]string) string {
	var b strings.Builder
	cellW := 10
	timeIdx := 0

	// Header: times
	b.WriteString(fmt.Sprintf("%-4s", ""))
	for _, p := range periods {
		if p == "" {
			b.WriteString(lunchCell.Render(fmt.Sprintf(" %-8s", "LUNCH")))
		} else if timeIdx < len(times) {
			t := times[timeIdx]
			b.WriteString(dimStyle.Render(fmt.Sprintf(" %-9s", t.Start)))
			timeIdx++
		}
	}
	b.WriteString("\n")
	timeIdx = 0

	for dayIdx, day := range days {
		b.WriteString(headerStyle.Render(fmt.Sprintf("%-4s", day)))
		for _, p := range periods {
			if p == "" {
				b.WriteString(lunchCell.Render(fmt.Sprintf(" %-8s", "lunch")))
				continue
			}
			slots, ok := slotMap[p]
			if !ok || dayIdx >= len(slots) {
				b.WriteString(emptyCell.Render(strings.Repeat(" ", cellW)))
				continue
			}
			slot := slots[dayIdx]
			course, hasCourse := slotCourse[slot]
			cell := fmt.Sprintf(" %-8s", slot)
			if slot == "-" || slot == "" {
				b.WriteString(emptyCell.Render(cell))
			} else if hasCourse {
				b.WriteString(occupiedCell.Render(fmt.Sprintf(" %-8s", course)))
			} else {
				b.WriteString(emptyCell.Render(cell))
			}
		}
		b.WriteString("\n")
	}
	return b.String()
}

func (m model) viewCourses() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("My Courses") + " " + dimStyle.Render("b: back  r: refresh") + "\n\n")

	if m.coursesErr != "" {
		b.WriteString(errStyle.Render("Error: " + m.coursesErr) + "\n")
		b.WriteString(warnStyle.Render("API endpoints not yet confirmed. Run with --debug and share vtop-debug.log.") + "\n")
	}

	if len(m.courses) == 0 {
		b.WriteString(dimStyle.Render("No courses loaded. Press r to refresh.") + "\n")
	} else {
		headers := []string{"Code", "Title", "Slot", "Venue", "Faculty", "Type"}
		widths := []int{10, 25, 10, 12, 20, 6}

		// Header
		for i, h := range headers {
			b.WriteString(headerStyle.Render(fmt.Sprintf("%-*s", widths[i], h)))
			b.WriteString(" ")
		}
		b.WriteString("\n")
		b.WriteString(strings.Repeat("─", 90) + "\n")

		for _, c := range m.courses {
			row := []string{c.CourseCode, c.CourseTitle, c.SlotName, c.Venue, c.Faculty, c.CourseType}
			for i, v := range row {
				if len(v) > widths[i] {
					v = v[:widths[i]-1] + "…"
				}
				b.WriteString(fmt.Sprintf("%-*s ", widths[i], v))
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

func (m model) viewSniper() string {
	var b strings.Builder
	status := dimStyle.Render("IDLE")
	if m.sniperRunning {
		status = m.spin.View() + " " + accentStyle.Render("HUNTING")
	}
	b.WriteString(titleStyle.Render("Sniper") + " " + status + "\n\n")

	labels := []string{"Course Code", "Slot Name", "Faculty Filter"}
	for i, inp := range m.sniperCfg {
		prefix := "  "
		if i == m.sniperFocus && !m.sniperRunning {
			prefix = "> "
		}
		b.WriteString(prefix + headerStyle.Render(labels[i]) + "\n")
		b.WriteString("  " + inp.View() + "\n\n")
	}

	b.WriteString(dimStyle.Render(fmt.Sprintf("Poll interval: %dms  ", m.cfg.PollMs)))
	if m.sniperRunning {
		b.WriteString(warnStyle.Render("x: stop"))
	} else {
		b.WriteString(accentStyle.Render("s: start sniper"))
	}
	b.WriteString("  " + dimStyle.Render("b: back") + "\n\n")

	// Log
	maxLines := m.height - 20
	if maxLines < 5 {
		maxLines = 5
	}
	start := 0
	if len(m.sniperLog) > maxLines {
		start = len(m.sniperLog) - maxLines
	}
	for _, line := range m.sniperLog[start:] {
		b.WriteString(line + "\n")
	}
	return b.String()
}

func (m model) viewReset() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("Attendance Reset") + "\n\n")

	if m.resetDone {
		for _, step := range m.resetSteps {
			icon := successStyle.Render("✓")
			if step.Status == "failed" || step.Status == "FAILED" {
				icon = errStyle.Render("✗")
			} else if step.Status == "warn" {
				icon = warnStyle.Render("!")
			}
			line := fmt.Sprintf("%s %-20s %s", icon, step.Step, step.Status)
			if step.Err != nil {
				line += " — " + errStyle.Render(step.Err.Error())
			}
			b.WriteString(line + "\n")
		}
		b.WriteString("\n" + dimStyle.Render("b: back"))
		return b.String()
	}

	if m.loading {
		b.WriteString(m.spin.View() + " " + m.loadMsg + "\n")
		return b.String()
	}

	b.WriteString(warnStyle.Render("⚠  This will DROP and immediately RE-ADD the course.") + "\n")
	b.WriteString(warnStyle.Render("   Attendance resets. This window is 1-2 days only.") + "\n\n")

	b.WriteString("Select course to reset:\n")
	for i, c := range m.courses {
		prefix := "  "
		if c.CourseCode == m.resetCourse.CourseCode {
			prefix = "> "
		}
		_ = i
		b.WriteString(prefix + c.CourseCode + " " + dimStyle.Render(c.SlotName+" "+c.Venue) + "\n")
	}

	b.WriteString("\n")
	if !m.resetConfirm {
		b.WriteString(accentStyle.Render("Press Enter to confirm reset, n to cancel"))
	} else {
		b.WriteString(warnStyle.Render("CONFIRM: Drop and re-add " + m.resetCourse.CourseCode + "? (y/n)"))
	}
	return b.String()
}

func (m model) viewDebug() string {
	var b strings.Builder
	b.WriteString(titleStyle.Render("Debug Log") + " " + dimStyle.Render("b: back") + "\n\n")
	b.WriteString(dimStyle.Render("See vtop-debug.log for full details.") + "\n\n")

	maxLines := m.height - 6
	start := 0
	if len(m.debugLines) > maxLines {
		start = len(m.debugLines) - maxLines
	}
	for _, line := range m.debugLines[start:] {
		b.WriteString(line + "\n")
	}
	return b.String()
}

// --- Helpers ---

func formatSniperEvent(ev SniperEvent) string {
	t := ev.At.Format("15:04:05")
	if ev.Err != nil {
		return t + " " + errStyle.Render("ERR: "+ev.Err.Error())
	}
	if ev.Found {
		return t + " " + successStyle.Render("FOUND "+ev.Course+" "+ev.Slot+" — "+ev.Faculty)
	}
	return t + " " + dimStyle.Render("…scanning")
}

func buildCourseTable(courses []Course, width int) table.Model {
	cols := []table.Column{
		{Title: "Code", Width: 10},
		{Title: "Slot", Width: 8},
		{Title: "Venue", Width: 12},
		{Title: "Faculty", Width: 20},
	}
	rows := make([]table.Row, 0, len(courses))
	for _, c := range courses {
		rows = append(rows, table.Row{c.CourseCode, c.SlotName, c.Venue, c.Faculty})
	}
	t := table.New(table.WithColumns(cols), table.WithRows(rows), table.WithHeight(10))
	return t
}

// Ensure spin is updated in sniper view
func (m *model) tickSniper() tea.Cmd {
	if m.sniperRunning {
		return m.spin.Tick
	}
	return nil
}

func now() time.Time { return time.Now() }

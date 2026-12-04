package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/thatDelta/hayha-ffcs/internal/captcha"
	. "github.com/thatDelta/hayha-ffcs/internal/vtop"
)

var (
	cPurple = lipgloss.Color("141")
	cCyan   = lipgloss.Color("86")
	cGreen  = lipgloss.Color("114")
	cYellow = lipgloss.Color("221")
	cRed    = lipgloss.Color("203")
	cDim    = lipgloss.Color("245")
	cPink   = lipgloss.Color("212")
	cText   = lipgloss.Color("252")

	brandStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("54")).Padding(0, 2)
	titleStyle   = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("98")).Padding(0, 2)
	headerStyle  = lipgloss.NewStyle().Bold(true).Foreground(cCyan)
	successStyle = lipgloss.NewStyle().Foreground(cGreen).Bold(true)
	warnStyle    = lipgloss.NewStyle().Foreground(cYellow)
	errStyle     = lipgloss.NewStyle().Foreground(cRed).Bold(true)
	dimStyle     = lipgloss.NewStyle().Foreground(cDim)
	accentStyle  = lipgloss.NewStyle().Foreground(cPurple).Bold(true)
	textStyle    = lipgloss.NewStyle().Foreground(cText)
	keyStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("231")).Background(lipgloss.Color("60")).Bold(true).Padding(0, 1)
	panelStyle   = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("98")).Padding(1, 3)
	detailStyle  = lipgloss.NewStyle().Border(lipgloss.NormalBorder(), true, false, false, false).BorderForeground(lipgloss.Color("60")).PaddingTop(1)
	askStyle     = lipgloss.NewStyle().Border(lipgloss.ThickBorder()).BorderForeground(cYellow).Padding(1, 2)
	selStyle     = lipgloss.NewStyle().Background(lipgloss.Color("98")).Foreground(lipgloss.Color("231")).Bold(true)
	occTheory    = lipgloss.NewStyle().Background(lipgloss.Color("29")).Foreground(lipgloss.Color("231"))
	occLab       = lipgloss.NewStyle().Background(lipgloss.Color("136")).Foreground(lipgloss.Color("231"))
	occCart      = lipgloss.NewStyle().Background(cPink).Foreground(lipgloss.Color("16")).Bold(true)
	occClash     = lipgloss.NewStyle().Background(cRed).Foreground(lipgloss.Color("231")).Bold(true)
	lunchStyle   = lipgloss.NewStyle().Foreground(cYellow)
	seatCol      = lipgloss.NewStyle().Width(10)
)

// ---------- frame ----------

func (m model) innerWidth() int {
	w := m.width - 10 // border + padding
	if w < 60 {
		w = 60
	}
	if w > 130 {
		w = 130
	}
	return w
}

// frame: brand + breadcrumb, the panel, then the key hints.
func (m model) frame(crumbs []string, body, hints string) string {
	var b strings.Builder
	b.WriteString(brandStyle.Render("◆ HÄYHÄ"))
	for i, c := range crumbs {
		if i == len(crumbs)-1 {
			b.WriteString(titleStyle.Render(c))
		} else {
			b.WriteString(dimStyle.Render("  " + c + "  ›"))
		}
	}
	b.WriteString("   " + m.statusLine() + "\n\n")
	b.WriteString(panelStyle.Width(m.innerWidth()+6).Render(strings.TrimRight(body, "\n")) + "\n")
	if m.busy != "" {
		b.WriteString("\n  " + m.spin.View() + " " + accentStyle.Render(m.busy) + "\n")
	}
	if m.note != "" {
		b.WriteString("\n  " + m.note + "\n")
	}
	if hints != "" && m.busy == "" {
		b.WriteString("\n  " + keyHints(hints))
	}
	return b.String()
}

func (m model) statusLine() string {
	var parts []string
	if u := strings.ToUpper(m.inputs[0].Value()); u != "" && m.step != stLogin {
		parts = append(parts, successStyle.Render("● ")+textStyle.Render(u))
	}
	if m.demo {
		parts = append(parts, warnStyle.Render("demo"))
	}
	if m.sniper != nil && m.sniper.Running() {
		parts = append(parts, accentStyle.Render(fmt.Sprintf("⌖ sniping %d", len(m.targets))))
	}
	if m.step != stLogin && !m.cfg.AllowDrop {
		parts = append(parts, dimStyle.Render("drops off"))
	}
	return strings.Join(parts, dimStyle.Render("  ·  "))
}

// keyHints renders "↑↓ move · enter choose" as key chips.
func keyHints(help string) string {
	var parts []string
	for _, item := range strings.Split(help, " · ") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		k, rest, _ := strings.Cut(item, " ")
		parts = append(parts, keyStyle.Render(k)+" "+dimStyle.Render(rest))
	}
	return strings.Join(parts, "   ")
}

// window returns the [start,end) slice of n items to show around cur.
func window(cur, n, rows int) (int, int) {
	if rows < 3 {
		rows = 3
	}
	start := 0
	if cur >= rows {
		start = cur - rows + 1
	}
	end := start + rows
	if end > n {
		end = n
	}
	return start, end
}

func (m model) rowsFor(reserved int) int {
	n := m.height - reserved
	if n < 5 {
		n = 5
	}
	return n
}

// menuList renders two-line items: a title and a dim description.
func menuList(items []menuItem, cur, width int) string {
	var b strings.Builder
	for i, it := range items {
		if i == cur {
			b.WriteString(selStyle.Render(" ❯ "+it.title+" ") + "\n")
		} else {
			b.WriteString(textStyle.Render("   "+it.title) + "\n")
		}
		if it.desc != "" {
			b.WriteString(dimStyle.Width(width).Render("     "+it.desc) + "\n")
		}
		if i < len(items)-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

func (m model) askBox(q string) string {
	return askStyle.Width(m.innerWidth()).Render(warnStyle.Render(q) + "\n\n" + keyHints("y yes · n no"))
}

// ---------- views ----------

func (m model) View() string {
	switch m.step {
	case stLogin:
		return m.viewLogin()
	case stHome:
		return m.viewHome()
	case stCats:
		return m.viewCats()
	case stCourses:
		return m.viewCourses()
	case stMine:
		return m.viewMine()
	case stSections:
		return m.viewSections()
	case stPreview:
		return m.viewPreview()
	case stConfirm:
		return m.viewConfirm()
	case stLive:
		return m.viewLive()
	case stResetPick:
		return m.viewResetPick()
	case stResetRun:
		return m.viewResetRun()
	case stOverview:
		return m.viewOverview()
	case stSettings:
		return m.viewSettings()
	case stLog:
		return m.viewLog()
	}
	return ""
}

func (m model) viewLogin() string {
	var b strings.Builder
	b.WriteString(headerStyle.Render("Log in to VTOP Add/Drop") + "\n\n")
	if m.preview != "" {
		b.WriteString(m.preview + "\n")
		if m.solved.Text != "" && m.solved.Confidence >= captcha.SubmitThreshold {
			b.WriteString(dimStyle.Render(fmt.Sprintf("captcha read automatically: %s", m.solved.Text)) + "\n")
		}
		b.WriteString("\n")
	}
	labels := []string{"Nick name", "Password", "Captcha"}
	for i, in := range m.inputs {
		p := "   "
		if i == m.focus {
			p = accentStyle.Render(" ❯ ")
		}
		b.WriteString(fmt.Sprintf("%s%s  %s\n\n", p, headerStyle.Render(fmt.Sprintf("%-10s", labels[i])), in.View()))
	}
	box := "[ ]"
	if m.remember {
		box = successStyle.Render("[x]")
	}
	b.WriteString("   " + box + textStyle.Render(" remember me") + dimStyle.Render("  (ctrl+s)") + "\n")
	b.WriteString(dimStyle.Render("   Leave the captcha empty and the app reads it itself.") + "\n")
	if m.loginErr != "" {
		b.WriteString("\n" + errStyle.Render("✗ "+m.loginErr) + "\n")
	}
	return m.frame([]string{"Log in"}, b.String(), "enter log in · tab next field · ctrl+r new captcha · esc quit")
}

func (m model) viewHome() string {
	var b strings.Builder
	b.WriteString(headerStyle.Render("What do you want to do?") + "\n\n")
	b.WriteString(menuList(m.menu(), m.cur, m.innerWidth()))
	if m.coursesErr != "" {
		b.WriteString("\n\n" + warnStyle.Render("Couldn't read your courses: "+m.coursesErr))
	} else if len(m.courses) > 0 {
		b.WriteString("\n\n" + dimStyle.Render(fmt.Sprintf("You're registered in %d courses.", len(m.courses))))
	}
	return m.frame([]string{"Home"}, b.String(), "↑↓ move · enter choose · q quit")
}

func (m model) viewCats() string {
	var b strings.Builder
	b.WriteString(headerStyle.Render("Which category is the course in?") + "\n\n")
	start, end := window(m.cur, len(m.cats), m.rowsFor(14))
	for i := start; i < end; i++ {
		c := m.cats[i]
		label := FirstNonEmpty(c.Label, c.Code)
		n := 0
		for _, h := range m.courses {
			if CategoryFor(h.CourseCat, m.cats) == c.Code {
				n++
			}
		}
		extra := ""
		if n > 0 {
			extra = dimStyle.Render(fmt.Sprintf("   you have %d here", n))
		}
		if i == m.cur {
			b.WriteString(selStyle.Render(" ❯ "+label+" ") + extra + "\n")
		} else {
			b.WriteString(textStyle.Render("   "+label) + extra + "\n")
		}
	}
	return m.frame([]string{"Get a seat", "Category"}, b.String(), "↑↓ move · enter choose · esc back")
}

func (m model) viewCourses() string {
	var b strings.Builder
	b.WriteString(headerStyle.Render("Which course?") + "   " + m.filter.View() + "\n\n")
	vis := m.visibleList()
	w := m.innerWidth()
	tw := w - 42
	if tw < 20 {
		tw = 20
	}
	b.WriteString(dimStyle.Render(fmt.Sprintf("   %-10s %-*s %-6s %-5s %s", "CODE", tw, "TITLE", "TYPE", "CR", "")) + "\n")
	start, end := window(m.cur, len(vis), m.rowsFor(24))
	for i := start; i < end; i++ {
		l := vis[i]
		mark := ""
		if m.heldCourse(l.Code) != nil {
			mark = successStyle.Render("● you have it")
		} else if _, ok := LastPeek(l.CourseID); ok {
			mark = dimStyle.Render("◌ read earlier")
		}
		line := fmt.Sprintf("%-10s %-*s %-6s %-5s", l.Code, tw, Trunc(l.Title, tw), l.Type, l.Credits)
		if i == m.cur {
			b.WriteString(selStyle.Render(" ❯ "+line+" ") + " " + mark + "\n")
		} else {
			b.WriteString("   " + textStyle.Render(line) + "  " + mark + "\n")
		}
	}
	if len(vis) == 0 && m.busy == "" {
		b.WriteString(dimStyle.Render("   no courses") + "\n")
	}
	if m.cur < len(vis) {
		l := vis[m.cur]
		var d strings.Builder
		d.WriteString(accentStyle.Render(l.Code) + "  " + textStyle.Render(l.Title) + "\n")
		d.WriteString(dimStyle.Render(fmt.Sprintf("%s credits · type %s · %s", orDash(l.Credits), orDash(l.Type), FirstNonEmpty(m.cat.Label, m.cat.Code))))
		if l.Coreq != "" {
			d.WriteString("\n" + dimStyle.Render("theory + lab ("+l.Coreq+"): the lab of the same teacher is picked for you"))
		}
		if h := m.heldCourse(l.Code); h != nil {
			d.WriteString("\n" + successStyle.Render(fmt.Sprintf("You have it: %s %s %s", h.Slot, h.Venue, h.Faculty)) + dimStyle.Render(" — enter shows its other sections"))
		}
		b.WriteString("\n" + detailStyle.Width(w).Render(d.String()))
	}
	return m.frame([]string{"Get a seat", FirstNonEmpty(m.cat.Label, m.cat.Code)}, b.String(), "type search · ↑↓ move · enter choose · esc back")
}

func (m model) viewMine() string {
	var b strings.Builder
	b.WriteString(headerStyle.Render("Which of your courses?") + "\n\n")
	list := m.mineList()
	for i, c := range list {
		line := fmt.Sprintf("%-10s %-30s %-14s %-9s %s", c.CourseCode, Trunc(c.CourseTitle, 30), c.Slot, c.Venue, Trunc(c.Faculty, 24))
		lab := ""
		if p := CoreqPartner(c.CourseCode, m.courses); p != nil {
			lab = dimStyle.Render("  + lab " + p.Slot)
		}
		if i == m.cur {
			b.WriteString(selStyle.Render(" ❯ "+line+" ") + lab + "\n")
		} else {
			b.WriteString("   " + textStyle.Render(line) + lab + "\n")
		}
	}
	if len(list) == 0 {
		b.WriteString(dimStyle.Render("   no courses loaded yet") + "\n")
	}
	if m.cur < len(list) {
		c := list[m.cur]
		how := "VTOP lets you move this one in place: you keep your seat until the switch happens."
		if CoreqPartner(c.CourseCode, m.courses) != nil || EmbeddedLab(c) != "" {
			how = "Theory + lab: VTOP won't move it in place. The app drops it for about a second at a time to look, and puts your class back unless the section you want has a seat."
		}
		b.WriteString("\n" + detailStyle.Width(m.innerWidth()).Render(dimStyle.Render(how)))
	}
	return m.frame([]string{"Change section", "Course"}, b.String(), "↑↓ move · enter choose · esc back")
}

func seatText(s Section) string {
	switch {
	case s.Full || (s.SeatsKnown && s.Seats <= 0):
		return errStyle.Render("full")
	case s.Seats > 0:
		return successStyle.Render(fmt.Sprintf("%d free", s.Seats))
	}
	return dimStyle.Render("?")
}

func (m model) viewSections() string {
	var b strings.Builder
	c := m.course
	crumbs := []string{"Get a seat", c.CourseCode}
	if m.held {
		crumbs = []string{"Change section", c.CourseCode}
	}
	b.WriteString(accentStyle.Render(c.CourseCode) + "  " + textStyle.Render(c.CourseTitle) + "\n")
	if m.held {
		b.WriteString(dimStyle.Render("You're in ") + successStyle.Render(c.Slot) + dimStyle.Render(" · "+c.Venue+" · "+c.Faculty) + "\n")
	}
	switch m.mode {
	case modeAdd:
		b.WriteString(dimStyle.Render("Tick the sections you'd take. The app registers the first one that has a seat (with the same teacher's lab when there is one).") + "\n")
	case modeModify:
		b.WriteString(dimStyle.Render("Tick the sections you'd move to. You keep your seat until VTOP switches you (one request, nothing dropped).") + "\n")
	case modeReseat:
		b.WriteString(dimStyle.Render("Tick the sections you'd move to. Each check drops your class for about a second and puts it back unless a ticked section has a seat.") + "\n")
	case modeCredits:
		b.WriteString(dimStyle.Render("Read by briefly dropping "+m.donor.CourseCode+". Tick one with a seat to swap it for "+m.donor.CourseCode+" now.") + "\n")
	}
	if !m.readAt.IsZero() {
		b.WriteString(warnStyle.Render(fmt.Sprintf("Seats as read at %s — r reads again.", m.readAt.Format("15:04:05"))) + "\n")
	}
	b.WriteString("\n")
	if m.ask != "" {
		b.WriteString(m.askBox(m.ask) + "\n")
		return m.frame(crumbs, b.String(), "")
	}
	if m.secErr != "" {
		b.WriteString(errStyle.Render(m.secErr) + "\n")
	}
	if len(m.rows) > 0 {
		b.WriteString(dimStyle.Render(fmt.Sprintf("       %-14s %-10s %-28s %-9s %s", "SLOT", "VENUE", "FACULTY", "SEATS", "")) + "\n")
		start, end := window(m.cur, len(m.rows), m.rowsFor(30))
		for i := start; i < end; i++ {
			r := m.rows[i]
			box := "[ ]"
			if m.ticked[i] {
				box = "[x]"
			}
			tag := ""
			switch {
			case r.You:
				tag = accentStyle.Render("◀ you")
			case r.Clash != "":
				tag = errStyle.Render("clashes " + r.Clash)
			case r.Swap != "":
				tag = warnStyle.Render("replaces " + r.Swap)
			case strings.Join(SplitSlot(r.Sec.Slot), "+") == strings.Join(SplitSlot(c.Slot), "+") && c.Slot != "":
				tag = successStyle.Render("same slot")
			}
			plain := fmt.Sprintf("%s  %-14s %-10s %-28s", box, r.Sec.Slot, r.Sec.Venue, Trunc(r.Sec.Faculty, 28))
			if i == m.cur {
				b.WriteString(selStyle.Render(" ❯ "+plain+" ") + " " + seatCol.Render(seatText(r.Sec)) + " " + tag + "\n")
			} else {
				st := textStyle
				if m.ticked[i] {
					st = successStyle
				} else if r.Clash != "" || r.You {
					st = dimStyle
				}
				b.WriteString("   " + st.Render(plain) + "  " + seatCol.Render(seatText(r.Sec)) + " " + tag + "\n")
			}
		}
		if m.cur < len(m.rows) {
			r := m.rows[m.cur]
			var d strings.Builder
			d.WriteString(textStyle.Render(fmt.Sprintf("%s · %s · %s", r.Sec.Slot, r.Sec.Venue, r.Sec.Faculty)) + "   " + seatText(r.Sec) + "\n")
			switch {
			case r.You:
				d.WriteString(dimStyle.Render("Your current section."))
			case r.Clash != "":
				d.WriteString(errStyle.Render("Clashes with " + r.Clash + ". Taking it would mean giving up more than one course, so it can't be picked."))
			case r.Swap != "":
				d.WriteString(warnStyle.Render("Same slot as your " + r.Swap + ". When a seat opens, " + r.Swap + " is dropped and this registered; if that fails " + r.Swap + " is put back."))
			case r.Sec.Full:
				d.WriteString(dimStyle.Render("Full right now. Tick it to wait for a seat."))
			default:
				d.WriteString(dimStyle.Render("Fits your timetable."))
			}
			if m.page != nil && m.page.NeedsLab() && !r.You {
				labs := m.page.LabsFor(r.Sec)
				switch {
				case r.Lab != nil:
					d.WriteString("\n" + successStyle.Render("Lab chosen: "+r.Lab.Slot+" · "+r.Lab.Venue))
				case len(labs) > 0:
					var ls []string
					for _, l := range labs {
						ls = append(ls, l.Slot)
					}
					d.WriteString("\n" + dimStyle.Render("Labs: "+strings.Join(ls, ", ")+" — enter to preview and pick one"))
				default:
					d.WriteString("\n" + dimStyle.Render("Theory + lab: the lab of "+TeacherOf(r.Sec.Faculty)+" is used (enter to preview)."))
				}
			}
			b.WriteString("\n" + detailStyle.Width(m.innerWidth()).Render(d.String()) + "\n")
		}
		if n := len(m.ticked); n > 0 {
			b.WriteString("\n" + successStyle.Render(fmt.Sprintf("%d ticked", n)) + dimStyle.Render(" — enter on any section previews it, then y starts with everything ticked"))
		}
	}
	for _, s := range m.jobSteps {
		b.WriteString("\n" + fmtStep(s))
	}
	hints := "↑↓ move · enter preview in timetable · space tick more · esc back"
	if m.mode == modeReseat || m.mode == modeCredits {
		hints += " · r read again"
	} else if len(m.rows) > 0 {
		hints += " · r refresh"
	}
	return m.frame(crumbs, b.String(), hints)
}

func (m model) viewConfirm() string {
	var b strings.Builder
	c := m.course
	b.WriteString(headerStyle.Render("Ready to start?") + "\n\n")
	b.WriteString(accentStyle.Render(c.CourseCode) + "  " + textStyle.Render(c.CourseTitle) + "\n\n")
	var idx []int
	for i := range m.ticked {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	swaps := map[string]bool{}
	for _, i := range idx {
		r := m.rows[i]
		b.WriteString("  " + successStyle.Render("✓ ") + textStyle.Render(fmt.Sprintf("%-14s %-10s %-28s", r.Sec.Slot, r.Sec.Venue, r.Sec.Faculty)) + "  " + seatText(r.Sec))
		if r.Swap != "" {
			b.WriteString(warnStyle.Render("  replaces " + r.Swap))
			swaps[r.Swap] = true
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
	var what string
	switch m.mode {
	case modeAdd:
		what = "The app checks every " + fmt.Sprintf("%.1fs", float64(m.cfg.PollMs)/1000) + " and registers the first ticked section that has a seat (stopping the rest)."
		for s := range swaps {
			what += "\n" + s + " is dropped only once the seat is confirmed, and put back if registering fails."
		}
		if len(swaps) > 0 && !m.cfg.AllowDrop {
			what += "\nDrops are off in Settings: for sections that replace a course you'll only get an alert."
		}
	case modeModify:
		what = "The app checks every " + fmt.Sprintf("%.1fs", float64(m.cfg.PollMs)/1000) + " and moves you to the first ticked section with a seat, in one request. Nothing is dropped."
	case modeReseat:
		every := m.cfg.ReseatSec
		if every < 5 {
			every = 20
		}
		what = fmt.Sprintf("Every %ds the app drops your class for about a second, looks, and takes a ticked section if it has a seat; otherwise your same class goes straight back. It stops if anything doesn't come back cleanly.", every)
		if !m.cfg.AllowDrop {
			what = "Drops are off in Settings, so this can't run. Turn them on first."
		}
	case modeCredits:
		what = "Right now: " + m.donor.CourseCode + " is dropped and the ticked section registered. If that fails, " + m.donor.CourseCode + " is re-registered in its same class."
	}
	b.WriteString(dimStyle.Width(m.innerWidth()).Render(what) + "\n\n")
	b.WriteString(keyHints("y start · n go back"))
	return m.frame([]string{"Confirm"}, b.String(), "")
}

func (m model) viewLive() string {
	var b strings.Builder
	running := m.sniper != nil && m.sniper.Running()
	switch {
	case running:
		b.WriteString(m.spin.View() + " " + headerStyle.Render("Sniping "+m.course.CourseCode) + dimStyle.Render(fmt.Sprintf("   running %s", time.Since(m.started).Round(time.Second))) + "\n\n")
	case m.liveOK:
		b.WriteString(successStyle.Render("✓ Done") + "\n\n" + successStyle.Render(m.liveMsg) + "\n\n")
	case m.liveDone:
		b.WriteString(errStyle.Render("Stopped") + "\n\n" + textStyle.Render(m.liveMsg) + "\n\n")
	}
	for _, t := range m.targets {
		key := t.CourseCode + "|" + t.SlotPref + "|" + t.FacultyPref + "|" + t.ClassID
		line := m.live[key]
		if line == "" {
			line = dimStyle.Render("starting…")
		} else if strings.Contains(line, "SEAT FREE") {
			line = successStyle.Render(line)
		} else {
			line = textStyle.Render(line)
		}
		b.WriteString(accentStyle.Render("⌖ "+t.Label) + "\n    " + line + "\n\n")
	}
	n := m.rowsFor(18 + 3*len(m.targets))
	logs := m.liveLog
	if len(logs) > n {
		logs = logs[len(logs)-n:]
	}
	for _, l := range logs {
		b.WriteString(l + "\n")
	}
	hints := "esc home (keeps running)"
	if running {
		hints = "x stop · " + hints
	} else {
		hints = "enter home"
	}
	return m.frame([]string{"Sniper"}, b.String(), hints)
}

func formatEvent(ev SniperEvent) string {
	t := dimStyle.Render(ev.At.Format("15:04:05"))
	switch ev.Level {
	case "ok":
		return t + " " + successStyle.Render(ev.Msg)
	case "warn":
		return t + " " + warnStyle.Render(ev.Msg)
	case "err":
		return t + " " + errStyle.Render(ev.Msg)
	}
	return t + " " + textStyle.Render(ev.Msg)
}

func (m model) methodFor(c Course) string {
	if CoreqPartner(c.CourseCode, m.courses) != nil || EmbeddedLab(c) != "" {
		if !m.cfg.AllowDrop {
			return dimStyle.Render("skipped: drops are off")
		}
		return warnStyle.Render("drop + re-add (with its lab)")
	}
	if c.CourseType == "SS" {
		return accentStyle.Render("switch away and back (never dropped)")
	}
	return accentStyle.Render("switch away and back") + dimStyle.Render(" · drop + re-add if no free section")
}

func (m model) viewResetPick() string {
	var b strings.Builder
	b.WriteString(headerStyle.Render("Which courses?") + "\n\n")
	list := m.mineList()
	for i, c := range list {
		box := "[ ]"
		if m.resetSel[c.CourseCode] {
			box = "[x]"
		}
		line := fmt.Sprintf("%s  %-10s %-26s %-14s", box, c.CourseCode, Trunc(c.CourseTitle, 26), c.Slot)
		if i == m.cur {
			b.WriteString(selStyle.Render(" ❯ "+line+" ") + " " + m.methodFor(c) + "\n")
		} else {
			st := textStyle
			if m.resetSel[c.CourseCode] {
				st = successStyle
			}
			b.WriteString("   " + st.Render(line) + "  " + m.methodFor(c) + "\n")
		}
	}
	b.WriteString("\n" + dimStyle.Width(m.innerWidth()).Render("One course at a time, so only one seat is ever open. Every course goes back into the same class; a snapshot is saved first, and it stops at the first course that doesn't come back cleanly."))
	if m.ask == "reset" {
		b.WriteString("\n\n" + m.askBox(fmt.Sprintf("Reset %d course(s) now?", len(m.resetList))))
		return m.frame([]string{"Reset attendance"}, b.String(), "")
	}
	return m.frame([]string{"Reset attendance"}, b.String(), "↑↓ move · space tick · a all · t today's classes · enter continue · esc back")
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
		took = dimStyle.Render("  " + s.Took.Round(time.Millisecond).String())
	}
	d := s.Detail
	if s.Status == "CRITICAL" {
		d = errStyle.Render(d)
	}
	return fmt.Sprintf("%s %-12s %s%s", icon, s.Step, d, took)
}

func (m model) viewResetRun() string {
	var b strings.Builder
	end := m.resetEnd
	if end.IsZero() {
		end = time.Now()
	}
	timer := fmt.Sprintf("⏱ %s", end.Sub(m.resetStart).Round(10*time.Millisecond))
	if m.opRunning {
		b.WriteString(m.spin.View() + " " + accentStyle.Render(timer) + dimStyle.Render("   working — keys are locked until it finishes") + "\n\n")
	} else {
		b.WriteString(accentStyle.Render(timer) + "\n\n")
	}
	steps := m.steps
	if n := m.rowsFor(14); len(steps) > n {
		steps = steps[len(steps)-n:]
	}
	for _, s := range steps {
		switch s.Step {
		case "course":
			if s.Status == "ok" {
				b.WriteString("\n" + headerStyle.Render("▸ "+s.Detail) + "\n")
				continue
			}
		case "seat free":
			b.WriteString("  " + lipgloss.NewStyle().Foreground(cPink).Bold(true).Render(fmt.Sprintf("⏱ seat open %s", s.Took.Round(time.Millisecond))) + "\n")
			continue
		case "total":
			b.WriteString("\n" + fmtStep(s) + "\n")
			continue
		}
		b.WriteString("  " + fmtStep(s) + "\n")
	}
	if !m.opRunning {
		if m.opErr != nil {
			b.WriteString("\n" + errStyle.Render("Ended with an error: "+m.opErr.Error()))
		} else {
			b.WriteString("\n" + successStyle.Render("✓ All done"))
		}
		return m.frame([]string{"Reset attendance"}, b.String(), "enter home")
	}
	return m.frame([]string{"Reset attendance"}, b.String(), "")
}

func (m model) viewOverview() string {
	var b strings.Builder
	b.WriteString(headerStyle.Render("Your courses") + "\n\n")
	b.WriteString(dimStyle.Render(fmt.Sprintf("   %-10s %-32s %-5s %-14s %-9s %s", "CODE", "TITLE", "TYPE", "SLOT", "VENUE", "FACULTY")) + "\n")
	for _, c := range m.courses {
		b.WriteString("   " + textStyle.Render(fmt.Sprintf("%-10s %-32s %-5s %-14s %-9s %s", c.CourseCode, Trunc(c.CourseTitle, 32), c.CourseType, c.Slot, c.Venue, Trunc(c.Faculty, 30))) + "\n")
	}
	if m.coursesErr != "" {
		b.WriteString("\n" + errStyle.Render(m.coursesErr) + "\n")
	}
	b.WriteString("\n" + renderTimetable(m.courses, nil, m.innerWidth()))
	return m.frame([]string{"My courses"}, b.String(), "esc back")
}

func (m model) viewSettings() string {
	var b strings.Builder
	b.WriteString(headerStyle.Render("Settings") + "\n\n")
	b.WriteString(menuList(m.settingsItems(), m.cur, m.innerWidth()))
	return m.frame([]string{"Settings"}, b.String(), "↑↓ move · enter change · esc back")
}

func (m model) viewLog() string {
	var b strings.Builder
	for _, l := range m.logs.Tail(m.rowsFor(10)) {
		b.WriteString(dimStyle.Render(l) + "\n")
	}
	return m.frame([]string{"Settings", "Log"}, b.String(), "esc back")
}

func orDash(s string) string {
	if s == "" {
		return "?"
	}
	return s
}

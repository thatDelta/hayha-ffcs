package main

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Browse: categories → courses → sections (read-only), with add / swap /
// watch / cart actions on a chosen section. The cart only changes the
// timetable preview; nothing is sent for it.

type catsMsg struct{ cats []Category }
type listMsg struct {
	list []ListedCourse
	err  error
}
type selectMsg struct {
	page *CoursePage
	err  error
}
type actionMsg struct {
	ok    bool
	msg   string
	steps []OpStep
}

func catsCmd(c *Client, demo bool) tea.Cmd {
	return func() tea.Msg {
		cats := []Category(nil)
		if !demo {
			cats = c.Categories()
		}
		if len(cats) == 0 {
			cats = builtinCategories()
		}
		return catsMsg{cats: cats}
	}
}

func listCmd(c *Client, code string, demo bool) tea.Cmd {
	return func() tea.Msg {
		if demo {
			return listMsg{list: []ListedCourse{
				{CourseID: "CH_BCSE417L_00110", Code: "BCSE417L", Title: "Machine Vision", Type: "TH", Credits: "3.0", Coreq: "BCSE417P", Status: "Proceed"},
				{CourseID: "CH_BCSE427L_00100", Code: "BCSE427L", Title: "Cognitive Robotics", Type: "TH", Credits: "2.0", Coreq: "BCSE427P", Status: "Proceed"},
			}}
		}
		var l []ListedCourse
		var err error
		c.shared(func() { l, err = c.CourseList(code) })
		return listMsg{list: l, err: err}
	}
}

func selectCmd(c *Client, sec Section) tea.Cmd {
	return func() tea.Msg {
		var p *CoursePage
		var err error
		c.shared(func() { p, err = c.SelectTheory(sec) })
		return selectMsg{page: p, err: err}
	}
}

// addCmd registers theory (+lab) from the selected page — one request, like
// the Register button. Never drops anything.
func addCmd(c *Client, page, sel *CoursePage, th Section, lab *Section) tea.Cmd {
	return func() tea.Msg {
		var res RegisterResult
		var err error
		c.exclusive(func() {
			p := page
			if sel != nil && lab != nil {
				p = sel
			}
			res, err = c.RegisterForm(firstNonEmpty(p.RegisterURL, c.ep.Register), p.RegisterForm(th, lab))
		})
		switch {
		case err != nil:
			return actionMsg{msg: err.Error()}
		case res.OK && !res.Already:
			return actionMsg{ok: true, msg: "registered — " + res.Msg + " (" + res.Took.Round(time.Millisecond).String() + ")"}
		}
		return actionMsg{msg: "portal: " + res.Msg}
	}
}

func swapCmd(c *Client, op SwapOp) tea.Cmd {
	return func() tea.Msg {
		var steps []OpStep
		err := op.Run(c, func(s OpStep) { steps = append(steps, s) })
		if err != nil {
			return actionMsg{msg: err.Error(), steps: steps}
		}
		return actionMsg{ok: true, msg: "swapped — " + op.Out.CourseCode + " → " + op.Target.Hidden["courseCodehid"], steps: steps}
	}
}

// ---------- keys ----------

func (m model) openBrowse() (tea.Model, tea.Cmd) {
	m.screen = screenBrowseCats
	if len(m.cats) == 0 {
		m.busy = "loading categories…"
		return m, catsCmd(m.client, m.demo)
	}
	return m, nil
}

func (m model) keyBrowseCats(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "esc", "b", "q":
		m.screen = screenHome
	case "up", "k":
		if m.catCur > 0 {
			m.catCur--
		}
	case "down", "j":
		if m.catCur < len(m.cats)-1 {
			m.catCur++
		}
	case "enter", " ":
		if m.catCur < len(m.cats) {
			m.listCat = m.cats[m.catCur]
			m.list, m.listErr, m.listCur = nil, "", 0
			m.listFilter.SetValue("")
			m.listFilter.Focus()
			m.screen = screenBrowseList
			m.busy = "loading " + m.listCat.Code + " courses…"
			return m, listCmd(m.client, m.listCat.Code, m.demo)
		}
	}
	return m, nil
}

func (m model) visibleList() []ListedCourse {
	f := strings.ToUpper(strings.TrimSpace(m.listFilter.Value()))
	if f == "" {
		return m.list
	}
	var out []ListedCourse
	for _, l := range m.list {
		if strings.Contains(strings.ToUpper(l.Code+" "+l.Title), f) {
			out = append(out, l)
		}
	}
	return out
}

func (m model) keyBrowseList(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	vis := m.visibleList()
	if m.peekAsk != "" {
		m.peekAsk = ""
		if k.String() != "Y" && k.String() != "y" {
			m.peekLines = []string{dimStyle.Render("peek cancelled")}
			return m, nil
		}
		m.busy = "peeking…"
		return m, peekCmd(m.client, PeekOp{Held: m.peekDonor, Registered: m.courses, Targets: m.peekTargets(), AllowDrop: m.cfg.AllowDrop && !m.demo})
	}
	switch k.String() {
	case "esc":
		m.screen = screenBrowseCats
		return m, nil
	case "up":
		if m.listCur > 0 {
			m.listCur--
		}
		return m, nil
	case "down":
		if m.listCur < len(vis)-1 {
			m.listCur++
		}
		return m, nil
	case "tab":
		if m.listCur < len(vis) {
			if m.listMark == nil {
				m.listMark = map[string]bool{}
			}
			id := vis[m.listCur].CourseID
			m.listMark[id] = !m.listMark[id]
			if m.listCur < len(vis)-1 {
				m.listCur++
			}
		}
		return m, nil
	case "ctrl+p":
		return m.startPeek()
	case "ctrl+r":
		m.busy = "reloading…"
		return m, listCmd(m.client, m.listCat.Code, m.demo)
	case "enter":
		if m.listCur < len(vis) {
			l := vis[m.listCur]
			for _, h := range m.courses {
				if h.CourseCode == l.Code {
					m.secBack = screenBrowseList
					return m.openSections(h, true)
				}
			}
			m.secBack = screenBrowseList
			return m.openSections(Course{CourseCode: l.Code, CourseTitle: l.Title, CourseType: l.Type, CourseID: l.CourseID, CourseCat: m.listCat.Label}, false)
		}
		return m, nil
	}
	var cmd tea.Cmd
	before := m.listFilter.Value()
	m.listFilter, cmd = m.listFilter.Update(k)
	if m.listFilter.Value() != before {
		m.listCur = 0
	}
	return m, cmd
}

// chosen returns the selected theory section (full, with radio attrs) and lab.
func (m model) chosen() (*Section, *Section) {
	if m.secPage == nil || m.secTheory == "" {
		return nil, nil
	}
	th := m.secPage.FindClass(m.secTheory)
	if m.secSel != nil {
		if t := m.secSel.FindClass(m.secTheory); t != nil {
			th = t
		}
	}
	var lab *Section
	if m.secSel != nil && m.secLabCur < len(m.secSel.Labs) {
		lab = &m.secSel.Labs[m.secLabCur]
	}
	return th, lab
}

// pickSlots joins theory and lab slots for clash checks / the cart.
func pickSlots(th, lab *Section) string {
	s := th.Slot
	if lab != nil && lab.Slot != "" {
		s += "+" + lab.Slot
	}
	return s
}

// keyPicked handles the action stage after a theory section was chosen.
func (m model) keyPicked(key string) (tea.Model, tea.Cmd) {
	th, lab := m.chosen()
	if th == nil {
		m.secTheory = ""
		return m, nil
	}
	needLab := m.secPage.needsLab()
	if m.secAction != "" {
		act := m.secAction
		m.secAction = ""
		if key != "Y" {
			m.secMsg = dimStyle.Render("cancelled")
			return m, nil
		}
		switch act {
		case "add":
			m.busy = "registering…"
			return m, addCmd(m.client, m.secPage, m.secSel, *th, lab)
		case "swap":
			out := m.swapOutFor(th, lab)
			if out == nil {
				return m, nil
			}
			labClass := ""
			if lab != nil {
				labClass = bareClassID(lab.ClassID)
			}
			op := SwapOp{Out: *out, Registered: m.courses, Target: m.secPage, Theory: *th, AllowDrop: m.cfg.AllowDrop,
				LabOK: func(l Section) bool { return labClass == "" || bareClassID(l.ClassID) == labClass }}
			m.busy = "swapping…"
			return m, swapCmd(m.client, op)
		}
		return m, nil
	}
	switch key {
	case "esc":
		m.secTheory, m.secSel, m.secMsg = "", nil, ""
		return m, nil
	case "up":
		if m.secLabCur > 0 {
			m.secLabCur--
		}
	case "down":
		if m.secSel != nil && m.secLabCur < len(m.secSel.Labs)-1 {
			m.secLabCur++
		}
	case "a", "x":
		if m.demo {
			m.secMsg = warnStyle.Render("demo mode: nothing is sent")
			return m, nil
		}
		if needLab && lab == nil {
			m.secMsg = warnStyle.Render("pick a lab first")
			return m, nil
		}
		if th.Seats <= 0 || (lab != nil && lab.Seats <= 0) {
			m.secMsg = warnStyle.Render("no free seat right now — w watches it and grabs it when one opens")
			return m, nil
		}
		cl := clashesWith(pickSlots(th, lab), m.secCourse.CourseCode, m.courses)
		if key == "a" {
			if len(cl) > 0 {
				m.secMsg = warnStyle.Render("clashes with " + strings.Join(cl, ", ") + " — use x to swap, or c to preview in the cart")
				return m, nil
			}
			m.secAction = "add"
			return m, nil
		}
		if len(cl) == 0 {
			m.secMsg = dimStyle.Render("no clash — use a to add it directly")
			return m, nil
		}
		if m.swapOutFor(th, lab) == nil {
			m.secMsg = warnStyle.Render("clashes with " + strings.Join(cl, ", ") + " — a swap can give up only one course (and its lab)")
			return m, nil
		}
		if !m.cfg.AllowDrop {
			m.secMsg = warnStyle.Render("swapping drops a course: press D on the menu to turn drops on")
			return m, nil
		}
		m.secAction = "swap"
	case "c":
		// the preview drops what a swap would give up; any other clash shows red
		item := cartItem{Course: Course{CourseCode: m.secCourse.CourseCode, CourseTitle: m.secCourse.CourseTitle, Slot: pickSlots(th, lab), Venue: th.Venue, Faculty: th.Faculty}}
		if out := m.swapOutFor(th, lab); out != nil {
			item.Replaces = []string{out.CourseCode}
			if p := coreqPartner(out.CourseCode, m.courses); p != nil {
				item.Replaces = append(item.Replaces, p.CourseCode)
			}
		}
		m.cart = append(m.cartWithout(item.Course.CourseCode), item)
		m.secMsg = successStyle.Render(fmt.Sprintf("◆ added to cart (%d) — Timetable shows the preview", len(m.cart)))
	case "w":
		t := SnipeTarget{CourseCode: m.secCourse.CourseCode, CourseID: m.secCourse.CourseID, ClassID: th.ClassID, SlotPref: th.Slot,
			Label: th.Slot + " · " + th.Venue + " · " + th.Faculty}
		if lab != nil {
			t.LabClassID, t.LabSlotPref = lab.ClassID, splitSlot(lab.Slot)[0]
			t.Label += " + lab " + lab.Slot
		}
		if out := m.swapOutFor(th, lab); out != nil {
			t.SwapOut = out.CourseCode
		}
		m.queueTarget(t)
		m.secMsg = successStyle.Render(fmt.Sprintf("⌖ added to the sniper list (%d) — add more, then Sniper → enter starts them all", len(m.queue)))
	}
	return m, nil
}

// swapOutFor returns the one held course a swap would give up (all clashes
// must belong to it and its co-requisite partner).
func (m model) swapOutFor(th, lab *Section) *Course {
	cl := clashesWith(pickSlots(th, lab), m.secCourse.CourseCode, m.courses)
	if len(cl) == 0 {
		return nil
	}
	var out *Course
	for i := range m.courses {
		if m.courses[i].CourseCode == cl[0] {
			out = &m.courses[i]
		}
	}
	if out == nil {
		return nil
	}
	for _, code := range cl[1:] {
		if code != out.CourseCode && (coreqPartner(out.CourseCode, m.courses) == nil || coreqPartner(out.CourseCode, m.courses).CourseCode != code) {
			return nil
		}
	}
	return out
}

func (m model) cartWithout(code string) []cartItem {
	var out []cartItem
	for _, it := range m.cart {
		if it.Course.CourseCode != code {
			out = append(out, it)
		}
	}
	return out
}

// ---------- views ----------

func (m model) viewBrowseCats() string {
	var b strings.Builder
	b.WriteString(header("Browse · categories", "↑↓ move  enter open  esc back"))
	if len(m.cats) == 0 {
		b.WriteString(dimStyle.Render("loading…"))
		return b.String()
	}
	for i, c := range m.cats {
		line := fmt.Sprintf(" %-8s %s ", c.Code, firstNonEmpty(c.Label, "—"))
		if i == m.catCur {
			b.WriteString(selStyle.Render("▸"+line) + "\n")
		} else {
			b.WriteString(" " + accentStyle.Render(fmt.Sprintf("%-8s", c.Code)) + " " + firstNonEmpty(c.Label, dimStyle.Render("—")) + "\n")
		}
	}
	return b.String()
}

func (m model) viewBrowseList() string {
	var b strings.Builder
	b.WriteString(header("Browse · "+firstNonEmpty(m.listCat.Label, m.listCat.Code), "type to filter  ↑↓ move  enter sections  tab mark  ctrl+p quick-peek  ctrl+r reload  esc back"))
	b.WriteString(headerStyle.Render("⌕ ") + m.listFilter.View() + "\n\n")
	if m.listErr != "" {
		b.WriteString(errStyle.Render("✗ "+m.listErr) + "\n")
	}
	vis := m.visibleList()
	held := map[string]bool{}
	for _, c := range m.courses {
		held[c.CourseCode] = true
	}
	b.WriteString(headerStyle.Render(fmt.Sprintf("  %-9s %-38s %-4s %-5s %-9s", "CODE", "TITLE", "TYPE", "CR", "CO-REQ")) + "\n")
	n := m.height - 14
	if n < 8 {
		n = 8
	}
	start := 0
	if m.listCur >= n {
		start = m.listCur - n + 1
	}
	for i := start; i < len(vis) && i < start+n; i++ {
		l := vis[i]
		title := l.Title
		if len([]rune(title)) > 38 {
			title = string([]rune(title)[:37]) + "…"
		}
		mark := "  "
		if held[l.Code] {
			mark = successStyle.Render("● ")
		} else if m.listMark[l.CourseID] {
			mark = accentStyle.Render("◆ ")
		} else if _, ok := lastPeek(l.CourseID); ok {
			mark = dimStyle.Render("◌ ")
		}
		line := fmt.Sprintf("%-9s %-38s %-4s %-5s %-9s", l.Code, title, l.Type, l.Credits, l.Coreq)
		if i == m.listCur {
			b.WriteString(selStyle.Render("▸ "+line) + "\n")
		} else {
			b.WriteString(mark + line + "\n")
		}
	}
	if len(vis) == 0 && m.busy == "" {
		b.WriteString(dimStyle.Render("  no courses") + "\n")
	}
	b.WriteString("\n" + dimStyle.Render(fmt.Sprintf("%d courses  ", len(vis))) + successStyle.Render("●") + dimStyle.Render(" = you hold it"))
	b.WriteString(dimStyle.Render("   ") + accentStyle.Render("◆") + dimStyle.Render(" marked   ◌ peeked"))
	if m.peekAsk != "" {
		b.WriteString("\n\n" + errStyle.Render(m.peekAsk))
	}
	for _, l := range m.peekLines {
		b.WriteString("\n" + l)
	}
	return b.String()
}

// viewPicked renders the chosen theory section, its compatible labs and the actions.
func (m model) viewPicked() string {
	var b strings.Builder
	th, lab := m.chosen()
	if th == nil {
		return ""
	}
	cl := clashesWith(pickSlots(th, lab), m.secCourse.CourseCode, m.courses)
	b.WriteString(boxStyle.Render(fmt.Sprintf("%s  %s  %s  %s\n%s",
		accentStyle.Render("THEORY"), th.Slot, th.Venue, th.Faculty, seatBadge(th.Seats))) + "\n")
	if m.secPage.needsLab() {
		b.WriteString(headerStyle.Render("compatible labs") + "\n")
		if m.secSel == nil {
			b.WriteString(dimStyle.Render("  loading…") + "\n")
		} else if len(m.secSel.Labs) == 0 {
			b.WriteString(warnStyle.Render("  none listed") + "\n")
		}
		if m.secSel != nil {
			for i, l := range m.secSel.Labs {
				tag := ""
				if c := clashesWith(l.Slot, m.secCourse.CourseCode, m.courses); len(c) > 0 {
					tag = warnStyle.Render(" ⚠ " + strings.Join(c, ","))
				}
				line := fmt.Sprintf("  %-10s %-9s %-24s %s", l.Slot, l.Venue, trunc(l.Faculty, 24), seatBadge(l.Seats))
				if i == m.secLabCur {
					line = selStyle.Render("▸" + line[1:])
				}
				b.WriteString(line + tag + "\n")
			}
		}
	}
	b.WriteString("\n")
	switch {
	case len(cl) == 0:
		b.WriteString(successStyle.Render("✓ fits your timetable") + "\n")
	default:
		b.WriteString(warnStyle.Render("⚠ clashes with "+strings.Join(cl, ", ")) + "\n")
	}
	if m.secMsg != "" {
		b.WriteString(m.secMsg + "\n")
	}
	switch m.secAction {
	case "add":
		b.WriteString(errStyle.Render(fmt.Sprintf("Register %s %s now? Y to confirm, any other key cancels.", m.secCourse.CourseCode, pickSlots(th, lab))))
		return b.String()
	case "swap":
		out := m.swapOutFor(th, lab)
		b.WriteString(errStyle.Render(fmt.Sprintf("Drop %s and take %s %s? It re-checks the seat first and restores %s if it fails. Y to confirm.", out.CourseCode, m.secCourse.CourseCode, pickSlots(th, lab), out.CourseCode)))
		return b.String()
	}
	b.WriteString(keyHints("a add (no drop)  x swap (drops the clashing course)  w add-to-sniper  c add to cart  ↑↓ lab  esc back"))
	return b.String()
}

func seatBadge(n int) string {
	switch {
	case n <= 0:
		return errStyle.Render("● full")
	case n <= 3:
		return warnStyle.Render(fmt.Sprintf("● %d free", n))
	}
	return successStyle.Render(fmt.Sprintf("● %d free", n))
}

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// queueTarget adds t to the sniper list (same section twice is ignored).
func (m *model) queueTarget(t SnipeTarget) {
	for _, q := range m.queue {
		if q.CourseCode == t.CourseCode && bareClassID(q.ClassID) == bareClassID(t.ClassID) && bareClassID(q.LabClassID) == bareClassID(t.LabClassID) && q.SlotPref == t.SlotPref && q.FacultyPref == t.FacultyPref {
			return
		}
	}
	m.queue = append(m.queue, t)
}

type peekMsg struct {
	steps []OpStep
	err   string
}

func peekCmd(c *Client, op PeekOp) tea.Cmd {
	return func() tea.Msg {
		var steps []OpStep
		err := op.Run(c, func(s OpStep) { steps = append(steps, s) })
		return peekMsg{steps: steps, err: errString(err)}
	}
}

// peekTargets: the marked courses (or the highlighted one), never one you hold.
func (m model) peekTargets() []ListedCourse {
	held := map[string]bool{}
	for _, c := range m.courses {
		held[c.CourseCode] = true
	}
	var out []ListedCourse
	for _, l := range m.list {
		if m.listMark[l.CourseID] && !held[l.Code] {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		if vis := m.visibleList(); m.listCur < len(vis) && !held[vis[m.listCur].Code] {
			out = append(out, vis[m.listCur])
		}
	}
	return out
}

func (m model) startPeek() (tea.Model, tea.Cmd) {
	m.peekLines = nil
	targets := m.peekTargets()
	if len(targets) == 0 {
		m.peekLines = []string{warnStyle.Render("mark courses you don't hold with tab first")}
		return m, nil
	}
	donor, ok := peekDonor(m.client, m.listCat.Code, m.courses)
	if !ok {
		m.peekLines = []string{warnStyle.Render("you hold no course in this category, so nothing is blocked here — enter opens sections normally")}
		return m, nil
	}
	if !m.cfg.AllowDrop || m.demo {
		m.peekLines = []string{warnStyle.Render("a peek drops " + donor.CourseCode + " for a moment: press D on the menu to turn drops on")}
		return m, nil
	}
	if len(targets) > peekMax {
		targets = targets[:peekMax]
	}
	var codes []string
	for _, t := range targets {
		codes = append(codes, t.Code)
	}
	m.peekDonor = donor
	m.peekAsk = fmt.Sprintf("Quick-peek: drop %s (%s), read %s, then re-register %s in the same class.\nYour seat is open for roughly %.1f–%.1f s. Y to go, any other key cancels.",
		donor.CourseCode, donor.Slot, strings.Join(codes, ", "), donor.CourseCode,
		0.3+0.1*float64(len(targets)), 2.0+0.2*float64(len(targets)))
	return m, nil
}

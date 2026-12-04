package tui

import (
	"errors"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/thatDelta/hayha-ffcs/internal/captcha"
	. "github.com/thatDelta/hayha-ffcs/internal/vtop"
)

// ---------- messages ----------

type captchaMsg struct {
	src    string
	solved captcha.Result
	err    error
}
type loginMsg struct{ err error }
type coursesMsg struct {
	courses []Course
	err     error
}
type catsMsg struct{ cats []Category }
type listMsg struct {
	list []ListedCourse
	err  error
}

// secMsg: a course's sections — the Modify screen (a course you hold), the
// course page (one you don't), or a page read during a brief drop (readAt).
type secMsg struct {
	page    *CoursePage
	mod     *ModifyPage
	err     error
	readAt  time.Time
	refused bool // you hold it and VTOP refused Modify (theory+lab)
}

// jobMsg: a one-shot drop job finished (peek-own, peek-cat, swap).
type jobMsg struct {
	kind  string
	steps []OpStep
	page  *CoursePage
	err   string
}

// labsMsg: the labs VTOP lists for a theory section (read-only select).
type labsMsg struct {
	theory string
	labs   []Section
	err    error
}

func labsCmd(c *Client, theory Section, demo bool) tea.Cmd {
	return func() tea.Msg {
		if demo {
			return labsMsg{theory: theory.ClassID, labs: []Section{
				{ClassID: "GEN/CH2026279909001", Slot: "L31+L32", Venue: "AB1-313", Faculty: theory.Faculty, Seats: 2, SeatsKnown: true},
				{ClassID: "GEN/CH2026279909002", Slot: "L45+L46", Venue: "AB1-208", Faculty: theory.Faculty, Seats: 0, SeatsKnown: true},
			}}
		}
		var sel *CoursePage
		var err error
		c.Shared(func() { sel, err = c.SelectTheory(theory) })
		if err != nil {
			return labsMsg{theory: theory.ClassID, err: err}
		}
		return labsMsg{theory: theory.ClassID, labs: sel.Labs}
	}
}

type opStepMsg OpStep
type opDoneMsg struct{ err error }
type sniperMsg SniperEvent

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
		res, _ := captcha.Solve(src)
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
		var cs []Course
		var err error
		c.Shared(func() { cs, _, err = c.RegisteredCourses() })
		return coursesMsg{courses: cs, err: err}
	}
}

func catsCmd(c *Client, demo bool) tea.Cmd {
	return func() tea.Msg {
		var cats []Category
		if !demo {
			cats = c.Categories()
		}
		if len(cats) == 0 {
			cats = BuiltinCategories()
		}
		return catsMsg{cats: cats}
	}
}

func listCmd(c *Client, code string, demo bool) tea.Cmd {
	return func() tea.Msg {
		if demo {
			return listMsg{list: []ListedCourse{
				{CourseID: "CH_BCSE417L_00110", Code: "BCSE417L", Title: "Machine Vision", Type: "TH", Credits: "3.0", Coreq: "BCSE417P"},
				{CourseID: "CH_BCSE427L_00100", Code: "BCSE427L", Title: "Cognitive Robotics", Type: "TH", Credits: "2.0", Coreq: "BCSE427P"},
				{CourseID: "CH_BMGT102L_00100", Code: "BMGT102L", Title: "Business Management", Type: "TH", Credits: "3.0"},
			}}
		}
		var l []ListedCourse
		var err error
		c.Shared(func() { l, err = c.CourseList(code) })
		return listMsg{list: l, err: err}
	}
}

func sectionsCmd(c *Client, course Course, held bool, demo bool) tea.Cmd {
	return func() tea.Msg {
		if demo {
			if held {
				return secMsg{mod: demoModify(course)}
			}
			return secMsg{page: demoPage(course)}
		}
		if held {
			var mod *ModifyPage
			var err error
			c.Shared(func() { mod, err = c.ModifyPage(course) })
			if err != nil && mod != nil { // VTOP refused Modify
				if r, ok := LastPeek(course.CourseID); ok && time.Since(r.At) < 10*time.Minute {
					return secMsg{page: r.Page, readAt: r.At, refused: true}
				}
				return secMsg{mod: mod, err: err, refused: true}
			}
			return secMsg{mod: mod, err: err}
		}
		id := FirstNonEmpty(course.CourseID, DefaultCourseID(course.CourseCode))
		var p *CoursePage
		var err error
		c.Shared(func() { p, err = c.CoursePage(id) })
		if err != nil && IsCreditsDone(err.Error()) {
			if r, ok := LastPeek(id); ok && time.Since(r.At) < 10*time.Minute {
				return secMsg{page: r.Page, readAt: r.At}
			}
		}
		return secMsg{page: p, err: err}
	}
}

// peekOwnCmd reads a held course's sections through a brief drop; your
// class is re-registered (ReseatOp with no target).
func peekOwnCmd(c *Client, course Course, held []Course, labsFirst []string) tea.Cmd {
	return func() tea.Msg {
		var steps []OpStep
		_, page, err := ReseatOp{Held: course, Registered: held, AllowDrop: true, ReadLabs: labsFirst}.Run(c, func(s OpStep) { steps = append(steps, s) })
		return jobMsg{kind: "peek-own", steps: steps, page: page, err: errString(err)}
	}
}

// peekCatCmd reads a course in a credits-complete category by briefly
// dropping donor (quick-peek).
func peekCatCmd(c *Client, donor Course, held []Course, target ListedCourse) tea.Cmd {
	return func() tea.Msg {
		var steps []OpStep
		err := PeekOp{Held: donor, Registered: held, Targets: []ListedCourse{target}, AllowDrop: true}.Run(c, func(s OpStep) { steps = append(steps, s) })
		var page *CoursePage
		if r, ok := LastPeek(target.CourseID); ok && time.Since(r.At) < time.Minute {
			page = r.Page
		}
		return jobMsg{kind: "peek-cat", steps: steps, page: page, err: errString(err)}
	}
}

func swapNowCmd(c *Client, op SwapOp) tea.Cmd {
	return func() tea.Msg {
		var steps []OpStep
		err := op.Run(c, func(s OpStep) { steps = append(steps, s) })
		return jobMsg{kind: "swap", steps: steps, err: errString(err)}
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

// demoPage fakes a course page for --demo.
func demoPage(c Course) *CoursePage {
	p := &CoursePage{Hidden: map[string]string{"crCourseStatus": "1"}, CourseTypes: []string{"TH", "LO"}}
	for i, r := range []struct {
		slot, venue, fac string
		seats            int
	}{{"C2+TC2", "AB3-604", "SK AYESHA", 0}, {"C1+TC1", "AB3-603", "RAJARAJESWARI S", 3}, {"E2+TE2", "AB1-702", "JOHN DOE", 1}, {"A1+TA1", "AB1-701", "JANE ROE", 0}} {
		s := Section{ClassID: "GEN/CH2026279900" + string(rune('1'+i)), Slot: r.slot, Venue: r.venue, Faculty: r.fac, Seats: r.seats, SeatsKnown: true}
		if r.seats == 0 && i == 3 {
			s.ClassID, s.Full = "", true
		}
		p.Theory = append(p.Theory, s)
	}
	return p
}

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Attendance reset = drop a held course and immediately re-register the SAME
// class. Safety model:
//
//  1. Preflight proves we can identify the class: courseId and classId come
//     straight from the View/Modify page's own buttons.
//  2. While you hold a course the portal hides its sections, so the exact
//     re-register request can only be built after the drop. We therefore do
//     what the browser does: drop → reload the course page → find your
//     classId → send the Register button's exact request. Retries are tight
//     (30 ms) for 8 s; resending to a class you already hold is harmless.
//  3. A snapshot is saved before anything is sent; the result is verified
//     against the registered list.
//  4. Dropping is OFF until allow_drop is set in the config — the AddDrop
//     delete flow (and what it does to a co-requisite lab) must be confirmed
//     first. Courses whose co-requisite partner you also hold are refused.

func snapshotDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "vtop-snapshots"
	}
	return filepath.Join(home, ".vtop-sniper", "snapshots")
}

type snapshot struct {
	Time       time.Time `json:"time"`
	Action     string    `json:"action"`
	Course     Course    `json:"course"`
	Registered []Course  `json:"registered"`
}

func writeSnapshot(s snapshot) (string, error) {
	dir := snapshotDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	p := filepath.Join(dir, s.Time.Format("20060102-150405")+"-"+s.Course.CourseCode+".json")
	b, _ := json.MarshalIndent(s, "", "  ")
	return p, os.WriteFile(p, b, 0600)
}

// coreqPartner returns the held L/P partner of code (BCSE307L ↔ BCSE307P).
func coreqPartner(code string, held []Course) *Course {
	if len(code) < 2 {
		return nil
	}
	base, last := code[:len(code)-1], code[len(code)-1]
	var other byte
	switch last {
	case 'L':
		other = 'P'
	case 'P':
		other = 'L'
	default:
		return nil
	}
	for i := range held {
		if held[i].CourseCode == base+string(other) {
			return &held[i]
		}
	}
	return nil
}

type DropOp struct {
	// AfterDrop runs once the portal confirms the drop, before the re-add
	// (quick-peek reads blocked course pages here). Keep it short: the seat
	// is open while it runs.
	AfterDrop func(emit func(OpStep))
	Held       Course
	Registered []Course
	AllowDrop  bool
	DryRun     bool
}

// target maps the held course to what the portal actually drops and
// re-registers. Deleting a theory course also deletes its co-requisite lab
// (confirmed by the user), and both come back in one register request with
// the theory selected, so a lab is handled through its theory partner.
func (op DropOp) target() (th Course, lab *Course) {
	h := op.Held
	p := coreqPartner(h.CourseCode, op.Registered)
	if p == nil {
		return h, nil
	}
	if strings.HasSuffix(h.CourseCode, "P") {
		l := h
		return *p, &l
	}
	l := *p
	return h, &l
}

func (op DropOp) Preflight() error {
	th, lab := op.target()
	if th.CourseID == "" || len(th.ClassIDs) == 0 {
		return fmt.Errorf("%s: courseId/classId not found on View/Modify — can't identify your class", th.CourseCode)
	}
	if lab != nil && len(lab.ClassIDs) == 0 {
		return fmt.Errorf("%s: lab class not found on View/Modify — can't identify it", lab.CourseCode)
	}
	if !op.AllowDrop && !op.DryRun {
		return errDropsOff
	}
	return nil
}

func (op DropOp) Run(c *Client, emit func(OpStep)) error {
	if err := op.Preflight(); err != nil {
		emit(OpStep{Step: "preflight", Status: "failed", Detail: err.Error()})
		return err
	}
	th, lab := op.target()
	classID := bareClassID(th.ClassIDs[0])
	labClass := ""
	plan := fmt.Sprintf("drop %s → re-register class %s (%s, %s)", th.CourseCode, classID, th.Slot, th.Faculty)
	if lab != nil {
		labClass = bareClassID(lab.ClassIDs[0])
		plan += fmt.Sprintf(" + lab %s class %s (%s)", lab.CourseCode, labClass, lab.Slot)
	} else if l := embeddedLab(th); l != "" {
		labClass = l
		plan += " + its embedded lab class " + l
	}
	if op.DryRun {
		emit(OpStep{Step: "preflight", Status: "ok", Detail: plan})
		emit(OpStep{Step: "dry-run", Status: "ok", Detail: "nothing was sent"})
		return nil
	}
	c.Gate.Lock()
	defer c.Gate.Unlock()
	snap, err := writeSnapshot(snapshot{Time: time.Now(), Action: "attendance-reset", Course: th, Registered: op.Registered})
	if err != nil {
		emit(OpStep{Step: "snapshot", Status: "failed", Detail: err.Error()})
		return err
	}
	emit(OpStep{Step: "snapshot", Status: "ok", Detail: snap})
	emit(OpStep{Step: "preflight", Status: "ok", Detail: plan})

	// Fast path: select your theory directly (the radio's parameters are
	// courseId, faculty ERP, TH, classId, page — all on View/Modify) and
	// build the register request BEFORE dropping, if the portal shows it
	// while you hold the course.
	pre, preURL := prebuildRegister(c, th, classID, labClass)
	if pre != nil {
		emit(OpStep{Step: "prebuild", Status: "ok", Detail: "register request ready before the drop"})
	}

	dropped, err := dropCourse(c, th, emit)
	if err != nil {
		return err
	}

	if dropped && op.AfterDrop != nil {
		op.AfterDrop(emit)
	}
	t1 := time.Now()
	if dropped {
		if pre != nil {
			res, err := c.RegisterForm(preURL, pre)
			if err == nil && res.OK && !res.Already {
				emit(OpStep{Step: "re-add", Status: "ok", Detail: res.Msg + " (prebuilt)", Took: time.Since(t1)})
				return verifyHeld(c, th, classID, lab, labClass, emit)
			}
			emit(OpStep{Step: "re-add", Status: "warn", Detail: "prebuilt request not accepted (" + errMsg(res, err) + ")", Took: time.Since(t1)})
		}
		// select the theory now (no course-page reload) and register
		if p, lab2 := selectDirect(c, th, classID, labClass); p != nil {
			if sec := p.FindClass(classID); sec != nil {
				res, err := c.RegisterForm(firstNonEmpty(p.RegisterURL, c.ep.Register), p.RegisterForm(*sec, lab2))
				if err == nil && res.OK && !res.Already {
					emit(OpStep{Step: "re-add", Status: "ok", Detail: res.Msg + " (direct select)", Took: time.Since(t1)})
					return verifyHeld(c, th, classID, lab, labClass, emit)
				}
				emit(OpStep{Step: "re-add", Status: "warn", Detail: "direct select not accepted (" + errMsg(res, err) + ")", Took: time.Since(t1)})
			}
		}
		if cp, saved, ok := c.loadForm(th.CourseID); ok {
			res, _, err := c.registerSection(cp, cachedSection(cp, classID), labClass, "", nil)
			if err == nil && res.OK && !res.Already {
				emit(OpStep{Step: "re-add", Status: "ok", Detail: res.Msg + " (cached form from " + saved.Format("Jan 2 15:04") + ")", Took: time.Since(t1)})
				return verifyHeld(c, th, classID, lab, labClass, emit)
			}
			emit(OpStep{Step: "re-add", Status: "warn", Detail: "cached form not accepted (" + errMsg(res, err) + "), reloading the course page", Took: time.Since(t1)})
		}
	}
	switch st, msg := reAdd(c, th, classID, labClass, t1.Add(8*time.Second)); st {
	case readdOK:
		emit(OpStep{Step: "re-add", Status: "ok", Detail: msg, Took: time.Since(t1)})
	case readdStillHeld:
		emit(OpStep{Step: "re-add", Status: "ok", Detail: "course is still registered — the drop did not take effect; nothing changed", Took: time.Since(t1)})
	default:
		emit(OpStep{Step: "re-add", Status: "CRITICAL",
			Detail: fmt.Sprintf("could not re-register: %s. Register %s class %s in the portal NOW (snapshot: %s)", msg, th.CourseCode, classID, snap),
			Took:   time.Since(t1)})
		return errors.New("re-add failed")
	}
	return verifyHeld(c, th, classID, lab, labClass, emit)
}

// dropCourse runs the verified delete sequence: category → View/Modify →
// Delete page → confirm. The confirm MUST directly follow the Delete page:
// any other request in between makes the portal answer "Not a valid course
// to delete." Returns whether the portal confirmed the drop; an error means
// nothing was sent past the point of no return.
func dropCourse(c *Client, th Course, emit func(OpStep)) (bool, error) {
	tp := time.Now()
	if cat := c.categoryOf(th.CourseID); cat != "" {
		// the category that actually lists it (e.g. Re-registration)
		if err := c.PrimeCode(cat); err != nil {
			emit(OpStep{Step: "category", Status: "failed", Detail: err.Error() + " — nothing was changed"})
			return false, err
		}
	} else if th.CourseCat != "" {
		if err := c.PrimeCategory(th.CourseCat); errors.Is(err, errUnknownCategory) {
			emit(OpStep{Step: "category", Status: "warn", Detail: err.Error() + " — continuing without selecting it"})
		} else if err != nil {
			emit(OpStep{Step: "category", Status: "failed", Detail: err.Error() + " — nothing was changed"})
			return false, err
		}
	}
	now, _, err := c.RegisteredCourses()
	if err != nil {
		emit(OpStep{Step: "open delete", Status: "failed", Detail: "View/Modify: " + err.Error() + " — nothing was changed"})
		return false, err
	}
	if !holds(now, th.CourseCode) {
		// e.g. another queued swap already gave it up
		emit(OpStep{Step: "open delete", Status: "failed", Detail: th.CourseCode + " is no longer registered — nothing was changed"})
		return false, errors.New(th.CourseCode + " not held")
	}
	conf, err := c.DropInit(th.CourseID)
	if err != nil {
		emit(OpStep{Step: "open delete", Status: "failed", Detail: err.Error() + " — nothing was changed", Took: time.Since(tp)})
		return false, err
	}
	emit(OpStep{Step: "open delete", Status: "ok", Detail: "confirmation form loaded (category " + firstNonEmpty(categoryFor(th.CourseCat, c.Categories()), "?") + ")", Took: time.Since(tp)})

	// --- point of no return ---
	t0 := time.Now()
	dropped, msg, derr := c.DropConfirm(conf.CourseID, conf.MailOTP)
	switch {
	case derr != nil:
		emit(OpStep{Step: "drop", Status: "warn", Detail: "network error, checking state: " + derr.Error(), Took: time.Since(t0)})
	case dropped:
		emit(OpStep{Step: "drop", Status: "ok", Detail: msg, Took: time.Since(t0)})
	default:
		emit(OpStep{Step: "drop", Status: "warn", Detail: "unclear response (" + msg + "), checking state", Took: time.Since(t0)})
	}
	return dropped, nil
}

type readdState int

const (
	readdOK readdState = iota
	readdStillHeld
	readdFailed
)

// reAdd reloads th's course page until it reappears and registers classID
// (with labClass for theory+lab courses), retrying every 30 ms until deadline.
func reAdd(c *Client, th Course, classID, labClass string, deadline time.Time) (readdState, string) {
	hidden := 0
	last := "timed out"
	cands := c.categoryCandidates()
	fails := 0
	for attempt := 1; time.Now().Before(deadline); attempt++ {
		p, err := c.CoursePage(th.CourseID)
		if errors.Is(err, ErrSectionsHidden) {
			if hidden++; hidden >= 3 {
				return readdStillHeld, ""
			}
			time.Sleep(60 * time.Millisecond)
			continue
		}
		if err != nil {
			last = err.Error()
			// not found under this category (Re-registration courses are
			// listed under RR): after 2 misses, try the next category
			if fails++; fails >= 2 && len(cands) > 0 {
				next := cands[(fails-2)%len(cands)]
				c.setCategoryOf(th.CourseID, next)
				last += " (trying category " + next + ")"
				continue
			}
			time.Sleep(30 * time.Millisecond)
			continue
		}
		sec := p.FindClass(classID)
		if sec == nil {
			last = "class " + classID + " is not listed on the course page"
			time.Sleep(30 * time.Millisecond)
			continue
		}
		res, _, err := c.registerSection(p, *sec, labClass, "", nil)
		if err == nil && res.OK {
			return readdOK, fmt.Sprintf("%s (attempt %d)", res.Msg, attempt)
		}
		last = errMsg(res, err)
		time.Sleep(30 * time.Millisecond)
	}
	return readdFailed, last
}

func verifyHeld(c *Client, th Course, classID string, lab *Course, labClass string, emit func(OpStep)) error {
	t := time.Now()
	courses, _, err := c.RegisteredCourses()
	if err != nil {
		emit(OpStep{Step: "verify", Status: "warn", Detail: "couldn't re-read View/Modify: " + err.Error() + " — check the portal", Took: time.Since(t)})
		return nil
	}
	check := func(code, class string) (found, same bool, got string) {
		for _, cr := range courses {
			if cr.CourseCode == code {
				if len(cr.ClassIDs) > 0 {
					got = bareClassID(cr.ClassIDs[0])
				}
				return true, got == class, got
			}
		}
		return false, false, ""
	}
	type want struct{ code, class string }
	ws := []want{{th.CourseCode, classID}}
	if lab != nil {
		ws = append(ws, want{lab.CourseCode, labClass})
	}
	if lab == nil && labClass != "" { // embedded lab: same course, second class
		for _, cr := range courses {
			if cr.CourseCode == th.CourseCode && embeddedLab(cr) != labClass {
				emit(OpStep{Step: "verify", Status: "warn", Detail: th.CourseCode + " lab is in a different class: " + embeddedLab(cr), Took: time.Since(t)})
				return nil
			}
		}
	}
	for _, w := range ws {
		found, same, got := check(w.code, w.class)
		if !found {
			emit(OpStep{Step: "verify", Status: "CRITICAL", Detail: w.code + " NOT in your registered list — register it in the portal immediately", Took: time.Since(t)})
			return errors.New("verification failed")
		}
		if !same {
			emit(OpStep{Step: "verify", Status: "warn", Detail: w.code + " registered, but in a different class: " + got, Took: time.Since(t)})
			return nil
		}
	}
	emit(OpStep{Step: "verify", Status: "ok", Detail: th.CourseCode + " registered in the same class (" + th.Slot + ")" + map[bool]string{true: " with its lab", false: ""}[lab != nil], Took: time.Since(t)})
	return nil
}

// theoryRadio rebuilds the theory radio's parameters from View/Modify data:
// data-parameter1..5 = courseId, faculty ERP, TH, classId, page (verified on
// the live course page, 2026-12-03).
func theoryRadio(th Course, classID string) Section {
	return Section{ClassID: "GEN/" + classID, ERP: th.ERP, Attrs: map[string]string{
		"data-parameter1": th.CourseID, "data-parameter2": th.ERP,
		"data-parameter3": "TH", "data-parameter4": classID, "data-parameter5": "1",
	}}
}

// selectDirect selects your theory without loading the course page and
// returns that page (plus your lab on it, for theory+lab courses). nil when
// the portal didn't show the class (e.g. hidden because you hold it).
func selectDirect(c *Client, th Course, classID, labClass string) (*CoursePage, *Section) {
	if th.ERP == "" || th.CourseID == "" {
		return nil, nil
	}
	p, err := c.SelectTheory(theoryRadio(th, classID))
	if err != nil || p.FindClass(classID) == nil || p.RegisterURL == "" {
		return nil, nil
	}
	if labClass == "" {
		return p, nil
	}
	l := pickLab(p, labClass, "", nil)
	if l == nil {
		return nil, nil
	}
	return p, l
}

func prebuildRegister(c *Client, th Course, classID, labClass string) (url.Values, string) {
	p, lab := selectDirect(c, th, classID, labClass)
	if p == nil {
		return nil, ""
	}
	sec := p.FindClass(classID)
	return p.RegisterForm(*sec, lab), firstNonEmpty(p.RegisterURL, c.ep.Register)
}

// ResetCourse resets attendance on one course with the gentlest method that
// works: soft skills and theory-only courses switch to a free section and
// straight back (Modify — never dropped, no allow_drop needed); theory+lab
// pairs, and theory-only courses with no free section, drop and re-add.
// Soft skills are never dropped.
func ResetCourse(c *Client, held Course, registered []Course, allowDrop, dry bool, emit func(OpStep)) error {
	if coreqPartner(held.CourseCode, registered) == nil {
		mop := ModResetOp{Held: held, Registered: registered}
		if dry {
			tmp, perr := mop.Plan(c)
			switch {
			case perr == nil:
				emit(OpStep{Step: "plan", Status: "ok", Detail: fmt.Sprintf("Modify: switch to %s %s %s (%d free) and straight back — never dropped", tmp.Slot, tmp.Venue, tmp.Faculty, tmp.Seats)})
				emit(OpStep{Step: "dry-run", Status: "ok", Detail: "nothing was sent"})
				return nil
			case held.CourseType == "SS":
				emit(OpStep{Step: "plan", Status: "skip", Detail: "soft skills can't be dropped and " + perr.Error() + " — would be skipped"})
				return nil
			}
			emit(OpStep{Step: "plan", Status: "ok", Detail: "Modify not possible (" + perr.Error() + ") — would drop and re-add"})
		} else {
			err := mop.Run(c, emit)
			if !errors.Is(err, errNoTempSection) {
				return err
			}
			if held.CourseType == "SS" {
				emit(OpStep{Step: "skip", Status: "skip", Detail: "soft skills can't be dropped and there's no section to switch through"})
				return nil
			}
			emit(OpStep{Step: "method", Status: "warn", Detail: "Modify not possible — dropping and re-adding instead"})
		}
	}
	return DropOp{Held: held, Registered: registered, AllowDrop: allowDrop, DryRun: dry}.Run(c, emit)
}

var errDropsOff = errors.New("drops are off (press D on the main menu to turn them on)")

// ResetBatch resets courses one after another — only one seat is ever
// exposed at a time — re-reading View/Modify before each. Theory+lab pairs
// go through their theory. It emits "course" headers, every step, a
// "seat free" step (Took = time your seat was open) and a final "total".
// It skips courses that need a drop while drops are off, and stops at the
// first course that doesn't come back cleanly.
func ResetBatch(c *Client, targets []Course, allowDrop, dry bool, emit func(OpStep)) error {
	start := time.Now()
	var failed error
	done, skipped := 0, 0
	for i, t := range targets {
		fresh, _, err := c.RegisteredCourses()
		if err != nil {
			failed = fmt.Errorf("couldn't re-read View/Modify: %v", err)
			break
		}
		var held *Course
		for j := range fresh {
			if fresh[j].CourseCode == t.CourseCode {
				held = &fresh[j]
			}
		}
		emit(OpStep{Step: "course", Status: "ok", Detail: fmt.Sprintf("[%d/%d] %s %s", i+1, len(targets), t.CourseCode, t.Slot)})
		if held == nil {
			failed = fmt.Errorf("%s is no longer registered", t.CourseCode)
			emit(OpStep{Step: "course", Status: "CRITICAL", Detail: failed.Error() + " — check View/Modify"})
			break
		}
		var dropAt, backAt time.Duration
		t0 := time.Now()
		ok := true
		err = ResetCourse(c, *held, fresh, allowDrop, dry, func(s OpStep) {
			switch {
			case (s.Step == "drop" || s.Step == "switch away") && s.Status == "ok":
				dropAt = time.Since(t0)
			case (s.Step == "re-add" || s.Step == "switch back") && s.Status == "ok":
				backAt = time.Since(t0)
			case s.Status == "CRITICAL" || (s.Status == "failed" && s.Step != "preflight"):
				ok = false
			}
			emit(s)
		})
		if dropAt > 0 && backAt > 0 {
			emit(OpStep{Step: "seat free", Status: "ok", Detail: "your seat was open this long", Took: backAt - dropAt})
		}
		if errors.Is(err, errDropsOff) {
			skipped++
			emit(OpStep{Step: "skip", Status: "skip", Detail: t.CourseCode + " needs a drop and drops are off — skipped"})
			continue
		}
		if err != nil || !ok {
			failed = fmt.Errorf("%s: %v", t.CourseCode, err)
			break
		}
		done++
	}
	sum := fmt.Sprintf("%d done", done)
	if skipped > 0 {
		sum += fmt.Sprintf(", %d skipped", skipped)
	}
	if failed != nil {
		emit(OpStep{Step: "total", Status: "CRITICAL", Detail: sum + " — STOPPED: " + failed.Error() + " (snapshots in " + snapshotDir() + ")", Took: time.Since(start)})
		return failed
	}
	emit(OpStep{Step: "total", Status: "ok", Detail: sum, Took: time.Since(start)})
	return nil
}

// coursesOnDay: held courses with a class on weekday d (0 = Monday).
func coursesOnDay(held []Course, d int) []Course {
	var out []Course
	for _, c := range held {
		for _, p := range splitSlot(c.Slot) {
			cells, _ := slotCells(p)
			found := false
			for _, cell := range cells {
				if cell[0] == d {
					found = true
				}
			}
			if found {
				out = append(out, c)
				break
			}
		}
	}
	return out
}

func today() int { return (int(time.Now().Weekday()) + 6) % 7 }

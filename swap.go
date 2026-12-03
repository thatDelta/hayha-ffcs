package main

import (
	"errors"
	"fmt"
	"time"
)

// SwapOp gives up a held course for a clashing target section, e.g. SLP
// (BCSE419L+P, C2+TC2) for Machine Vision with SK Ayesha (BCSE417L, C2+TC2).
// The portal won't hold both, so the swap is: confirm the target still has a
// seat (theory AND a compatible lab, read-only) → drop Out → register the
// target from the pre-built form → verify. If the target can't be registered,
// Out is re-registered in its exact class(es) straight away.
type SwapOp struct {
	Out        Course   // held course to give up (theory or its lab)
	Registered []Course // View/Modify snapshot
	Target     *CoursePage
	Theory     Section // target theory section with a seat
	LabPref    string
	LabOK      func(Section) bool // lab must not clash with what you keep
	AllowDrop  bool
}

var ErrNoSeat = errors.New("seat gone before the swap — nothing changed")

func (op SwapOp) Run(c *Client, emit func(OpStep)) error {
	if !op.AllowDrop {
		err := errors.New(`swapping drops a course: set "allow_drop": true in ~/.vtop-sniper.json to enable`)
		emit(OpStep{Step: "preflight", Status: "failed", Detail: err.Error()})
		return err
	}
	outTh, outLab := DropOp{Held: op.Out, Registered: op.Registered}.target()
	if outTh.CourseID == "" || len(outTh.ClassIDs) == 0 || (outLab != nil && len(outLab.ClassIDs) == 0) {
		err := fmt.Errorf("%s: can't identify your class on View/Modify", outTh.CourseCode)
		emit(OpStep{Step: "preflight", Status: "failed", Detail: err.Error()})
		return err
	}
	outClass, outLabClass := bareClassID(outTh.ClassIDs[0]), ""
	if outLab != nil {
		outLabClass = bareClassID(outLab.ClassIDs[0])
	} else {
		outLabClass = embeddedLab(outTh)
	}

	c.Gate.Lock()
	defer c.Gate.Unlock()

	// 1. read-only: re-confirm the seat and pick the lab BEFORE dropping
	t0 := time.Now()
	sel, th, lab := op.Target, op.Theory, (*Section)(nil)
	if op.Target.needsLab() {
		s, err := c.SelectTheory(op.Theory)
		if err != nil {
			emit(OpStep{Step: "check", Status: "failed", Detail: "select theory: " + err.Error() + " — nothing changed"})
			return err
		}
		sel = s
		if t := s.FindClass(op.Theory.ClassID); t != nil {
			th = *t
		}
		lab = pickLab(s, "", op.LabPref, op.LabOK)
	}
	if (th.SeatsKnown && th.Seats <= 0) || (op.Target.needsLab() && lab == nil) {
		emit(OpStep{Step: "check", Status: "failed", Detail: ErrNoSeat.Error(), Took: time.Since(t0)})
		return ErrNoSeat
	}
	detail := fmt.Sprintf("%s %s %s (%d free)", th.Slot, th.Venue, th.Faculty, th.Seats)
	if lab != nil {
		detail += fmt.Sprintf(" + lab %s (%d free)", lab.Slot, lab.Seats)
	}
	emit(OpStep{Step: "check", Status: "ok", Detail: detail, Took: time.Since(t0)})
	form := sel.RegisterForm(th, lab) // built now, sent right after the drop
	regURL := firstNonEmpty(sel.RegisterURL, op.Target.RegisterURL)

	snap, err := writeSnapshot(snapshot{Time: time.Now(), Action: "swap-out", Course: outTh, Registered: op.Registered})
	if err != nil {
		emit(OpStep{Step: "snapshot", Status: "failed", Detail: err.Error()})
		return err
	}
	emit(OpStep{Step: "snapshot", Status: "ok", Detail: snap})

	// 2. drop
	dropped, err := dropCourse(c, outTh, emit)
	if err != nil {
		return err
	}
	if !dropped {
		courses, _, err := c.RegisteredCourses()
		if err == nil && holds(courses, outTh.CourseCode) {
			emit(OpStep{Step: "swap", Status: "failed", Detail: outTh.CourseCode + " is still registered — nothing changed"})
			return errors.New("drop refused")
		}
	}

	// 3. register the target (pre-built form, then one fresh try)
	t1 := time.Now()
	res, err := c.RegisterForm(regURL, form)
	if !(err == nil && res.OK && !res.Already) {
		emit(OpStep{Step: "register", Status: "warn", Detail: errMsg(res, err) + " — retrying from a fresh page", Took: time.Since(t1)})
		if p, perr := c.CoursePage(firstNonEmpty(op.Target.Hidden["courseIdhid"], op.Theory.Attrs["data-parameter1"])); perr == nil {
			if sec := p.FindClass(op.Theory.ClassID); sec != nil && !(sec.SeatsKnown && sec.Seats <= 0) {
				res, _, err = c.registerSection(p, *sec, "", op.LabPref, op.LabOK)
			}
		}
	}
	if err == nil && res.OK && !res.Already {
		emit(OpStep{Step: "register", Status: "ok", Detail: res.Msg, Took: time.Since(t1)})
		courses, _, verr := c.RegisteredCourses()
		code := op.Target.Hidden["courseCodehid"]
		if verr == nil && code != "" && !holds(courses, code) {
			emit(OpStep{Step: "verify", Status: "CRITICAL", Detail: code + " not in View/Modify after a success message — check the portal; " + outTh.CourseCode + " was dropped (snapshot " + snap + ")"})
			return errors.New("verification failed")
		}
		emit(OpStep{Step: "verify", Status: "ok", Detail: fmt.Sprintf("swapped %s → %s %s", outTh.CourseCode, code, th.Slot), Took: time.Since(t0)})
		return nil
	}

	// 4. rollback: put Out back exactly
	emit(OpStep{Step: "register", Status: "failed", Detail: errMsg(res, err) + " — restoring " + outTh.CourseCode, Took: time.Since(t1)})
	st, msg := reAdd(c, outTh, outClass, outLabClass, time.Now().Add(8*time.Second))
	switch st {
	case readdOK, readdStillHeld:
		emit(OpStep{Step: "restore", Status: "ok", Detail: firstNonEmpty(msg, "still registered")})
		_ = verifyHeld(c, outTh, outClass, outLab, outLabClass, emit)
		return errors.New("target not registered; original course restored")
	}
	emit(OpStep{Step: "restore", Status: "CRITICAL", Detail: fmt.Sprintf("could not restore %s: %s. Register class %s in the portal NOW (snapshot %s)", outTh.CourseCode, msg, outClass, snap)})
	return errors.New("restore failed")
}

func holds(courses []Course, code string) bool {
	for _, c := range courses {
		if c.CourseCode == code {
			return true
		}
	}
	return false
}

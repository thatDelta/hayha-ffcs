package main

import (
	"errors"
	"fmt"
	"time"
)

// ReseatOp moves a held course to another section of the SAME course when
// the portal won't Modify it (theory/lab pairs: "delete and enroll again").
// While you hold a course its sections are hidden, so the only way to see or
// take another section is: drop yours → read the course page → take the
// wanted section if it has a seat, otherwise register your own class straight
// back. With Want == nil it only reads the sections (a peek of your own
// course) and puts you back.
//
// Your seat is open from the drop until a register succeeds: about the same
// as an attendance reset (course page, theory select, register).
type ReseatOp struct {
	Held       Course
	Registered []Course
	Want       func(Section) bool // nil = peek only
	LabClass   string             // exact lab for the new section ("" = any that fits)
	LabPref    string
	AllowDrop  bool
}

var errReseatNoSeat = errors.New("no wanted section had a seat — your class was put back")

// Run returns the section taken (nil when you were put back in your own) and
// the course page read while the course was dropped.
func (op ReseatOp) Run(c *Client, emit func(OpStep)) (*Section, *CoursePage, error) {
	c.Gate.Lock()
	defer c.Gate.Unlock()
	// your class as View/Modify shows it right now (a screen can be stale)
	fresh, _, err := c.RegisteredCourses()
	if err != nil {
		emit(OpStep{Step: "preflight", Status: "failed", Detail: "View/Modify: " + err.Error() + " — nothing was changed"})
		return nil, nil, err
	}
	found := false
	for _, h := range fresh {
		if h.CourseCode == op.Held.CourseCode {
			op.Held, found = h, true
		}
	}
	if !found {
		err := errors.New(op.Held.CourseCode + " is not registered — nothing was changed")
		emit(OpStep{Step: "preflight", Status: "failed", Detail: err.Error()})
		return nil, nil, err
	}
	op.Registered = fresh
	d := DropOp{Held: op.Held, Registered: op.Registered, AllowDrop: op.AllowDrop}
	if err := d.Preflight(); err != nil {
		emit(OpStep{Step: "preflight", Status: "failed", Detail: err.Error()})
		return nil, nil, err
	}
	th, lab := d.target()
	classID := bareClassID(th.ClassIDs[0])
	labClass := ""
	if lab != nil {
		labClass = bareClassID(lab.ClassIDs[0])
	} else {
		labClass = embeddedLab(th)
	}
	// a new lab must not clash with anything you keep
	keptOK := func(l Section) bool {
		for _, h := range op.Registered {
			if h.CourseCode == th.CourseCode || (lab != nil && h.CourseCode == lab.CourseCode) {
				continue
			}
			if slotsClash(h.Slot, l.Slot) {
				return false
			}
		}
		return true
	}

	snap, err := writeSnapshot(snapshot{Time: time.Now(), Action: "reseat", Course: th, Registered: op.Registered})
	if err != nil {
		emit(OpStep{Step: "snapshot", Status: "failed", Detail: err.Error()})
		return nil, nil, err
	}
	emit(OpStep{Step: "snapshot", Status: "ok", Detail: snap})

	dropped, err := dropCourse(c, th, emit)
	if err != nil {
		return nil, nil, err
	}
	if !dropped {
		if now, _, err := c.RegisteredCourses(); err == nil && holds(now, th.CourseCode) {
			emit(OpStep{Step: "reseat", Status: "failed", Detail: th.CourseCode + " is still registered — nothing changed"})
			return nil, nil, errors.New("drop refused")
		}
	}
	t1 := time.Now()

	// 1. the course page (it can take a moment to reappear)
	var page *CoursePage
	for time.Since(t1) < 1500*time.Millisecond {
		p, err := c.CoursePage(th.CourseID)
		if err == nil {
			page = p
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if page != nil {
		storePeek(th.CourseID, page)
		emit(OpStep{Step: "read", Status: "ok", Detail: fmt.Sprintf("%d sections", len(page.Theory)), Took: time.Since(t1)})
	}

	// 2. the wanted section, if one has a seat
	if page != nil && op.Want != nil {
		var best *Section
		for i := range page.Theory {
			s := &page.Theory[i]
			if s.Full || s.ClassID == "" || bareClassID(s.ClassID) == classID || (s.SeatsKnown && s.Seats <= 0) || !op.Want(*s) {
				continue
			}
			if best == nil || s.Seats > best.Seats {
				best = s
			}
		}
		if best != nil {
			t2 := time.Now()
			res, l, err := c.registerSection(page, *best, op.LabClass, op.LabPref, keptOK)
			if err == nil && res.OK && !res.Already {
				detail := fmt.Sprintf("%s %s %s", best.Slot, best.Venue, best.Faculty)
				if l != nil {
					detail += " + lab " + l.Slot
				}
				emit(OpStep{Step: "take", Status: "ok", Detail: detail + " — " + res.Msg, Took: time.Since(t2)})
				if now, _, verr := c.RegisteredCourses(); verr == nil && !holds(now, th.CourseCode) {
					emit(OpStep{Step: "verify", Status: "CRITICAL", Detail: th.CourseCode + " not in View/Modify after a success message — register it in the portal NOW (your old class " + classID + ", snapshot " + snap + ")"})
					return nil, page, errors.New("verification failed")
				}
				emit(OpStep{Step: "verify", Status: "ok", Detail: th.CourseCode + " now in " + best.Slot, Took: time.Since(t1)})
				return best, page, nil
			}
			emit(OpStep{Step: "take", Status: "warn", Detail: errMsg(res, err) + " — putting your class back", Took: time.Since(t2)})
		} else {
			emit(OpStep{Step: "take", Status: "warn", Detail: "no wanted section has a seat — putting your class back"})
		}
	}

	// 3. your own class back: straight from the page just read, else the
	// reset path (reloads the page, 30 ms retries for 8 s)
	t3 := time.Now()
	if page != nil {
		if own := page.FindClass(classID); own != nil {
			res, _, err := c.registerSection(page, *own, labClass, "", nil)
			if err == nil && res.OK {
				emit(OpStep{Step: "re-add", Status: "ok", Detail: res.Msg, Took: time.Since(t3)})
				return nil, page, finishReseat(c, op.Want, th, classID, lab, labClass, emit)
			}
		}
	}
	switch st, msg := reAdd(c, th, classID, labClass, t1.Add(8*time.Second)); st {
	case readdOK, readdStillHeld:
		emit(OpStep{Step: "re-add", Status: "ok", Detail: firstNonEmpty(msg, "still registered"), Took: time.Since(t3)})
	default:
		emit(OpStep{Step: "re-add", Status: "CRITICAL", Took: time.Since(t3),
			Detail: fmt.Sprintf("could not re-register: %s. Register %s class %s in the portal NOW (snapshot: %s)", msg, th.CourseCode, classID, snap)})
		return nil, page, errors.New("re-add failed")
	}
	return nil, page, finishReseat(c, op.Want, th, classID, lab, labClass, emit)
}

func finishReseat(c *Client, want func(Section) bool, th Course, classID string, lab *Course, labClass string, emit func(OpStep)) error {
	if err := verifyHeld(c, th, classID, lab, labClass, emit); err != nil {
		return err
	}
	if want != nil {
		return errReseatNoSeat
	}
	return nil
}

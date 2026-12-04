package vtop

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// ModResetOp resets a course without dropping it: switch to another section
// with the portal's Modify (one atomic request), then straight back to your
// own class. You hold the course the whole time; the worst case is being
// left in the temporary section. Used for soft skills (STS can't be dropped)
// and for theory-only courses that have a free section to borrow.
type ModResetOp struct {
	Held       Course
	Registered []Course
}

var errNoTempSection = errors.New("no free, non-clashing section to switch through")

// pickTemp chooses the section to pass through: not your class, has a seat,
// doesn't clash with your other courses; same slot first (timetable unchanged).
func (op ModResetOp) pickTemp(m *ModifyPage) *ModOption {
	own := BareClassID(op.Held.ClassIDs[0])
	for _, o := range SortModOptions(m.Options, op.Held.Slot) {
		if BareClassID(o.ClassID) == own || o.Seats <= 0 {
			continue
		}
		clash := false
		for _, r := range op.Registered {
			if r.CourseCode != op.Held.CourseCode && SlotsClash(r.Slot, o.Slot) {
				clash = true
				break
			}
		}
		if !clash {
			o := o
			return &o
		}
	}
	return nil
}

func (c *Client) postUpdate(m *ModifyPage, opt ModOption) (string, error) {
	body, err := c.Post(c.ep.Update, url.Values{
		"newCourseDetail": {opt.Value},
		"oldClassId":      {m.OldClassID},
		"mailOTP":         {m.MailOTP},
		"gCourseType":     {m.GCourseType},
		"courseOption1":   {"undefined"},
		"null":            {"null"},
	})
	return FirstNonEmpty(infoMessage(body), extractAlert(body), "no message"), err
}

func (op ModResetOp) Run(c *Client, emit func(OpStep)) error {
	h := op.Held
	if len(h.ClassIDs) == 0 {
		return fmt.Errorf("%s: class unknown", h.CourseCode)
	}
	own := BareClassID(h.ClassIDs[0])
	c.Gate.Lock()
	defer c.Gate.Unlock()

	t0 := time.Now()
	m, err := c.ModifyPage(h)
	if err != nil {
		emit(OpStep{Step: "modify page", Status: "skip", Detail: err.Error() + " — nothing changed", Took: time.Since(t0)})
		return fmt.Errorf("%w: %v", errNoTempSection, err)
	}
	if m.LabRequired {
		emit(OpStep{Step: "modify page", Status: "skip", Detail: "needs a lab choice — not supported here; nothing changed"})
		return errNoTempSection
	}
	temp := op.pickTemp(m)
	if temp == nil {
		emit(OpStep{Step: "modify page", Status: "skip", Detail: errNoTempSection.Error() + " — nothing changed", Took: time.Since(t0)})
		return errNoTempSection
	}
	emit(OpStep{Step: "modify page", Status: "ok", Detail: fmt.Sprintf("pass through %s %s %s (%d free)", temp.Slot, temp.Venue, temp.Faculty, temp.Seats), Took: time.Since(t0)})
	snap, err := writeSnapshot(snapshot{Time: time.Now(), Action: "modify-reset", Course: h, Registered: op.Registered})
	if err != nil {
		emit(OpStep{Step: "snapshot", Status: "failed", Detail: err.Error()})
		return err
	}
	emit(OpStep{Step: "snapshot", Status: "ok", Detail: snap})

	// away (your own seat is free from here until "back")
	t1 := time.Now()
	msg, err := c.postUpdate(m, *temp)
	if err != nil {
		emit(OpStep{Step: "switch away", Status: "warn", Detail: "network error, checking state: " + err.Error(), Took: time.Since(t1)})
	} else {
		emit(OpStep{Step: "switch away", Status: "ok", Detail: msg, Took: time.Since(t1)})
	}

	// fast back: the first Modify page already lists your own class, so the
	// switch-back request is built from it (old class = the temp one).
	var ownOpt *ModOption
	for i := range m.Options {
		if BareClassID(m.Options[i].ClassID) == own {
			ownOpt = &m.Options[i]
		}
	}
	if err == nil && ownOpt != nil && strings.Contains(m.OldClassID, own) {
		mb := *m
		mb.OldClassID = strings.Replace(m.OldClassID, own, BareClassID(temp.ClassID), 1)
		msg, berr := c.postUpdate(&mb, *ownOpt)
		if berr == nil && c.holdsClass(h.CourseCode, own) {
			emit(OpStep{Step: "switch back", Status: "ok", Detail: msg + " (prebuilt)", Took: time.Since(t1)})
			emit(OpStep{Step: "verify", Status: "ok", Detail: h.CourseCode + " back in your own class (" + h.Slot + ")"})
			return nil
		}
		emit(OpStep{Step: "switch back", Status: "warn", Detail: "prebuilt switch-back not accepted (" + errMsg(RegisterResult{Msg: msg}, berr) + "), reopening Modify", Took: time.Since(t1)})
	}

	// back: open Modify from the temp class and pick your original class
	away := h
	away.ClassIDs = []string{temp.ClassID}
	deadline := time.Now().Add(8 * time.Second)
	last := ""
	for attempt := 1; time.Now().Before(deadline); attempt++ {
		m2, err := c.ModifyPage(away)
		if err != nil || BareClassID(m2.OldClassID) != BareClassID(temp.ClassID) {
			// not in the temp class: did the switch happen at all?
			courses, _, verr := c.RegisteredCourses()
			if verr == nil {
				for _, cr := range courses {
					if cr.CourseCode == h.CourseCode && len(cr.ClassIDs) > 0 && BareClassID(cr.ClassIDs[0]) == own {
						emit(OpStep{Step: "switch back", Status: "ok", Detail: "still in your own class — the switch didn't happen; nothing changed", Took: time.Since(t1)})
						return nil
					}
				}
			}
			last = FirstNonEmpty(errMsg(RegisterResult{}, err), "modify page not from the temp class")
			time.Sleep(30 * time.Millisecond)
			continue
		}
		var back *ModOption
		for i := range m2.Options {
			if BareClassID(m2.Options[i].ClassID) == own {
				back = &m2.Options[i]
			}
		}
		if back == nil {
			last = "your class " + own + " isn't offered (full?)"
			time.Sleep(30 * time.Millisecond)
			continue
		}
		msg, err := c.postUpdate(m2, *back)
		if err != nil {
			last = err.Error()
			continue
		}
		courses, _, verr := c.RegisteredCourses()
		if verr == nil {
			for _, cr := range courses {
				if cr.CourseCode == h.CourseCode && len(cr.ClassIDs) > 0 && BareClassID(cr.ClassIDs[0]) == own {
					emit(OpStep{Step: "switch back", Status: "ok", Detail: fmt.Sprintf("%s (attempt %d)", msg, attempt), Took: time.Since(t1)})
					emit(OpStep{Step: "verify", Status: "ok", Detail: h.CourseCode + " back in your own class (" + h.Slot + ")"})
					return nil
				}
			}
		}
		last = msg
		time.Sleep(30 * time.Millisecond)
	}
	emit(OpStep{Step: "switch back", Status: "CRITICAL",
		Detail: fmt.Sprintf("couldn't switch back: %s. You still hold %s in %s %s; use Modify to move back to class %s (snapshot %s)", last, h.CourseCode, temp.Slot, temp.Venue, own, snap),
		Took:   time.Since(t1)})
	return errors.New("switch back failed")
}

// Plan is the read-only part: which section it would pass through.
func (op ModResetOp) Plan(c *Client) (*ModOption, error) {
	m, err := c.ModifyPage(op.Held)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errNoTempSection, err)
	}
	if m.LabRequired {
		return nil, errNoTempSection
	}
	if t := op.pickTemp(m); t != nil {
		return t, nil
	}
	return nil, errNoTempSection
}

func (c *Client) holdsClass(code, classID string) bool {
	courses, _, err := c.RegisteredCourses()
	if err != nil {
		return false
	}
	for _, cr := range courses {
		if cr.CourseCode == code && len(cr.ClassIDs) > 0 && BareClassID(cr.ClassIDs[0]) == BareClassID(classID) {
			return true
		}
	}
	return false
}

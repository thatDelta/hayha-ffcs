package main

import (
	"encoding/json"
	"errors"
	"fmt"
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
	Held       Course
	Registered []Course
	AllowDrop  bool
	DryRun     bool
}

func (op DropOp) Preflight() error {
	h := op.Held
	if h.CourseID == "" || len(h.ClassIDs) == 0 {
		return fmt.Errorf("%s: courseId/classId not found on View/Modify — can't identify your class", h.CourseCode)
	}
	if p := coreqPartner(h.CourseCode, op.Registered); p != nil {
		return fmt.Errorf("%s is a co-requisite pair with %s; the portal links them (\"delete and enroll again\"), so a single drop could take both — not supported until that flow is confirmed", h.CourseCode, p.CourseCode)
	}
	if !op.AllowDrop && !op.DryRun {
		return errors.New(`dropping is disabled until the AddDrop delete flow is confirmed (set "allow_drop": true in the config once it is)`)
	}
	return nil
}

func (op DropOp) Run(c *Client, emit func(OpStep)) error {
	if err := op.Preflight(); err != nil {
		emit(OpStep{Step: "preflight", Status: "failed", Detail: err.Error()})
		return err
	}
	h := op.Held
	classID := bareClassID(h.ClassIDs[0])
	plan := fmt.Sprintf("drop %s → reload course page → register class %s (%s, %s)", h.CourseID, classID, h.Slot, h.Faculty)
	if op.DryRun {
		emit(OpStep{Step: "preflight", Status: "ok", Detail: plan})
		emit(OpStep{Step: "dry-run", Status: "ok", Detail: "nothing was sent"})
		return nil
	}
	snap, err := writeSnapshot(snapshot{Time: time.Now(), Action: "attendance-reset", Course: h, Registered: op.Registered})
	if err != nil {
		emit(OpStep{Step: "snapshot", Status: "failed", Detail: err.Error()})
		return err
	}
	emit(OpStep{Step: "snapshot", Status: "ok", Detail: snap})
	emit(OpStep{Step: "preflight", Status: "ok", Detail: plan})

	// Non-destructive preparation, in the order verified live (2026-12-03):
	// category (so the course page reloads in the right context after the
	// drop) → View/Modify → Delete page → confirm. The confirm MUST directly
	// follow the Delete page: any other request in between makes the portal
	// answer "Not a valid course to delete."
	tp := time.Now()
	if h.CourseCat != "" {
		if err := c.PrimeCategory(h.CourseCat); err != nil {
			emit(OpStep{Step: "category", Status: "failed", Detail: err.Error() + " — nothing was changed"})
			return err
		}
	}
	if _, _, err := c.RegisteredCourses(); err != nil {
		emit(OpStep{Step: "open delete", Status: "failed", Detail: "View/Modify: " + err.Error() + " — nothing was changed"})
		return err
	}
	conf, err := c.DropInit(h.CourseID)
	if err != nil {
		emit(OpStep{Step: "open delete", Status: "failed", Detail: err.Error() + " — nothing was changed", Took: time.Since(tp)})
		return err
	}
	emit(OpStep{Step: "open delete", Status: "ok", Detail: "confirmation form loaded (category " + firstNonEmpty(categoryCode(h.CourseCat), "?") + ")", Took: time.Since(tp)})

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

	t1 := time.Now()
	deadline := t1.Add(8 * time.Second)
	hiddenCount := 0
	var last string

	// Fast path: register straight away with the cached course page (one
	// round trip instead of two). Only when the portal confirmed the drop.
	// Anything other than success falls through to the reload loop.
	if dropped {
		if cp, saved, ok := c.loadForm(h.CourseID); ok {
			sec := cachedSection(cp, classID)
			var lab *Section
			if cp.needsLab() && len(h.ClassIDs) > 1 {
				l := cachedLab(cp, h.ClassIDs[1])
				lab = &l
			}
			res, err := c.RegisterForm(cp.RegisterURL, cp.RegisterForm(sec, lab))
			if err == nil && res.OK {
				emit(OpStep{Step: "re-add", Status: "ok", Detail: res.Msg + " (cached form from " + saved.Format("Jan 2 15:04") + ")", Took: time.Since(t1)})
				return op.verify(c, emit)
			}
			emit(OpStep{Step: "re-add", Status: "warn", Detail: "cached form not accepted (" + errMsg(res, err) + "), reloading the course page", Took: time.Since(t1)})
		}
	}

	for attempt := 1; time.Now().Before(deadline); attempt++ {
		p, err := c.CoursePage(h.CourseID)
		if errors.Is(err, ErrSectionsHidden) {
			// Still registered: the drop didn't happen (or hasn't landed yet).
			hiddenCount++
			if hiddenCount >= 3 {
				emit(OpStep{Step: "re-add", Status: "ok", Detail: "course is still registered — the drop did not take effect; nothing changed", Took: time.Since(t1)})
				return op.verify(c, emit)
			}
			time.Sleep(60 * time.Millisecond)
			continue
		}
		if err != nil {
			last = err.Error()
			time.Sleep(30 * time.Millisecond)
			continue
		}
		sec := p.FindClass(classID)
		if sec == nil {
			last = "your class " + classID + " is not listed on the course page"
			time.Sleep(30 * time.Millisecond)
			continue
		}
		var lab *Section
		if p.needsLab() && len(h.ClassIDs) > 1 {
			for i := range p.Labs {
				if bareClassID(p.Labs[i].ClassID) == bareClassID(h.ClassIDs[1]) {
					lab = &p.Labs[i]
				}
			}
		}
		res, err := c.RegisterForm(p.RegisterURL, p.RegisterForm(*sec, lab))
		if err == nil && res.OK {
			emit(OpStep{Step: "re-add", Status: "ok", Detail: fmt.Sprintf("%s (attempt %d)", res.Msg, attempt), Took: time.Since(t1)})
			return op.verify(c, emit)
		}
		last = errMsg(res, err)
		time.Sleep(30 * time.Millisecond)
	}
	emit(OpStep{Step: "re-add", Status: "CRITICAL",
		Detail: fmt.Sprintf("could not re-register: %s. Register %s class %s in the portal NOW (snapshot: %s)", last, h.CourseCode, classID, snap),
		Took:   time.Since(t1)})
	return errors.New("re-add failed")
}

func (op DropOp) verify(c *Client, emit func(OpStep)) error {
	t := time.Now()
	courses, _, err := c.RegisteredCourses()
	if err != nil {
		emit(OpStep{Step: "verify", Status: "warn", Detail: "couldn't re-read View/Modify: " + err.Error() + " — check the portal", Took: time.Since(t)})
		return nil
	}
	for _, cr := range courses {
		if cr.CourseCode == op.Held.CourseCode {
			same := len(cr.ClassIDs) > 0 && bareClassID(cr.ClassIDs[0]) == bareClassID(op.Held.ClassIDs[0])
			if !same {
				emit(OpStep{Step: "verify", Status: "warn", Detail: "registered, but in a different class: " + strings.Join(cr.ClassIDs, ","), Took: time.Since(t)})
				return nil
			}
			emit(OpStep{Step: "verify", Status: "ok", Detail: cr.CourseCode + " registered in the same class (" + cr.Slot + ")", Took: time.Since(t)})
			return nil
		}
	}
	emit(OpStep{Step: "verify", Status: "CRITICAL", Detail: op.Held.CourseCode + " NOT in your registered list — register it in the portal immediately", Took: time.Since(t)})
	return errors.New("verification failed")
}

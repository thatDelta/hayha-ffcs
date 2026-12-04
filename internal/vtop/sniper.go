package vtop

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Sniper watches one course and grabs a matching section the moment it has
// a free seat. Two modes, chosen automatically:
//
//   - modify: you already hold the course and the portal allows Modify
//     (e.g. soft skills). Polls the Modify screen and switches with
//     UpdateRegisteredSlots — atomic, you never lose your current section.
//   - add: you don't hold it. Polls the course page and registers with the
//     exact request the browser's Register button sends.
//
// It never drops anything.
type Sniper struct {
	c      *Client
	cfg    Config
	t      SnipeTarget
	held   []Course
	Events chan SniperEvent

	running atomic.Bool
	stop    chan struct{}
	once    sync.Once
	tag     string        // "[CODE] " prefix when part of a queue
	onWin   func(*Sniper) // squad: stop the other targets for the same course
}

func DefaultCourseID(code string) string {
	return "CH_" + strings.ToUpper(strings.TrimSpace(code)) + "_00100"
}

func newSniper(c *Client, cfg Config, t SnipeTarget, held []Course) *Sniper {
	t.CourseCode = strings.ToUpper(strings.TrimSpace(t.CourseCode))
	return &Sniper{c: c, cfg: cfg, t: t, held: held,
		Events: make(chan SniperEvent, 256), stop: make(chan struct{})}
}

func (s *Sniper) Running() bool { return s.running.Load() }

func (s *Sniper) Start() {
	if s.running.Swap(true) {
		return
	}
	go s.loop()
}

func (s *Sniper) Stop() { s.once.Do(func() { close(s.stop) }) }

func (s *Sniper) emit(level, format string, a ...any) {
	select {
	case s.Events <- SniperEvent{At: time.Now(), Level: level, Msg: s.tag + fmt.Sprintf(format, a...)}:
	default: // UI behind: drop chatter rather than block the hot path
	}
}

func (s *Sniper) finish(ok bool, format string, a ...any) {
	s.running.Store(false)
	lvl := "err"
	if ok {
		lvl = "ok"
	}
	s.Events <- SniperEvent{At: time.Now(), Level: lvl, Msg: s.tag + fmt.Sprintf(format, a...), Done: true, Success: ok}
	if ok && s.onWin != nil {
		s.onWin(s)
	}
}

func (s *Sniper) heldCourse() *Course {
	for i := range s.held {
		if s.held[i].CourseCode == s.t.CourseCode {
			return &s.held[i]
		}
	}
	return nil
}

// clashWithHeld returns a held course (other than `except`) overlapping slot.
func (s *Sniper) clashWithHeld(slot, except string) *Course {
	for i := range s.held {
		h := s.held[i]
		if h.CourseCode == except || h.CourseCode == s.t.CourseCode {
			continue
		}
		if SlotsClash(h.Slot, slot) {
			return &h
		}
	}
	return nil
}

func (s *Sniper) facultyOK(fac, venue string) bool {
	return s.t.FacultyPref == "" || strings.Contains(strings.ToUpper(fac+" "+venue), strings.ToUpper(s.t.FacultyPref))
}

func (s *Sniper) wait(d time.Duration) bool {
	if d <= 0 {
		return true
	}
	select {
	case <-s.stop:
		return false
	case <-time.After(d):
		return true
	}
}

func (s *Sniper) loop() {
	if h := s.heldCourse(); h != nil {
		s.loopModify(*h)
		return
	}
	s.loopAdd()
}

func (s *Sniper) loopModify(h Course) {
	poll := time.Duration(s.cfg.PollMs) * time.Millisecond
	backoff := poll
	slotPref := s.t.SlotPref
	if slotPref == "" {
		slotPref = h.Slot // default: stay in your current slot
	}
	s.emit("info", "you hold %s (%s) — watching the Modify screen for %s every %s (in-place switch, no drop)", h.CourseCode, h.Slot, slotPref, poll)
	for polls := 1; ; polls++ {
		select {
		case <-s.stop:
			s.finish(false, "stopped")
			return
		default:
		}
		s.c.pollTurn()
		t0 := time.Now()
		var m *ModifyPage
		var err error
		s.c.Shared(func() { m, err = s.c.ModifyPage(h) })
		if err != nil {
			if m != nil {
				// theory/lab pairs etc.: the only way to another section of
				// the same course is drop → look → take it or put yours back
				if !s.cfg.AllowDrop {
					s.finish(false, "portal won't modify %s (%s). Switching sections of it needs a drop, and drops are off (Settings → Drops)", h.CourseCode, FirstNonEmpty(m.Info, "no options"))
					return
				}
				s.loopReseat(h, FirstNonEmpty(m.Info, "no modify options"))
				return
			}
			s.emit("err", "poll: %v (retry in %s)", err, backoff)
			if !s.wait(backoff) {
				s.finish(false, "stopped")
				return
			}
			if backoff < 5*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = poll
		cands := FilterModOptions(m.Options, slotPref, s.t.FacultyPref)
		var best *ModOption
		for i := range cands {
			o := cands[i]
			if BareClassID(o.ClassID) == BareClassID(m.OldClassID) {
				continue // that's you
			}
			if s.t.ClassID != "" && BareClassID(o.ClassID) != BareClassID(s.t.ClassID) {
				continue
			}
			if o.Seats <= 0 || s.clashWithHeld(o.Slot, "") != nil {
				continue
			}
			if best == nil || o.Seats > best.Seats {
				best = &cands[i]
			}
		}
		if polls == 1 {
			s.emit("info", "%d sections, %d match %s", len(m.Options), len(cands), slotPref)
			if len(cands) == 0 {
				s.finish(false, "no section matches %q — loosen the slot/faculty filter", slotPref)
				return
			}
		}
		var watched []Section
		for _, o := range cands {
			if BareClassID(o.ClassID) != BareClassID(m.OldClassID) && (s.t.ClassID == "" || BareClassID(o.ClassID) == BareClassID(s.t.ClassID) || o.Full) {
				watched = append(watched, Section{ClassID: o.ClassID, Slot: o.Slot, Venue: o.Venue, Faculty: o.Faculty, Seats: o.Seats, Full: o.Full})
			}
		}
		next := s.pace(poll, t0)
		s.status(polls, time.Since(t0), s.seatSummary(watched), best != nil, next)
		if best == nil {
			if !s.wait(next) {
				s.finish(false, "stopped")
				return
			}
			continue
		}
		s.emit("ok", "SEAT: %s %s %s — %d free; switching", best.Slot, best.Venue, best.Faculty, best.Seats)
		var res RegisterResult
		s.c.exclusive(func() { res, err = s.c.UpdateSlot(h, m, *best, nil) })
		if err != nil {
			s.finish(false, "update: %v", err)
			return
		}
		if res.OK {
			s.finish(true, "SWITCHED %s to %s %s (%s) in %s", h.CourseCode, best.Slot, best.Venue, best.Faculty, res.Took.Round(time.Millisecond))
			return
		}
		s.emit("warn", "portal didn't switch: %s — still in your original section, retrying", res.Msg)
		if !s.wait(poll) {
			s.finish(false, "stopped")
			return
		}
	}
}

func (s *Sniper) loopAdd() {
	poll := time.Duration(s.cfg.PollMs) * time.Millisecond
	backoff := poll
	courseID := s.t.CourseID
	if courseID == "" {
		id, cat, err := s.c.FindCourseID(s.t.CourseCode)
		if err != nil {
			courseID = DefaultCourseID(s.t.CourseCode)
			s.emit("warn", "couldn't look up %s's course id (%v); guessing %s", s.t.CourseCode, err, courseID)
		} else {
			courseID = id
			s.emit("info", "%s is %s (category %s)", s.t.CourseCode, id, cat)
		}
	}
	s.emit("info", "hunting %s (%s) every %s", s.t.CourseCode, courseID, poll)
	alerted := map[string]bool{}
	for polls := 1; ; polls++ {
		select {
		case <-s.stop:
			s.finish(false, "stopped")
			return
		default:
		}
		s.c.pollTurn()
		t0 := time.Now()
		var p *CoursePage
		var err error
		s.c.Shared(func() { p, err = s.c.CoursePage(courseID) })
		if err != nil {
			if errors.Is(err, ErrSectionsHidden) {
				s.finish(false, "you already hold %s — refresh My Courses and snipe again to use in-place modify", s.t.CourseCode)
				return
			}
			if p != nil && p.Info != "" {
				s.finish(false, "portal: %s", p.Info)
				return
			}
			s.emit("err", "poll: %v (retry in %s)", err, backoff)
			if !s.wait(backoff) {
				s.finish(false, "stopped")
				return
			}
			if backoff < 5*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = poll
		out, gone := s.swapOut()
		cands := FilterSections(p.Theory, s.t.SlotPref)
		var hit *Section
		var hitOut *Course
		var hitGone map[string]bool
		for i := range cands {
			sec := cands[i]
			if s.t.ClassID != "" && BareClassID(sec.ClassID) != BareClassID(s.t.ClassID) {
				continue
			}
			if !s.facultyOK(sec.Faculty, sec.Venue) || sec.Seats <= 0 {
				continue
			}
			// clashes with the swap-out course are fine: it leaves in the swap.
			// With none named, a section in the slot of ONE course you hold
			// (and its lab) swaps that course out.
			var secOut *Course
			secGone := gone
			if s.clashKept(sec.Slot, gone) != nil {
				if out != nil {
					continue
				}
				if secOut, secGone = s.autoSwapOut(sec.Slot); secOut == nil {
					continue
				}
			}
			better := hit == nil || (secOut == nil && hitOut != nil) ||
				((secOut == nil) == (hitOut == nil) && sec.Seats > hit.Seats)
			if better {
				hit, hitOut, hitGone = &cands[i], secOut, secGone
			}
		}
		if hit != nil && hitOut != nil {
			out, gone = hitOut, hitGone
		}
		if polls == 1 {
			s.emit("info", "%d sections, %d in your slot filter", len(p.Theory), len(cands))
			for _, sec := range SortSections(p.Theory, s.t.SlotPref) {
				tag := ""
				if h := s.clashKept(sec.Slot, nil); h != nil {
					tag = " — clashes " + h.CourseCode
					if o, _ := s.autoSwapOut(sec.Slot); o != nil && s.t.SwapOut == "" {
						tag += " (would swap it out)"
					}
				}
				seats := fmt.Sprintf("%3d seats", sec.Seats)
				if sec.Full {
					seats = "full"
				}
				s.emit("info", "  %-10s %-9s %-28s %s%s", sec.Slot, sec.Venue, sec.Faculty, seats, tag)
			}
			if out != nil {
				s.emit("info", "swap mode: %s is dropped only once a seat (and a compatible lab) is confirmed", out.CourseCode)
			}
		}
		var watched []Section
		for _, sec := range cands {
			if (s.t.ClassID == "" || BareClassID(sec.ClassID) == BareClassID(s.t.ClassID) || sec.Full) && s.facultyOK(sec.Faculty, sec.Venue) {
				watched = append(watched, sec)
			}
		}
		next := s.pace(poll, t0)
		s.status(polls, time.Since(t0), s.seatSummary(watched), hit != nil, next)
		if hit == nil {
			if !s.wait(next) {
				s.finish(false, "stopped")
				return
			}
			continue
		}
		labOK := func(l Section) bool {
			if s.t.LabClassID != "" && BareClassID(l.ClassID) != BareClassID(s.t.LabClassID) {
				return false
			}
			return s.clashKept(l.Slot, gone) == nil
		}
		needSwap := out != nil && s.clashKept(hit.Slot, nil) != nil
		if !needSwap && out != nil && p.NeedsLab() {
			// theory fits beside the swap-out course; does a lab fit too?
			var sel *CoursePage
			var err error
			s.c.Shared(func() { sel, err = s.c.SelectTheory(*hit) })
			if err == nil && pickLab(sel, "", s.t.LabSlotPref, func(l Section) bool { return s.clashKept(l.Slot, nil) == nil }) == nil {
				needSwap = true
			}
		}
		if needSwap {
			if !s.cfg.AllowDrop {
				if !alerted[hit.ClassID] {
					alerted[hit.ClassID] = true
					s.emit("ok", "SEAT: %s %s %s — %d free. Taking it means dropping %s, and drops are off (Settings → Drops): watching only", hit.Slot, hit.Venue, hit.Faculty, hit.Seats, out.CourseCode)
				}
				s.wait(poll)
				continue
			}
			s.emit("ok", "SEAT: %s %s %s — %d free; swapping out %s", hit.Slot, hit.Venue, hit.Faculty, hit.Seats, out.CourseCode)
			op := SwapOp{Out: *out, Registered: s.held, Target: p, Theory: *hit, LabPref: s.t.LabSlotPref, LabOK: labOK, AllowDrop: s.cfg.AllowDrop}
			err := op.Run(s.c, func(st OpStep) {
				lvl := map[string]string{"ok": "ok", "warn": "warn"}[st.Status]
				if lvl == "" {
					lvl = "err"
				}
				s.emit(lvl, "%s: %s (%s)", st.Step, st.Detail, st.Took.Round(time.Millisecond))
			})
			switch {
			case err == nil:
				s.finish(true, "SWAPPED %s → %s %s (%s)", out.CourseCode, s.t.CourseCode, hit.Slot, hit.Faculty)
				return
			case errors.Is(err, ErrNoSeat):
				s.wait(poll) // seat vanished before anything was dropped; keep watching
				continue
			default:
				s.finish(false, "swap stopped: %v — check the log above", err)
				return
			}
		}
		s.emit("ok", "SEAT: %s %s %s — %d free; registering", hit.Slot, hit.Venue, hit.Faculty, hit.Seats)
		var res RegisterResult
		var lab *Section
		s.c.exclusive(func() {
			res, lab, err = s.c.registerSection(p, *hit, s.t.LabClassID, s.t.LabSlotPref, func(l Section) bool { return s.clashKept(l.Slot, nil) == nil })
		})
		if err == nil && res.OK && !res.Already {
			extra := ""
			if lab != nil {
				extra = " + lab " + lab.Slot
			}
			s.finish(true, "REGISTERED %s %s%s (%s) in %s", s.t.CourseCode, hit.Slot, extra, hit.Faculty, res.Took.Round(time.Millisecond))
			return
		}
		s.emit("err", "register: %s", errMsg(res, err))
		s.wait(poll)
	}
}

func errMsg(r RegisterResult, err error) string {
	if err != nil {
		return err.Error()
	}
	return r.Msg
}

// swapOut returns the held course the target may replace (and the codes that
// leave with it: its co-requisite lab/theory).
func (s *Sniper) swapOut() (*Course, map[string]bool) {
	code := strings.ToUpper(strings.TrimSpace(s.t.SwapOut))
	if code == "" {
		return nil, nil
	}
	for i := range s.held {
		if s.held[i].CourseCode == code {
			gone := map[string]bool{code: true}
			if p := CoreqPartner(code, s.held); p != nil {
				gone[p.CourseCode] = true
			}
			return &s.held[i], gone
		}
	}
	return nil, nil
}

// autoSwapOut: when every held course clashing with slot is one course (and
// its co-requisite lab/theory), that course and the codes leaving with it.
func (s *Sniper) autoSwapOut(slot string) (*Course, map[string]bool) {
	var out *Course
	for i := range s.held {
		h := &s.held[i]
		if h.CourseCode == s.t.CourseCode || CoreqPartner(s.t.CourseCode, []Course{*h}) != nil || !SlotsClash(h.Slot, slot) {
			continue
		}
		switch {
		case out == nil:
			out = h
		case out.CourseCode == h.CourseCode || CoreqPartner(out.CourseCode, []Course{*h}) != nil:
		default:
			return nil, nil // clashes with two different courses
		}
	}
	if out == nil {
		return nil, nil
	}
	gone := map[string]bool{out.CourseCode: true}
	if p := CoreqPartner(out.CourseCode, s.held); p != nil {
		gone[p.CourseCode] = true
	}
	return out, gone
}

// clashKept reports a clash with a held course you'd keep (skips the target
// itself and anything leaving in a swap).
func (s *Sniper) clashKept(slot string, gone map[string]bool) *Course {
	for i := range s.held {
		h := s.held[i]
		if gone[h.CourseCode] || h.CourseCode == s.t.CourseCode || CoreqPartner(s.t.CourseCode, []Course{h}) != nil {
			continue
		}
		if SlotsClash(h.Slot, slot) {
			return &h
		}
	}
	return nil
}

// Squad runs a queue of targets on one session. Each target is its own
// sniper; reads interleave, while registers/swaps take the session
// exclusively (Client.Gate). Events from all of them share one channel,
// tagged with the course code.
type Squad struct {
	Snipers []*Sniper
	Events  chan SniperEvent
}

func NewSquad(c *Client, cfg Config, targets []SnipeTarget, held []Course) *Squad {
	q := &Squad{Events: make(chan SniperEvent, 1024)}
	for _, t := range targets {
		s := newSniper(c, cfg, t, held)
		s.Events = q.Events
		if len(targets) > 1 {
			s.tag = "[" + strings.TrimSpace(s.t.CourseCode+" "+s.t.SlotPref) + "] "
		}
		q.Snipers = append(q.Snipers, s)
	}
	for _, s := range q.Snipers {
		s.onWin = func(w *Sniper) {
			for _, o := range q.Snipers {
				if o != w && o.t.CourseCode == w.t.CourseCode && o.Running() {
					o.Stop()
				}
			}
		}
	}
	return q
}

func (q *Squad) Start() {
	for i, s := range q.Snipers {
		s.Start()
		if i < len(q.Snipers)-1 {
			time.Sleep(50 * time.Millisecond) // stagger first polls
		}
	}
}

func (q *Squad) Stop() {
	for _, s := range q.Snipers {
		s.Stop()
	}
}

func (q *Squad) Running() bool {
	for _, s := range q.Snipers {
		if s.Running() {
			return true
		}
	}
	return false
}

// loopReseat snipes another section of a course you hold that the portal
// won't Modify. Its sections are hidden while you hold it, so each attempt
// drops your class, reads the page, takes the target if it has a seat and
// otherwise puts your class straight back (ReseatOp). Attempts are spaced
// ReseatSec apart (default 20 s) because each one opens your seat briefly.
// Any attempt that doesn't end with you verified in a class stops the sniper.
func (s *Sniper) loopReseat(h Course, why string) {
	every := time.Duration(s.cfg.ReseatSec) * time.Second
	if every < 5*time.Second {
		every = 20 * time.Second
	}
	s.emit("warn", "portal won't modify %s (%s): each check drops your class, reads the sections and re-registers yours unless the target has a seat — one check every %s", h.CourseCode, why, every)
	choice := func(sec Section) *SnipeChoice {
		for i := range s.t.Choices {
			if BareClassID(s.t.Choices[i].ClassID) == BareClassID(sec.ClassID) {
				return &s.t.Choices[i]
			}
		}
		return nil
	}
	want := func(sec Section) bool {
		if len(s.t.Choices) > 0 {
			return choice(sec) != nil
		}
		if s.t.ClassID != "" {
			return BareClassID(sec.ClassID) == BareClassID(s.t.ClassID)
		}
		if len(FilterSections([]Section{sec}, s.t.SlotPref)) == 0 || !s.facultyOK(sec.Faculty, sec.Venue) {
			return false
		}
		return s.clashWithHeld(sec.Slot, "") == nil
	}
	for n := 1; ; n++ {
		select {
		case <-s.stop:
			s.finish(false, "stopped")
			return
		default:
		}
		fresh := s.held
		var ferr error
		s.c.Shared(func() { fresh, _, ferr = s.c.RegisteredCourses() })
		if ferr != nil {
			s.emit("err", "View/Modify: %v (retry in %s)", ferr, every)
			if !s.wait(every) {
				s.finish(false, "stopped")
				return
			}
			continue
		}
		var cur *Course
		for i := range fresh {
			if fresh[i].CourseCode == h.CourseCode {
				cur = &fresh[i]
			}
		}
		if cur == nil {
			s.finish(false, "%s is no longer registered — stopped (check View/Modify)", h.CourseCode)
			return
		}
		critical := false
		op := ReseatOp{Held: *cur, Registered: fresh, Want: want, LabClass: s.t.LabClassID, LabPref: s.t.LabSlotPref, AllowDrop: true}
		if len(s.t.Choices) > 0 {
			op.LabFor = func(sec Section) (string, string) {
				if ch := choice(sec); ch != nil {
					return ch.LabClassID, ch.LabSlot
				}
				return "", ""
			}
		}
		got, page, err := op.Run(s.c, func(st OpStep) {
			lvl := map[string]string{"ok": "info", "warn": "warn"}[st.Status]
			if lvl == "" {
				lvl, critical = "err", true
			}
			s.emit(lvl, "#%d %s: %s (%s)", n, st.Step, st.Detail, st.Took.Round(time.Millisecond))
		})
		if page != nil {
			var watched []Section
			for _, sec := range page.Theory {
				if want(sec) {
					watched = append(watched, sec)
				}
			}
			s.status(n, 0, s.seatSummary(watched), got != nil, every)
		}
		if n == 1 && page != nil {
			for _, sec := range SortSections(page.Theory, s.t.SlotPref) {
				s.emit("info", "  %-10s %-9s %-28s %3d seats", sec.Slot, sec.Venue, sec.Faculty, sec.Seats)
			}
		}
		switch {
		case err == nil && got != nil:
			s.finish(true, "SWITCHED %s to %s %s (%s)", h.CourseCode, got.Slot, got.Venue, got.Faculty)
			return
		case errors.Is(err, ErrReseatNoSeat) && !critical:
			// back in your own class, verified
		default:
			s.finish(false, "stopped after check #%d: %v — check View/Modify", n, err)
			return
		}
		if !s.wait(every) {
			s.finish(false, "stopped")
			return
		}
	}
}

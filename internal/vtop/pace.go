package vtop

import (
	"fmt"
	"math/rand"
	"strings"
	"time"
)

// Polling pace. Watching is read-only, but a steady fast stream of requests
// from one session is what gets accounts soft-locked or IPs throttled, so:
//   - each target polls every PollMs (default 0.5 s, floor 0.25 s) with ±25%
//     random jitter, so requests don't tick like a metronome;
//   - all targets on the session share pollGap: poll reads are spaced at
//     least that far apart however many targets run (actions — register,
//     drop, re-add — never wait for it).

const pollGap = 250 * time.Millisecond

// pollTurn blocks until this session may send its next poll read.
func (c *Client) pollTurn() {
	c.pollMu.Lock()
	defer c.pollMu.Unlock()
	if d := time.Until(c.lastPoll.Add(pollGap)); d > 0 {
		time.Sleep(d)
	}
	c.lastPoll = time.Now()
}

// pace returns how long to wait before the next poll: poll ±25%, minus the
// time the last one took.
func (s *Sniper) pace(poll time.Duration, t0 time.Time) time.Duration {
	j := time.Duration((rand.Float64()*0.5 - 0.25) * float64(poll))
	d := poll + j - time.Since(t0)
	if d < 0 {
		d = 0
	}
	return d
}

func (s *Sniper) key() string {
	return s.t.CourseCode + "|" + s.t.SlotPref + "|" + s.t.FacultyPref + "|" + s.t.ClassID
}

// status sends the live line for this target (replaced each poll, not logged).
func (s *Sniper) status(n int, took time.Duration, summary string, free bool, next time.Duration) {
	state := "no seat"
	if free {
		state = "SEAT FREE"
	}
	msg := fmt.Sprintf("%s%s · poll #%d", s.tag, state, n)
	if took > 0 {
		msg += " (" + took.Round(time.Millisecond).String() + ")"
	}
	msg += " · " + summary
	if !free {
		msg += fmt.Sprintf(" · next in %.1fs", next.Seconds())
	}
	select {
	case s.Events <- SniperEvent{At: time.Now(), Level: "status", Key: s.key(), Msg: msg}:
	default:
	}
}

// seatSummary: the watched sections' seats, e.g. "F2 J.DOE full, F2 R.ROE 3".
func (s *Sniper) seatSummary(secs []Section) string {
	if len(secs) == 0 {
		return "no matching section listed"
	}
	var parts []string
	for i, sec := range secs {
		if i == 3 {
			parts = append(parts, fmt.Sprintf("+%d more", len(secs)-3))
			break
		}
		seats := fmt.Sprintf("%d", sec.Seats)
		if sec.Full || sec.Seats <= 0 {
			seats = "full"
		}
		p := fmt.Sprintf("%s %s %s", sec.Slot, Trunc(sec.Faculty, 14), seats)
		if sec.Seats > 0 {
			if h := s.clashKept(sec.Slot, nil); h != nil {
				if o, _ := s.autoSwapOut(sec.Slot); o == nil || (s.t.SwapOut == "" && !s.cfg.AllowDrop) {
					p += " (clashes " + h.CourseCode + ")"
				}
			}
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, ", ")
}

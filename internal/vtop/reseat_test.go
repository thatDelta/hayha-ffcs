package vtop

import (
	"strings"
	"testing"
	"time"
)

func heldList(t *testing.T, c *Client) []Course {
	var out []Course
	for _, v := range heldMap(t, c) {
		out = append(out, v)
	}
	return out
}

// addSection adds a section to the fake catalog for one test.
func addSection(t *testing.T, code, id string, fc fakeCourse) {
	old := fakeCatalog[code]
	fakeCatalog[code] = append(append([]struct {
		id string
		fakeCourse
	}(nil), old...), struct {
		id string
		fakeCourse
	}{id, fc})
	t.Cleanup(func() {
		if old == nil {
			delete(fakeCatalog, code)
		} else {
			fakeCatalog[code] = old
		}
	})
}

// A different course in the slot of a course you hold: the sniper swaps
// that course out by itself (no swap-out typed), once a seat is confirmed.
func TestSniperAutoSwapSameSlot(t *testing.T) {
	fp, c, cfg := setup(t)
	t.Setenv("HOME", t.TempDir())
	addSection(t, "BECE201L", "CH2026279907001", fakeCourse{"BECE201L", "TH", "E2+TE2", "AB2-101", "PROF NEW", "E2/L39/L56/L52/TE2"})
	fp.seats["CH2026279907001"] = 2
	login(t, c)
	cfg.AllowDrop = true
	s := newSniper(c, cfg, SnipeTarget{CourseCode: "BECE201L"}, heldList(t, c))
	s.Start()
	defer s.Stop()
	waitDone(t, s, true)
	if fp.held["BECE201L"] != "CH2026279907001" {
		t.Fatalf("target not registered: %v", fp.held)
	}
	if _, still := fp.held["BMGT102L"]; still {
		t.Fatalf("clashing course should have been swapped out: %v", fp.held)
	}
}

// Without drops on, the same-slot section is only alerted, never swapped.
func TestSniperAutoSwapNeedsDrops(t *testing.T) {
	fp, c, cfg := setup(t)
	addSection(t, "BECE201L", "CH2026279907001", fakeCourse{"BECE201L", "TH", "E2+TE2", "AB2-101", "PROF NEW", "E2/L39/L56/L52/TE2"})
	fp.seats["CH2026279907001"] = 2
	login(t, c)
	cfg.AllowDrop = false
	s := newSniper(c, cfg, SnipeTarget{CourseCode: "BECE201L"}, heldList(t, c))
	s.Start()
	alerted := false
	deadline := time.After(10 * time.Second)
wait:
	for {
		select {
		case ev := <-s.Events:
			if strings.Contains(ev.Msg, "drops are off") {
				alerted = true
				break wait
			}
		case <-deadline:
			break wait
		}
	}
	s.Stop()
	if !alerted || fp.dropCalls != 0 || fp.held["BMGT102L"] == "" {
		t.Fatalf("alerted=%v drops=%d held=%v", alerted, fp.dropCalls, fp.held)
	}
}

// Theory+lab course you hold (Modify refused): the sniper drops, reads the
// page, takes the wanted section with a lab, verified.
func TestSniperReseatCoreq(t *testing.T) {
	fp, c, cfg := setup(t)
	t.Setenv("HOME", t.TempDir())
	addSection(t, "BCSE307L", "CH2026279901843", fakeCourse{"BCSE307L", "TH", "D1+TD1", "AB3-605", "OTHER", "D1/L1/TD1"})
	fp.seats["CH2026279901843"] = 3
	fp.seats["CH2026279901850"] = 1
	login(t, c)
	cfg.AllowDrop = true
	s := newSniper(c, cfg, SnipeTarget{CourseCode: "BCSE307L", ClassID: "CH2026279901843"}, heldList(t, c))
	s.Start()
	defer s.Stop()
	waitDone(t, s, true)
	if fp.held["BCSE307L"] != "CH2026279901843" || fp.held["BCSE307P"] == "" {
		t.Fatalf("not switched with its lab: %v", fp.held)
	}
	if fp.outOfOrder != 0 {
		t.Fatalf("out-of-order selects: %d", fp.outOfOrder)
	}
}

// No seat in the wanted section: your exact class (and lab) comes back.
func TestReseatPutsYouBack(t *testing.T) {
	fp, c, _ := setup(t)
	t.Setenv("HOME", t.TempDir())
	addSection(t, "BCSE307L", "CH2026279901843", fakeCourse{"BCSE307L", "TH", "D1+TD1", "AB3-605", "OTHER", "D1/L1/TD1"})
	fp.seats["CH2026279901843"] = 0
	login(t, c)
	h := heldMap(t, c)
	var steps []OpStep
	got, page, err := ReseatOp{Held: h["BCSE307L"], Registered: heldList(t, c), AllowDrop: true,
		Want: func(s Section) bool { return BareClassID(s.ClassID) == "CH2026279901843" }}.Run(c, func(s OpStep) {
		steps = append(steps, s)
		t.Logf("%-10s %-6s %s", s.Step, s.Status, s.Detail)
	})
	if err != ErrReseatNoSeat || got != nil || page == nil || len(page.Theory) != 2 {
		t.Fatalf("got=%v err=%v page=%v", got, err, page)
	}
	if fp.held["BCSE307L"] != "CH2026279901842" || fp.held["BCSE307P"] != "CH2026279901850" || fp.dropCalls != 1 {
		t.Fatalf("not restored exactly: %v drops=%d", fp.held, fp.dropCalls)
	}
}

// If the course page can't be reached in any category, nothing is dropped.
func TestNoDropWithoutWayBack(t *testing.T) {
	fp, c, _ := setup(t)
	t.Setenv("HOME", t.TempDir())
	fp.noPage = map[string]bool{"BMGT102L": true}
	login(t, c)
	h := heldMap(t, c)
	var steps []OpStep
	err := (DropOp{Held: h["BMGT102L"], Registered: heldList(t, c), AllowDrop: true}).Run(c, func(s OpStep) { steps = append(steps, s) })
	if err == nil || fp.dropCalls != 0 || fp.held["BMGT102L"] == "" {
		t.Fatalf("err=%v drops=%d held=%v steps=%+v", err, fp.dropCalls, fp.held, steps)
	}
}

// A full section listed without a radio is still shown (watch-only), and
// doesn't hide the "already registered" state.
func TestFullRowWithoutRadio(t *testing.T) {
	page := `<table><tr><th>Slot</th><th>Venue</th><th>Faculty</th><th>Available</th></tr>
<tr><td>F1+TF1</td><td>AB1-101</td><td>JANE DOE</td><td><input type="radio" name="classnbr1" value="GEN/CH1" data-parameter2="1"> <span>4</span></td></tr>
<tr><td>F2+TF2</td><td>AB1-102</td><td>JOHN ROE</td><td>Full</td></tr></table>`
	p := parseCoursePage(page)
	if len(p.Theory) != 2 {
		t.Fatalf("want 2 sections, got %+v", p.Theory)
	}
	var full *Section
	for i := range p.Theory {
		if p.Theory[i].Full {
			full = &p.Theory[i]
		}
	}
	if full == nil || full.Slot != "F2+TF2" || full.Faculty != "JOHN ROE" || full.Seats != 0 || full.ClassID != "" {
		t.Fatalf("full row = %+v", full)
	}
	if p.FindClass("") != nil {
		t.Fatal("FindClass(\"\") must not match a full row")
	}
	held := parseCoursePage(`<script>var infoMessage = "You had already registered this course.";</script>`)
	if held.hasClasses() || !held.AlreadyRegistered() {
		t.Fatal("already-registered page must stay hidden")
	}
}

// Live shape (BCSE303L, 2026-12-04; names/ids made up): full sections have
// no radio, "Full" in the seats cell, and still carry a hidden clash input.
func TestFullRowLiveShape(t *testing.T) {
	page := `<table><tr><th rowspan="2">Slot</th><th rowspan="2">Venue</th><th rowspan="2">Faculty</th></tr><tr><th>Available</th></tr>
<tr><td colspan="5">Theory Slots</td></tr>
<tr><td>B2+TB2</td><td>AB1-701</td><td>PROF ONE</td><input type="hidden" id="clashSlots1" value="B2/TB2"/><td><input type="radio" name="classnbr1" value="GEN/CH2026279900001"> <span>10</span></td></tr>
<tr><td>B1+TB1</td><td>AB1-701</td><td>PROF TWO</td><input type="hidden" id="clashSlots1" value="B1/TB1"/><td>Full</td></tr>
<tr><td>B1+TB1</td><td>AB1-702</td><td>PROF THREE</td><input type="hidden" id="clashSlots1" value="B1/TB1"/><td><input type="radio" name="classnbr1" value="GEN/CH2026279900002"> <span>1</span></td></tr>
</table>`
	p := parseCoursePage(page)
	if len(p.Theory) != 3 {
		t.Fatalf("want 3 sections, got %+v", p.Theory)
	}
	byFac := map[string]Section{}
	for _, s := range p.Theory {
		byFac[s.Faculty] = s
	}
	if s := byFac["PROF TWO"]; !s.Full || s.Slot != "B1+TB1" || s.Venue != "AB1-701" {
		t.Fatalf("full row = %+v", s)
	}
	if s := byFac["PROF THREE"]; s.Full || s.Seats != 1 || s.ClashSlot != "B1/TB1" {
		t.Fatalf("radio row after a full one = %+v", s)
	}
	if s := byFac["PROF ONE"]; s.Seats != 10 || s.ClashSlot != "B2/TB2" {
		t.Fatalf("first row = %+v", s)
	}
}

// Reading a theory+lab course you hold also reads each section's labs, and
// you end up back in your exact class and lab.
func TestReseatPeekReadsLabs(t *testing.T) {
	fp, c, _ := setup(t)
	t.Setenv("HOME", t.TempDir())
	addSection(t, "BCSE307L", "CH2026279901843", fakeCourse{"BCSE307L", "TH", "D1+TD1", "AB3-605", "OTHER", "D1/L1/TD1"})
	addSection(t, "BCSE307P", "CH2026279901851", fakeCourse{"BCSE307P", "LO", "L31+L32", "AB1-313", "OTHER", "L31/L32"})
	fp.seats["CH2026279901843"] = 3
	login(t, c)
	h := heldMap(t, c)
	_, page, err := ReseatOp{Held: h["BCSE307L"], Registered: heldList(t, c), AllowDrop: true}.Run(c, func(s OpStep) {
		t.Logf("%-8s %-6s %s", s.Step, s.Status, s.Detail)
	})
	if err != nil || page == nil {
		t.Fatalf("peek: %v", err)
	}
	labs := page.LabsFor(*page.FindClass("CH2026279901843"))
	if len(labs) != 2 {
		t.Fatalf("labs for the other section: %+v", labs)
	}
	if fp.held["BCSE307L"] != "CH2026279901842" || fp.held["BCSE307P"] != "CH2026279901850" || fp.outOfOrder != 0 {
		t.Fatalf("not restored exactly: %v outOfOrder=%d", fp.held, fp.outOfOrder)
	}
}

// One sniper target with several choices registers the chosen lab.
func TestSniperReseatChosenLab(t *testing.T) {
	fp, c, cfg := setup(t)
	t.Setenv("HOME", t.TempDir())
	addSection(t, "BCSE307L", "CH2026279901843", fakeCourse{"BCSE307L", "TH", "D1+TD1", "AB3-605", "OTHER", "D1/L1/TD1"})
	addSection(t, "BCSE307P", "CH2026279901851", fakeCourse{"BCSE307P", "LO", "L31+L32", "AB1-313", "OTHER", "L31/L32"})
	fp.seats["CH2026279901843"] = 3
	fp.seats["CH2026279901851"] = 1
	login(t, c)
	cfg.AllowDrop = true
	tg := SnipeTarget{CourseCode: "BCSE307L", Choices: []SnipeChoice{{ClassID: "CH2026279901843", LabClassID: "GEN/CH2026279901851"}}}
	s := newSniper(c, cfg, tg, heldList(t, c))
	s.Start()
	defer s.Stop()
	waitDone(t, s, true)
	if fp.held["BCSE307L"] != "CH2026279901843" || fp.held["BCSE307P"] != "CH2026279901851" {
		t.Fatalf("want the chosen theory and lab: %v", fp.held)
	}
}

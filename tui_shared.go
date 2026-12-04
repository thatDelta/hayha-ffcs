package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// renderTimetable draws the VIT grid: each day has a THEORY and a LAB row,
// 12 periods with lunch between 6 and 7. With a cart, courses a cart item
// would replace are hidden, cart slots are pink, and overlaps are red.
func renderTimetable(courses []Course, cart []cartItem, width int) string {
	gone := map[string]bool{}
	for _, it := range cart {
		for _, r := range it.Replaces {
			gone[r] = true
		}
		gone[it.Course.CourseCode] = true // a cart pick replaces your own section of it
	}
	slotOwner := map[string]Course{}
	for _, c := range courses {
		if len(cart) > 0 && gone[c.CourseCode] {
			continue
		}
		for _, p := range c.SlotParts() {
			slotOwner[p] = c
		}
	}
	cartOwner := map[string]Course{}
	cartClash := map[string]bool{}
	for _, it := range cart {
		for _, p := range splitSlot(it.Course.Slot) {
			if _, dup := cartOwner[p]; dup {
				cartClash[p] = true
			}
			cartOwner[p] = it.Course
		}
	}
	cw := 9
	if width > 0 {
		cw = (width - 12) / 13
		if cw > 12 {
			cw = 12
		}
		if cw < 5 {
			cw = 5
		}
	}
	pad := func(s string, w int) string {
		r := []rune(s)
		if len(r) > w-1 {
			r = r[:w-1]
		}
		return string(r) + strings.Repeat(" ", w-len(r))
	}
	short := func(code string) string {
		if len(code) > cw-2 && cw > 3 {
			return code[len(code)-(cw-2):] // "332L" beats "BCS"
		}
		return code
	}
	var b strings.Builder
	b.WriteString(strings.Repeat(" ", 10))
	for i, t := range theoryTimes {
		if i == 6 {
			b.WriteString(lunchStyle.Render(pad("", cw)))
		}
		b.WriteString(headerStyle.Render(pad(t.Start, cw)))
	}
	b.WriteString("\n")
	days := []string{"MON", "TUE", "WED", "THU", "FRI", "SAT", "SUN"}
	for d, day := range days {
		for row, kind := range []string{"TH", "LAB"} {
			sm := theorySlotMap
			if row == 1 {
				sm = labSlotMap
			}
			label := "    "
			if row == 0 {
				label = day + " "
			}
			b.WriteString(accentStyle.Render(label) + dimStyle.Render(pad(kind, 6)))
			for pi, pk := range periodKeys {
				if pi == 6 {
					b.WriteString(lunchStyle.Render(pad("┊", cw)))
				}
				slot := sm[pk][d]
				c, mine := slotOwner[slot]
				k, inCart := cartOwner[slot]
				switch {
				case slot == "-":
					b.WriteString(dimStyle.Render(pad("·", cw)))
				case (mine && inCart) || cartClash[slot]:
					b.WriteString(occClash.Render(pad("✗"+short(k.CourseCode), cw-1)) + " ")
				case inCart:
					b.WriteString(occCart.Render(pad(short(k.CourseCode), cw-1)) + " ")
				case mine:
					st := occTheory
					if row == 1 {
						st = occLab
					}
					b.WriteString(st.Render(pad(short(c.CourseCode), cw-1)) + " ")
				default:
					b.WriteString(dimStyle.Render(pad(slot, cw)))
				}
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("\n" + occTheory.Render(" theory ") + " " + occLab.Render(" lab "))
	if len(cart) > 0 {
		b.WriteString(" " + occCart.Render(" cart ") + " " + occClash.Render(" ✗ clash "))
	}
	b.WriteString("\n\n")
	for _, c := range courses {
		mark := successStyle.Render("●")
		if len(cart) > 0 && gone[c.CourseCode] {
			mark = errStyle.Render("−")
		}
		b.WriteString(fmt.Sprintf(" %s %-9s %-14s %-10s %s\n", mark, c.CourseCode, c.Slot, c.Venue, dimStyle.Render(c.Faculty)))
	}
	for _, it := range cart {
		note := ""
		if len(it.Replaces) > 0 {
			note = warnStyle.Render("  replaces " + strings.Join(it.Replaces, ","))
		}
		b.WriteString(fmt.Sprintf(" %s %-9s %-14s %-10s %s%s\n", lipgloss.NewStyle().Foreground(cPink).Render("◆"), it.Course.CourseCode, it.Course.Slot, it.Course.Venue, dimStyle.Render(it.Course.Faculty), note))
	}
	return b.String()
}

// demoCourses mirrors a real timetable, for --demo (offline UI check).
func demoCourses() []Course {
	mk := func(code, typ, slot, venue string) Course {
		return Course{CourseCode: code, CourseType: typ, Slot: slot, Venue: venue,
			CourseID: "CH_" + code + "_00100", CourseCat: "PCC", ClassIDs: []string{"CH20262705" + fmt.Sprintf("%05d", len(code+slot)*137)}}
	}
	return []Course{
		mk("BCSE332L", "TH", "A2+TA2", "AB3-603"),
		mk("BSTS302P", "SS", "F2+TF2", "AB3-509"),
		mk("BCSE309L", "TH", "D2+TD2", "AB3-604"),
		mk("BCSE307L", "TH", "B2+TB2", "AB3-604"),
		mk("BCSE418L", "TH", "G2", "AB3-513"),
		mk("BMGT102L", "TH", "E2+TE2", "AB3-503"),
		mk("BCSE419L", "TH", "C2+TC2", "AB3-513"),
		mk("BCSE419P", "LO", "L3+L4", "AB1-208"),
		mk("BCSE332P", "LO", "L9+L10", "AB1-307"),
		mk("BCSE307P", "LO", "L15+L16", "AB1-208"),
		mk("BCSE309P", "LO", "L27+L28", "AB1-210"),
	}
}

// demoModify fakes a Modify screen (shape copied from a live soft-skills course).
func demoModify(c Course) *ModifyPage {
	rows := []struct {
		slot, venue, fac string
		seats            int
	}{
		{"C2+TC2", "AB2-304", "FACE (APT)", 42}, {"D2+TD2", "AB3-504", "FACE (APT)", 38},
		{"D1+TD1", "AB3-503", "FACE (APT)", 25}, {"F2+TF2", "AB3-605", "FACE (APT)", 4},
		{"F2+TF2", "AB3-603", "FACE (APT)", 2}, {"F2+TF2", "AB3-609", "FACE (APT)", 1},
		{"D1+TD1", "AB3-406", "ETHNUS (APT)", 1}, {c.Slot, c.Venue, "CURRENT", 0},
	}
	m := &ModifyPage{OldClassID: "CH2026270500000", GCourseType: c.CourseType, MailOTP: "x"}
	for i, r := range rows {
		id := fmt.Sprintf("CH20262705%05d", i+1)
		if r.fac == "CURRENT" {
			id = m.OldClassID
		}
		m.Options = append(m.Options, ModOption{Value: id + "," + c.CourseID + ",SS,", ClassID: id, Slot: r.slot, Venue: r.venue, Faculty: r.fac, Seats: r.seats})
	}
	return m
}

func trunc(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

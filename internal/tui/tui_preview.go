package tui

import (
	"fmt"
	"strings"

	. "github.com/thatDelta/hayha-ffcs/internal/vtop"
)

// The preview is a simulation: your timetable with the highlighted section
// (and the lab you pick) in place of your current class. Nothing is sent;
// esc leaves everything as it is.

// previewCart: the section as a timetable item, and what it would replace.
func (m model) previewCart(r secRow, lab *Section) CartItem {
	slot := r.Sec.Slot
	if lab != nil && lab.Slot != "" {
		slot += "+" + lab.Slot
	}
	it := CartItem{Course: Course{CourseCode: m.course.CourseCode, Slot: slot, Venue: r.Sec.Venue, Faculty: r.Sec.Faculty}}
	if m.held {
		if p := CoreqPartner(m.course.CourseCode, m.courses); p != nil {
			it.Replaces = append(it.Replaces, p.CourseCode)
		}
	}
	if r.SwapCode != "" {
		it.Replaces = append(it.Replaces, r.SwapCode)
		if p := CoreqPartner(r.SwapCode, m.courses); p != nil {
			it.Replaces = append(it.Replaces, p.CourseCode)
		}
	}
	if m.mode == modeCredits && m.donor.CourseCode != "" {
		it.Replaces = append(it.Replaces, m.donor.CourseCode)
	}
	return it
}

// labClash: a held course (other than this one, its lab and anything it
// replaces) that the lab clashes with.
func (m model) labClash(l Section, it CartItem) string {
	gone := map[string]bool{m.course.CourseCode: true}
	for _, c := range it.Replaces {
		gone[c] = true
	}
	for _, h := range m.courses {
		if !gone[h.CourseCode] && SlotsClash(h.Slot, l.Slot) {
			return h.CourseCode
		}
	}
	return ""
}

func (m model) viewPreview() string {
	var b strings.Builder
	r := m.rows[m.prevRow]
	labs := m.page.LabsFor(r.Sec)
	var lab *Section
	if m.labCur < len(labs) {
		lab = &labs[m.labCur]
	}
	it := m.previewCart(r, lab)
	b.WriteString(headerStyle.Render("Preview") + dimStyle.Render("   a simulation — nothing is sent, your course stays as it is") + "\n\n")

	// now → new
	now := m.course.Slot
	if m.held {
		if p := CoreqPartner(m.course.CourseCode, m.courses); p != nil {
			now += " + lab " + p.Slot
		}
		b.WriteString(dimStyle.Render("now  ") + textStyle.Render(fmt.Sprintf("%-24s %-10s %s", now, m.course.Venue, m.course.Faculty)) + "\n")
	}
	newSlot := r.Sec.Slot
	if lab != nil {
		newSlot += " + lab " + lab.Slot
	}
	b.WriteString(accentStyle.Render("new  ") + textStyle.Render(fmt.Sprintf("%-24s %-10s %s", newSlot, r.Sec.Venue, r.Sec.Faculty)) + "   " + seatText(r.Sec) + "\n")
	if len(it.Replaces) > 0 && !m.held {
		b.WriteString(warnStyle.Render("replaces "+strings.Join(it.Replaces, ", ")) + "\n")
	}

	// lab choice
	if m.page.NeedsLab() {
		b.WriteString("\n" + headerStyle.Render("Lab") + dimStyle.Render("   VTOP only takes the lab of the theory's teacher") + "\n")
		if len(labs) == 0 {
			switch m.mode {
			case modeReseat:
				b.WriteString(warnStyle.Render("Its labs weren't read in time. Go back and press r to read again — this section's labs are read first.") + "\n")
			default:
				b.WriteString(dimStyle.Render("No labs listed for this section yet.") + "\n")
			}
		}
		for i, l := range labs {
			tag := ""
			if c := m.labClash(l, it); c != "" {
				tag = errStyle.Render("clashes " + c)
			}
			line := fmt.Sprintf("%-14s %-10s %-26s", l.Slot, l.Venue, Trunc(l.Faculty, 26))
			if i == m.labCur {
				b.WriteString(selStyle.Render(" ❯ "+line+" ") + " " + seatCol.Render(seatText(l)) + " " + tag + "\n")
			} else {
				b.WriteString("   " + textStyle.Render(line) + "  " + seatCol.Render(seatText(l)) + " " + tag + "\n")
			}
		}
	}

	b.WriteString("\n" + renderTimetable(m.courses, []CartItem{it}, m.innerWidth()))
	if r.Clash != "" {
		b.WriteString("\n" + errStyle.Render("Clashes with "+r.Clash+": this can't be taken."))
	}
	hints := "y go for this one · esc keep my course"
	if len(labs) > 1 {
		hints = "↑↓ pick lab · " + hints
	}
	return m.frame([]string{"Preview", m.course.CourseCode}, b.String(), hints)
}

package vtop

import "testing"

// Shape of the live AddDrop sections table (2026-12-03, embedded course),
// names and ids made up: Slot | Venue | Faculty | radio+seats.
const liveSectionsTable = `<table border="1"><thead>
<tr valign="middle"><th rowspan="2">Slot</th><th rowspan="2">Venue</th><th rowspan="2">Faculty</th></tr>
<tr valign="middle"><th>Available</th></tr>
<tr><td colspan="5"><div>Embedded Theory Slots</div></td></tr>
<tr><td>TD1</td><td>AB3-204</td><td>JANE DOE</td><input type="hidden" name="clashSlots1" id="clashSlots1" value="L16/TD1"/>
<td><input type="radio" name="classnbr1" id="classnbr1" value="GEN/CH2026279902562" data-parameter1="CH_BXXX203E_00100" data-parameter2="1" data-parameter3="ETL" data-parameter4="CH2026279902562" data-parameter5="1"> <span>33</span></td></tr>
<tr><td>TE2</td><td>AB3-209</td><td>JOHN Q PUBLIC</td>
<td><input type="radio" name="classnbr1" id="classnbr1" value="GEN/CH2026279902569" data-parameter1="CH_BXXX203E_00100" data-parameter2="2" data-parameter3="ETL" data-parameter4="CH2026279902569" data-parameter5="1"> <span>21</span></td></tr>
</thead></table>`

func TestSectionFacultyLiveLayout(t *testing.T) {
	p := parseCoursePage(liveSectionsTable)
	if len(p.Theory) != 2 {
		t.Fatalf("want 2 sections, got %d", len(p.Theory))
	}
	want := []struct {
		slot, venue, fac string
		seats            int
	}{
		{"TD1", "AB3-204", "JANE DOE", 33}, {"TE2", "AB3-209", "JOHN Q PUBLIC", 21}}
	for i, w := range want {
		s := p.Theory[i]
		if s.Slot != w.slot || s.Venue != w.venue || s.Faculty != w.fac || s.Seats != w.seats {
			t.Errorf("section %d = %q %q %q %d, want %+v", i, s.Slot, s.Venue, s.Faculty, s.Seats, w)
		}
	}
}

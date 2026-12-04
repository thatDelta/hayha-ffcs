package vtop

import (
	"os"
	"testing"

	"github.com/thatDelta/hayha-ffcs/internal/captcha"
)

func TestLoginPageFixture(t *testing.T) {
	b, err := os.ReadFile("testdata/login.html")
	if err != nil {
		t.Fatal(err)
	}
	body := string(b)
	if !isLoginPage(body) {
		t.Fatal("real login page not detected as login page")
	}
	src := extractCaptcha(body)
	if len(src) < 100 {
		t.Fatal("captcha not extracted from real login page")
	}
	if _, err := captcha.Solve(src); err != nil {
		t.Fatalf("solve real page captcha: %v", err)
	}
	if msg := loginMessage(body); msg != "" {
		t.Fatalf("expected no login message on fresh page, got %q", msg)
	}
	failed := `<form id="studLogin"></form><script>var msg = "Invalid Captcha";</script>`
	if loginMessage(failed) != "Invalid Captcha" {
		t.Fatal("login error message not parsed")
	}
}

const registeredFixture = `
<table class="table">
<tr><th>Sl.No</th><th>Course Code</th><th>Course Title</th><th>Course Type</th><th>Category</th><th>Slot</th><th>Venue</th><th>Faculty</th><th>Action</th></tr>
<tr><td>1</td><td>BCSE332L</td><td>Deep Learning</td><td>TH</td><td>PCC</td><td>A2+TA2</td><td>AB3-603</td><td>SOME FACULTY</td>
<td><button onclick="deleteCourse('CH_BCSE332L_00100','CH2026279901543')">Drop</button></td></tr>
<tr><td>2</td><td>BCSE419P</td><td>Lab Thing</td><td>LO</td><td>PCC</td><td>L3+L4</td><td>AB1-208</td><td>OTHER PERSON</td>
<td><button data-courseid="CH_BCSE419P_00100" data-classid="CH2026279909999">Drop</button></td></tr>
</table>`

func TestParseRegisteredTable(t *testing.T) {
	cs := parseRegistered(registeredFixture)
	if len(cs) != 2 {
		t.Fatalf("got %d courses: %+v", len(cs), cs)
	}
	c := cs[0]
	if c.CourseCode != "BCSE332L" || c.Slot != "A2+TA2" || c.Venue != "AB3-603" || c.CourseType != "TH" ||
		c.CourseCat != "PCC" || c.CourseID != "CH_BCSE332L_00100" || len(c.ClassIDs) != 1 || c.ClassIDs[0] != "CH2026279901543" ||
		c.Faculty != "SOME FACULTY" || c.CourseTitle != "Deep Learning" {
		t.Fatalf("bad parse: %+v", c)
	}
	if cs[1].ClassIDs[0] != "CH2026279909999" || cs[1].Slot != "L3+L4" {
		t.Fatalf("bad parse: %+v", cs[1])
	}
}

func TestParseTimetableCells(t *testing.T) {
	body := `<table><tr><td>MON</td><td>THEORY</td><td>A1</td><td>A2-BCSE332L-TH-AB3-603-ALL</td></tr>
	<tr><td>WED</td><td>THEORY</td><td>A2-BCSE332L-TH-AB3-603-ALL</td><td>TA2-BCSE332L-TH-AB3-603-ALL</td></tr>
	<tr><td>MON</td><td>LAB</td><td>L3-BCSE419P-LO-AB1-208-ALL</td><td>L4-BCSE419P-LO-AB1-208-ALL</td></tr></table>`
	cs := parseRegistered(body)
	got := map[string]Course{}
	for _, c := range cs {
		got[c.CourseCode] = c
	}
	if got["BCSE332L"].Slot != "A2+TA2" || got["BCSE332L"].Venue != "AB3-603" {
		t.Fatalf("theory: %+v", got["BCSE332L"])
	}
	if got["BCSE419P"].Slot != "L3+L4" || got["BCSE419P"].CourseType != "LO" {
		t.Fatalf("lab: %+v", got["BCSE419P"])
	}
}

const sectionsFixture = `
<table>
<tr><th>Select</th><th>Slot</th><th>Venue</th><th>Faculty</th><th>Course Type</th></tr>
<tr><td><input type="radio" name="classnbr1" value="CH2026279901543" data-parameter2="51578"><span>0</span></td>
    <td>B2+TB2</td><td>AB3-604</td><td>MONICA K M</td><td>ETL</td></tr>
<tr><td><input type="radio" name="classnbr1" value="CH2026279901545" data-parameter2="51111"><span>3</span></td>
    <td>A2+TA2</td><td>AB3-603</td><td>SRIMATHI C</td><td>ETL</td></tr>
<tr><td><input type="radio" name="classnbr1" value="CH2026279901547" data-parameter2="52222"></td>
    <td>C2+TC2</td><td>AB3-513</td><td>NO SEATS PROF</td><td>Full</td></tr>
</table>`

func TestParseSections(t *testing.T) {
	s := parseSections(sectionsFixture)
	if len(s) != 3 {
		t.Fatalf("got %d sections", len(s))
	}
	if s[0].Seats != 0 || !s[0].SeatsKnown || s[0].ERP != "51578" || s[0].Slot != "B2+TB2" || s[0].Faculty != "MONICA K M" {
		t.Fatalf("s0: %+v", s[0])
	}
	if s[1].Seats != 3 || s[1].Venue != "AB3-603" || s[1].Slot != "A2+TA2" {
		t.Fatalf("s1: %+v", s[1])
	}
	if !s[2].SeatsKnown || s[2].Seats != 0 {
		t.Fatalf("'Full' row should be 0 seats: %+v", s[2])
	}
}

func TestFindSlotIgnoresVenue(t *testing.T) {
	if got := findSlot("AB3-603 | A2+TA2"); got != "A2+TA2" {
		t.Fatalf("got %q", got)
	}
}

func TestSlotsClash(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"A2+TA2", "A2", true},
		{"A2+TA2", "B2+TB2", false},
		{"A1", "L1", true},  // MON 08:00 theory vs lab
		{"A2", "L31", true}, // MON 14:00
		{"A2+TA2", "L3+L4", false},
		{"G2", "L38", true}, // TUE period 8
		{"L3+L4", "L9+L10", false},
	}
	for _, c := range cases {
		if got := SlotsClash(c.a, c.b); got != c.want {
			t.Errorf("slotsClash(%s,%s)=%v want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestClassifyRegister(t *testing.T) {
	if ok, _, _ := classifyRegister(`<div class="alert">Successfully Registered</div>`); !ok {
		t.Fatal("success not detected")
	}
	if ok, already, _ := classifyRegister(`<script>swal({title: "Course already registered"})</script>`); !ok || !already {
		t.Fatal("already-registered not detected")
	}
	if ok, _, msg := classifyRegister(`<div class="alert">Seats are full</div>`); ok || msg != "Seats are full" {
		t.Fatalf("failure misread: ok=%v msg=%q", ok, msg)
	}
}

func TestDiscoverSafety(t *testing.T) {
	for _, ep := range []string{"viewRegisteredCourses", "viewTimeTable", "getCourseList"} {
		if !isSafeView(ep) {
			t.Errorf("%s should be crawlable", ep)
		}
	}
	for _, ep := range []string{"processDeleteConfirmationCourseRegistration", "processRegisterCourse",
		"UpdateRegisteredSlots", "viewDeleteCourse", "viewStudentLogin1", "doDrop", "logout", "viewEditSlot", "processCourseRegistration"} {
		if isSafeView(ep) {
			t.Errorf("%s must NOT be crawled", ep)
		}
	}
}

func TestParseRegisteredEmbedded(t *testing.T) {
	row := func(code, title, class, venue, slot, typ string) string {
		return `<tr><td>` + code + ` -` + title + `</td><td>4.0</td><td>Discipline Core</td><td>Regular</td><td>` + class + ` - 50001 - ` + venue + `</td><td>` + slot + `</td><td>PROF X - 50001</td><td>Registered and Approved</td>
<td><button data-parameter1="` + class + `/CH_` + code + `_00100/` + typ + `" onclick="javascript: editRegisteredSlots(this.getAttribute('data-parameter1'), this)">Modify</button></td>
<td><button data-parameter1="CH_` + code + `_00100" onclick="javascript:processDeleteCourseRegistration( this.getAttribute('data-parameter1'), this)">Delete</button></td></tr>`
	}
	body := `<table><tr><th>Course Details</th><th>Credit</th><th>Course Category</th><th>Course Option</th><th>Class Detail</th><th>Slot</th><th>Faculty</th><th>Status</th><th>Modify</th><th>Delete</th></tr>` +
		row("BECE204E", "Microprocessors - Embedded Theory", "CH2026279911111", "AB1-701", "A1+TA1", "ETH") +
		row("BECE204E", "Microprocessors - Embedded Lab", "CH2026279922222", "AB1-208", "L31+L32", "ELA") +
		row("BMGT102L", "HRM - Theory Only", "CH2026279933333", "AB3-503", "E2+TE2", "TH") + `</table>`
	cs := parseRegistered(body)
	if len(cs) != 2 {
		t.Fatalf("want 2 courses, got %d: %+v", len(cs), cs)
	}
	e := cs[0]
	if e.CourseCode != "BECE204E" || e.Slot != "A1+TA1+L31+L32" || e.CourseType != "ETH" {
		t.Fatalf("embedded course merged wrong: %+v", e)
	}
	if len(e.ClassIDs) != 2 || BareClassID(e.ClassIDs[0]) != "CH2026279911111" || EmbeddedLab(e) != "CH2026279922222" {
		t.Fatalf("class ids: %v", e.ClassIDs)
	}
}

package vtop

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/thatDelta/hayha-ffcs/internal/captcha"
)

// fakePortal mirrors the live AddDrop app's markup and flow (captured
// read-only from a logged-in session): login → instructions page →
// doBackGroundProcess + registrationStart → main page; View/Modify table;
// course pages with GEN/-prefixed class radios; Modify/Update; delete.
type fakePortal struct {
	mu          sync.Mutex
	captchas    []string
	captchaSrc  map[string]string
	sessCaptcha map[string]string
	authed      map[string]bool
	started     map[string]bool
	expireNext  bool
	logins      int

	held        map[string]string // course code -> classId held
	seats       map[string]int    // classId -> free seats
	failReadds  int
	dropCalls   int
	badForms    []string
	primed      string
	lastPath    string // previous app request (delete confirm must follow the Delete page)
	lastDelID   string
	pageCalls   int // processCourseRegistration requests
	updateCalls int
	openPage    string            // course page the session has open
	outOfOrder  int               // theory selects sent out of sequence
	rrOnly      map[string]bool   // course page only loads with "RR" selected
	creditsBy   map[string]string // course code -> held code whose credits block its page
	noPage      map[string]bool   // course page never loads (wrong route)
}

type fakeCourse struct{ code, typ, slot, venue, fac, clash string }

var fakeCatalog = map[string][]struct {
	id string
	fakeCourse
}{
	"BMGT102L": {{"CH2026279901103", fakeCourse{"BMGT102L", "TH", "E2+TE2", "AB3-503", "PROF A", "E2/L39/L56/L52/TE2"}}},
	"BCSE307L": {{"CH2026279901842", fakeCourse{"BCSE307L", "TH", "B2+TB2", "AB3-604", "JOE", "B2/L37/L50/L34/TB2"}}},
	"BCSE307P": {{"CH2026279901850", fakeCourse{"BCSE307P", "LO", "L15+L16", "AB1-208", "JOE", "L15/L16"}}},
	"BCSE303L": {{"CH2026279903056", fakeCourse{"BCSE303L", "TH", "A2+TA2", "AB1-701", "DREAM PROF", "A2/L31/L44/L57/TA2"}},
		{"CH2026279903057", fakeCourse{"BCSE303L", "TH", "B1+TB1", "AB1-702", "OTHER PROF", "B1/L7/L20/L4/TB1"}}},
	"BSTS302P": {{"CH2026279900101", fakeCourse{"BSTS302P", "SS", "F2+TF2", "AB3-509", "FACE (APT)", "F2/L45/L58/L32/TF2"}},
		{"CH2026279900142", fakeCourse{"BSTS302P", "SS", "C2+TC2", "AB2-304", "FACE (APT)", "C2/L43/L56/L40/TC2"}},
		{"CH2026279900160", fakeCourse{"BSTS302P", "SS", "F2+TF2", "AB3-605", "FACE (APT)", "F2/L45/L58/L32/TF2"}}},
}

func newFakePortal(t *testing.T) *fakePortal {
	fp := &fakePortal{captchaSrc: map[string]string{}, sessCaptcha: map[string]string{}, authed: map[string]bool{}, started: map[string]bool{},
		held:  map[string]string{"BMGT102L": "CH2026279901103", "BCSE307L": "CH2026279901842", "BCSE307P": "CH2026279901850", "BSTS302P": "CH2026279900101"},
		seats: map[string]int{"CH2026279901103": 0, "CH2026279903056": 0, "CH2026279903057": 5, "CH2026279900142": 40, "CH2026279900160": 0}}
	files, _ := filepath.Glob("../captcha/testdata/captcha/*.jpg")
	for _, f := range files {
		b, _ := os.ReadFile(f)
		label := strings.TrimSuffix(filepath.Base(f), ".jpg")
		src := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b)
		if r, _ := captcha.Solve(src); r.Text == label && r.Confidence >= captcha.SubmitThreshold {
			fp.captchas = append(fp.captchas, label)
			fp.captchaSrc[label] = src
		}
	}
	if len(fp.captchas) == 0 {
		t.Fatal("no confidently-solvable fixture captcha")
	}
	return fp
}

func (fp *fakePortal) loginPage(sess, msg string) string {
	label := fp.captchas[len(fp.sessCaptcha)%len(fp.captchas)]
	fp.sessCaptcha[sess] = label
	m := "null"
	if msg != "" {
		m = `"` + msg + `"`
	}
	return `<form name="studLogin" id="studLogin" method="post" action="/AddDrop/"><img id="captcha_id" src="` + fp.captchaSrc[label] + `"></form>
<script>function validateLogin(){ swal({title: "Enter Username"}); } var msg = ` + m + `;</script>`
}

func (fp *fakePortal) modifySlotsPage() string {
	var b strings.Builder
	b.WriteString(`<table><tr><th>Course Details</th><th>Credit</th><th>Course Category</th><th>Course Option</th><th>Class Detail</th><th>Slot</th><th>Faculty</th><th>Status</th><th>Modify</th><th>Delete</th></tr>`)
	for _, code := range []string{"BCSE307L", "BCSE307P", "BMGT102L", "BSTS302P", "BCSE303L", "BECE201L"} {
		id, ok := fp.held[code]
		if !ok {
			continue
		}
		var fc fakeCourse
		for _, s := range fakeCatalog[code] {
			if s.id == id {
				fc = s.fakeCourse
			}
		}
		cid := "CH_" + code + "_00100"
		fmt.Fprintf(&b, `<tr><td>%s -Some Title - Theory Only</td><td>3.0</td><td>Discipline Core</td><td>Regular</td><td>%s - 52299 - %s</td><td>%s</td><td>%s - 52299</td><td>Registered and Approved</td>
<td><button data-parameter1="%s/%s/%s" onclick="javascript: editRegisteredSlots(this.getAttribute('data-parameter1'), this)">Modify</button></td>
<td><button data-parameter1="%s" onclick="javascript:processDeleteCourseRegistration( this.getAttribute('data-parameter1'), this)">Delete</button></td></tr>`,
			code, id, fc.venue, fc.slot, fc.fac, id, cid, fc.typ, cid)
	}
	b.WriteString(`</table>`)
	return b.String()
}

func (fp *fakePortal) coursePage(code string) string {
	if _, ok := fp.held[code]; ok {
		return `<div>Discipline Core</div><script>var info = null; var infoMessage = "You had already registered this course."; var showFlag = 2;</script>`
	}
	secs := fakeCatalog[code]
	var b strings.Builder
	// live AddDrop shape (2026-12-03): courseFlag=1, CourseOption is an unchecked radio
	b.WriteString(`<script>swal({title: info, type : 'success'});</script><input type="hidden" id="courseFlag" value="1"/>`)
	b.WriteString(`<input type="hidden" id="crSubCourseOption" value=""/><input type="hidden" id="crSubCourseType" value=""/><input type="hidden" id="crSubCourseDate" value=""/>`)
	fmt.Fprintf(&b, `<input type="hidden" id="courseCodehid" value="%s"/><input type="hidden" id="courseTypehid" value="TH"/><input type="hidden" id="courseIdhid" value="CH_%s_00100"/>`, code, code)
	b.WriteString(`<input type="hidden" id="page" value="1"/><input type="hidden" id="searchType" value="0"/><input type="hidden" id="epjSlotFlag" value="2"/><input type="hidden" id="searchVal" value="NONE"/>`)
	if coreqOf[code] != "" {
		b.WriteString(`<input type="hidden" name="courseType" id="courseType" value="TH"/><input type="hidden" name="courseType" value="LO"/><input type="hidden" id="crCourseStatus" value="1"/>`)
	} else {
		b.WriteString(`<input type="hidden" name="courseType" id="courseType" value="TH"/><input type="hidden" id="crCourseStatus" value="2"/>`)
	}
	b.WriteString(`<input type="hidden" id="crCourseCode" value=""/><input type="hidden" id="crCourseType" value=""/><input type="hidden" id="crCourseId" value=""/>`)
	b.WriteString(`<table><tr><th></th><th>Slot</th><th>Venue</th><th>Faculty</th></tr>`)
	for _, s := range secs {
		fmt.Fprintf(&b, `<tr><td><input type="radio" name="classnbr1" id="classnbr1" value="GEN/%s" data-parameter1="CH_%s_00100" data-parameter2="1" data-parameter3="TH" data-parameter4="%s"> <span>%d</span></td><td>%s</td><td>%s</td><td>%s</td></tr>
<input type="hidden" id="clashSlots1" value="%s"/>`, s.id, code, s.id, fp.seats[s.id], s.slot, s.venue, s.fac, s.clash)
	}
	b.WriteString(`<tr><td><input type="radio" name="CourseOption" id="CourseOption" value="RGR"> Regular</td></tr>`)
	b.WriteString(`</table><button data-parameter1="processRegisterCourse" onclick="javascript: registerCourse(this.getAttribute('data-parameter1'), this)">Register</button>`)
	return b.String()
}

func (fp *fakePortal) modifyPage(param string) string {
	parts := strings.Split(param, "/")
	if len(parts) != 3 {
		return `<script>var infoMessage = "bad";</script>`
	}
	cid := parts[1]
	code := strings.TrimSuffix(strings.TrimPrefix(cid, "CH_"), "_00100")
	if CoreqPartner(code, fp.heldCourses()) != nil {
		return `<script>var info = null; var infoMessage = "Selected ` + code + ` co-requisite course is not allowed to modify. Please delete and enroll again";</script>`
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<form name="ModifySlot"><input type="hidden" name="" value=""/><input type="hidden" id="gCourseype" value="SS"/><input type="hidden" id="labSlotVal" value="0"/><input type="hidden" id="mailOTP" value="A0A0A0"/><table><tr><th>Slot</th><th>Venue</th><th>Faculty</th><th>General</th></tr>`)
	for _, s := range fakeCatalog[code] {
		fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%s</td><td><input type="radio" name="courseOption" id="courseOption" value="%s,%s,SS,%s"> <span>%d</span></td></tr>`,
			s.slot, s.venue, s.fac, s.id, cid, s.clash, fp.seats[s.id])
	}
	fmt.Fprintf(&b, `</table><button data-parameter1="%s" data-parameter2="SS" onclick="javascript: UpdateSlots(this.getAttribute('data-parameter1'), this.getAttribute('data-parameter2'), this)">Update</button></form>`, parts[0])
	return b.String()
}

func (fp *fakePortal) heldCourses() []Course {
	var out []Course
	for code := range fp.held {
		out = append(out, Course{CourseCode: code})
	}
	return out
}

func (fp *fakePortal) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	fp.mu.Lock()
	defer fp.mu.Unlock()
	sess := ""
	if c, err := r.Cookie("SESSION"); err == nil {
		sess = c.Value
	} else {
		sess = fmt.Sprintf("s%d", time.Now().UnixNano())
		http.SetCookie(w, &http.Cookie{Name: "SESSION", Value: sess, Path: "/"})
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		_ = r.ParseMultipartForm(1 << 20)
	} else {
		_ = r.ParseForm()
	}
	path := strings.TrimPrefix(r.URL.Path, "/AddDrop")
	switch path {
	case "/", "":
		if r.Method == http.MethodGet {
			fmt.Fprint(w, fp.loginPage(sess, ""))
			return
		}
		if r.Form.Get("password") != "secret" {
			fmt.Fprint(w, fp.loginPage(sess, "Invalid Username/Password"))
			return
		}
		if r.Form.Get("captchaString") != fp.sessCaptcha[sess] {
			fmt.Fprint(w, fp.loginPage(sess, "Invalid Captcha"))
			return
		}
		fp.authed[sess] = true
		fp.logins++
		fmt.Fprint(w, `<form id="checkRegistration" action="registrationStart" method="post"><input type="hidden" name="" value=""/></form>
<form id="logoutForm" action="/AddDrop/processLogout"></form><script>$.ajax({url : "doBackGroundProcess"}); var msg = "";</script>`)
		return
	case "/viewStudentLogin1":
		label := fp.captchas[(len(fp.sessCaptcha)+1)%len(fp.captchas)]
		fp.sessCaptcha[sess] = label
		fmt.Fprint(w, `<img id="captcha_id" src="`+fp.captchaSrc[label]+`">`)
		return
	}
	if !fp.authed[sess] || fp.expireNext {
		fp.expireNext = false
		fp.authed[sess] = false
		fmt.Fprint(w, fp.loginPage(sess, ""))
		return
	}
	switch path {
	case "/doBackGroundProcess":
		fmt.Fprint(w, "ok")
	case "/registrationStart":
		fp.started[sess] = true
		fmt.Fprint(w, `<form id="mainPageForm" name="mainPageForm"><input type="hidden" name="" value=""/></form>`)
	default:
		if !fp.started[sess] {
			http.Error(w, "not started", 500) // portal needs registrationStart first
			return
		}
		fp.serveApp(w, r, path)
	}
}

var extraRoutes func(*fakePortal, http.ResponseWriter, *http.Request, string) bool

func (fp *fakePortal) serveApp(w http.ResponseWriter, r *http.Request, path string) {
	prevPath := fp.lastPath
	fp.lastPath = path
	if extraRoutes != nil && extraRoutes(fp, w, r, path) {
		return
	}
	switch path {
	case "/modifySlots":
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			fp.badForms = append(fp.badForms, "modifySlots not multipart")
		}
		fmt.Fprint(w, fp.modifySlotsPage())
	case "/processCourseRegistration":
		fp.pageCalls++
		if r.Form.Get("searchType") != "0" || r.Form.Get("searchVal") != "NONE" {
			fmt.Fprint(w, `<table><tr><td>course list</td></tr></table>`) // what the live portal does
			return
		}
		code := strings.TrimSuffix(strings.TrimPrefix(r.Form.Get("courseId"), "CH_"), "_00100")
		if by, ok := fp.creditsBy[code]; ok {
			if _, holding := fp.held[by]; holding {
				fmt.Fprint(w, `<script>var info = null; var infoMessage = "You are not permitted to register since you have already earned the required number of credits."; var showFlag = 1;</script>`)
				return
			}
		}
		if fp.noPage[code] {
			fmt.Fprint(w, `<html><body>no sections</body></html>`)
			return
		}
		if fp.rrOnly[code] && fp.primed != "RR" {
			fmt.Fprint(w, `<html><body>no sections</body></html>`)
			return
		}
		if _, held := fp.held[code]; !held {
			fp.openPage = r.Form.Get("courseId")
		}
		fmt.Fprint(w, fp.coursePage(code))
	case "/viewCorrespondingCourse":
		cid := r.Form.Get("courseId")
		code := strings.TrimSuffix(strings.TrimPrefix(cid, "CH_"), "_00100")
		if fp.openPage != cid {
			fp.outOfOrder++
			fmt.Fprint(w, `<!DOCTYPE html><html><body><script>var flag1 = 1; if (flag1==1) { document.location.href= url+"/SessionTimedOut"; }</script></body></html>`)
			return
		}
		page := fp.coursePage(code)
		for _, s := range fakeCatalog[coreqOf[code]] {
			page += fmt.Sprintf(`<table><tr><td><input type="radio" name="classnbr2" id="classnbr2" value="GEN/%s"> <span>%d</span></td><td>%s</td><td>%s</td><td>%s</td></tr></table><input type="hidden" id="clashSlots2" value="%s"/>`, s.id, fp.seats[s.id], s.slot, s.venue, s.fac, s.clash)
		}
		fmt.Fprint(w, page)
	case "/processRegisterCourse":
		code := r.Form.Get("courseCode")
		if lab := coreqOf[code]; lab != "" {
			parts := strings.Split(strings.TrimSuffix(r.Form.Get("ClassID"), ","), ",")
			if r.Form.Get("clArr") != "TH,LO" || len(parts) != 2 || fp.openPage != r.Form.Get("courseId") {
				fp.badForms = append(fp.badForms, "coreq register "+r.Form.Encode())
				fmt.Fprint(w, `<script>var infoMessage = "Invalid request";</script>`)
				return
			}
			if _, ok := fp.held[code]; ok {
				fmt.Fprint(w, `<script>var infoMessage = "You had already registered this course.";</script>`)
				return
			}
			fp.held[code] = strings.TrimPrefix(parts[0], "GEN/")
			fp.held[lab] = strings.TrimPrefix(parts[1], "GEN/")
			fmt.Fprint(w, `<script>var infoMessage = "Selected Course Successfully Registered";</script>`)
			return
		}
		want := map[string]string{"courseCat": "undefined", "courseOption": "RGR", "courseType": "TH", "subCourseOption": "", "subCourseDate": "", "crSubCourseOption": "[object HTMLInputElement]",
			"courseId": "CH_" + code + "_00100", "clArr": "TH", "searchVal": "NONE", "null": "null"}
		for k, v := range want {
			if r.Form.Get(k) != v {
				fp.badForms = append(fp.badForms, fmt.Sprintf("%s=%q want %q", k, r.Form.Get(k), v))
			}
		}
		cid := strings.TrimSuffix(r.Form.Get("ClassID"), ",,")
		if !strings.HasPrefix(cid, "GEN/") || !strings.HasSuffix(r.Form.Get("ClassID"), ",,") {
			fp.badForms = append(fp.badForms, "ClassID "+r.Form.Get("ClassID"))
		}
		id := strings.TrimPrefix(cid, "GEN/")
		firstClash := fakeCatalog[code][0].clash + ","
		if r.Form.Get("clashSlot") != firstClash {
			fp.badForms = append(fp.badForms, "clashSlot "+r.Form.Get("clashSlot"))
		}
		if _, ok := fp.held[code]; ok {
			fmt.Fprint(w, `<script>var infoMessage = "You had already registered this course.";</script>`)
			return
		}
		if fp.failReadds > 0 {
			fp.failReadds--
			fmt.Fprint(w, `<script>var infoMessage = "Please try again";</script>`)
			return
		}
		if fp.seats[id] <= 0 {
			fmt.Fprint(w, `<script>var infoMessage = "Seats are full";</script>`)
			return
		}
		fp.seats[id]--
		fp.held[code] = id
		fmt.Fprint(w, `<script>var infoMessage = "Successfully Registered";</script>`)
	case "/editRegisteredSlots":
		fmt.Fprint(w, fp.modifyPage(r.Form.Get("courseId")))
	case "/UpdateRegisteredSlots":
		fp.updateCalls++
		parts := strings.Split(r.Form.Get("newCourseDetail"), ",")
		if r.Form.Get("mailOTP") != "A0A0A0" || r.Form.Get("courseOption1") != "undefined" || len(parts) != 4 || r.Form.Get("gCourseType") != "SS" {
			fp.badForms = append(fp.badForms, "update form "+r.Form.Encode())
		}
		code := strings.TrimSuffix(strings.TrimPrefix(parts[1], "CH_"), "_00100")
		if fp.held[code] != r.Form.Get("oldClassId") {
			fmt.Fprint(w, `<script>var infoMessage = "not your class";</script>`)
			return
		}
		if fp.seats[parts[0]] <= 0 {
			fmt.Fprint(w, `<script>var infoMessage = "No seats";</script>`)
			return
		}
		fp.seats[parts[0]]--
		fp.seats[fp.held[code]]++
		fp.held[code] = parts[0]
		fmt.Fprint(w, `<script>var infoMessage = "Slot Updated Successfully";</script>`)
	case "/processDeleteConfirmationCourseRegistration":
		fp.dropCalls++
		if r.Form.Get("mailOTP") != "A0A0A0" {
			fp.badForms = append(fp.badForms, "drop without page mailOTP")
		}
		if fp.primed == "" {
			fp.badForms = append(fp.badForms, "drop before category was primed")
		}
		if prevPath != "/processDeleteCourseRegistration" || fp.lastDelID != r.Form.Get("courseId") {
			// live: any request between Delete page and confirm voids it
			fmt.Fprint(w, `<script>swal({type : 'success'}); var infoMessage = "Not a valid course to delete.";</script>`)
			return
		}
		code := strings.TrimSuffix(strings.TrimPrefix(r.Form.Get("courseId"), "CH_"), "_00100")
		if id, ok := fp.held[code]; ok {
			delete(fp.held, code)
			fp.seats[id]++
		}
		if lab := coreqOf[code]; lab != "" {
			delete(fp.held, lab)
		}
		fmt.Fprint(w, `<script>var infoMessage = "Selected course successfully deleted.";</script>`)
	default:
		http.NotFound(w, r)
	}
}

func setup(t *testing.T) (*fakePortal, *Client, Config) {
	fp := newFakePortal(t)
	srv := httptest.NewServer(fp)
	t.Cleanup(srv.Close)
	cfg := DefaultConfig()
	cfg.Endpoints.Base = srv.URL + "/AddDrop"
	cfg.PollMs = 250
	c := NewClient(cfg.Endpoints, t.Logf)
	t.Cleanup(func() {
		if len(fp.badForms) > 0 {
			t.Errorf("requests differed from the browser's: %v", fp.badForms)
		}
	})
	return fp, c, cfg
}

func login(t *testing.T, c *Client) {
	t.Helper()
	if err := c.AutoLogin("tester", "secret", 3); err != nil {
		t.Fatal(err)
	}
}

func heldMap(t *testing.T, c *Client) map[string]Course {
	t.Helper()
	cs, _, err := c.RegisteredCourses()
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]Course{}
	for _, x := range cs {
		m[x.CourseCode] = x
	}
	return m
}

func TestLoginManualKeepsCaptcha(t *testing.T) {
	fp, c, _ := setup(t)
	src, err := c.LoadLoginPage()
	if err != nil {
		t.Fatal(err)
	}
	res, _ := captcha.Solve(src)
	if err := c.Login("tester", "secret", res.Text); err != nil {
		t.Fatalf("login with the shown captcha failed: %v", err)
	}
	if fp.logins != 1 || len(fp.started) != 1 {
		t.Fatalf("logins=%d started=%d (registrationStart must run)", fp.logins, len(fp.started))
	}
}

func TestLoginBadPasswordStopsImmediately(t *testing.T) {
	_, c, _ := setup(t)
	err := c.AutoLogin("tester", "wrong", 5)
	if err == nil || !strings.Contains(err.Error(), "username/password") {
		t.Fatalf("expected credentials error, got %v", err)
	}
}

func TestSessionExpiryRelogin(t *testing.T) {
	fp, c, _ := setup(t)
	login(t, c)
	fp.mu.Lock()
	fp.expireNext = true
	fp.mu.Unlock()
	if _, _, err := c.RegisteredCourses(); err != nil {
		t.Fatalf("should transparently re-login: %v", err)
	}
	if fp.logins != 2 {
		t.Fatalf("logins=%d", fp.logins)
	}
}

func TestRegisteredFromViewModify(t *testing.T) {
	_, c, _ := setup(t)
	login(t, c)
	h := heldMap(t, c)
	b := h["BMGT102L"]
	if b.CourseID != "CH_BMGT102L_00100" || len(b.ClassIDs) != 1 || b.ClassIDs[0] != "CH2026279901103" ||
		b.CourseType != "TH" || b.Slot != "E2+TE2" || b.Venue != "AB3-503" || b.Faculty != "PROF A" || b.CourseCat != "Discipline Core" {
		t.Fatalf("bad parse: %+v", b)
	}
	if h["BSTS302P"].CourseType != "SS" {
		t.Fatalf("type from Modify button: %+v", h["BSTS302P"])
	}
}

func TestSniperAddExactRequest(t *testing.T) {
	fp, c, cfg := setup(t)
	login(t, c)
	held := heldMap(t, c)
	var hl []Course
	for _, v := range held {
		hl = append(hl, v)
	}
	// A2 section (dream prof) has no seats; B1 section has 5 but filter wants A2.
	s := newSniper(c, cfg, SnipeTarget{CourseCode: "BCSE303L", SlotPref: "A2"}, hl)
	s.Start()
	defer s.Stop()
	go func() {
		time.Sleep(700 * time.Millisecond)
		fp.mu.Lock()
		fp.seats["CH2026279903056"] = 1
		fp.mu.Unlock()
	}()
	waitDone(t, s, true)
	if fp.held["BCSE303L"] != "CH2026279903056" {
		t.Fatalf("expected the A2 section, held=%v", fp.held)
	}
}

func TestSniperModifyInPlace(t *testing.T) {
	fp, c, cfg := setup(t)
	login(t, c)
	held := heldMap(t, c)
	var hl []Course
	for _, v := range held {
		hl = append(hl, v)
	}
	// Default slot preference = current slot (F2+TF2): must ignore the C2 section with 40 seats.
	s := newSniper(c, cfg, SnipeTarget{CourseCode: "BSTS302P"}, hl)
	s.Start()
	defer s.Stop()
	go func() {
		time.Sleep(700 * time.Millisecond)
		fp.mu.Lock()
		fp.seats["CH2026279900160"] = 1
		fp.mu.Unlock()
	}()
	waitDone(t, s, true)
	if fp.held["BSTS302P"] != "CH2026279900160" || fp.dropCalls != 0 {
		t.Fatalf("expected in-place switch to the other F2 section with no drop; held=%v drops=%d", fp.held, fp.dropCalls)
	}
}

func TestModifyRefusedForCoreq(t *testing.T) {
	_, c, _ := setup(t)
	login(t, c)
	h := heldMap(t, c)
	_, err := c.ModifyPage(h["BCSE307L"])
	if err == nil || !strings.Contains(err.Error(), "not allowed to modify") {
		t.Fatalf("expected portal refusal, got %v", err)
	}
}

func TestResetGates(t *testing.T) {
	fp, c, _ := setup(t)
	login(t, c)
	h := heldMap(t, c)
	var all []Course
	for _, v := range h {
		all = append(all, v)
	}
	if err := (DropOp{Held: h["BMGT102L"], Registered: all}).Run(c, func(OpStep) {}); err == nil {
		t.Fatal("must refuse while allow_drop is off")
	}
	if fp.dropCalls != 0 {
		t.Fatalf("dropCalls=%d", fp.dropCalls)
	}
}

func TestResetEndToEnd(t *testing.T) {
	fp, c, _ := setup(t)
	t.Setenv("HOME", t.TempDir())
	login(t, c)
	h := heldMap(t, c)
	var all []Course
	for _, v := range h {
		all = append(all, v)
	}
	fp.failReadds = 3 // portal hiccups: re-add must keep retrying
	var steps []OpStep
	err := (DropOp{Held: h["BMGT102L"], Registered: all, AllowDrop: true}).Run(c, func(s OpStep) { steps = append(steps, s) })
	if err != nil {
		t.Fatalf("reset failed: %v\n%+v", err, steps)
	}
	if fp.held["BMGT102L"] != "CH2026279901103" || fp.dropCalls != 1 {
		t.Fatalf("not restored to the same class: %v drops=%d", fp.held, fp.dropCalls)
	}
	if last := steps[len(steps)-1]; last.Step != "verify" || last.Status != "ok" {
		t.Fatalf("last step %+v", last)
	}
	// the drop must really have happened (a refused confirm also ends with
	// the course held, so the checks above alone can't tell)
	dropped := false
	for _, s := range steps {
		if s.Step == "drop" && s.Status == "ok" {
			dropped = true
		}
	}
	if !dropped {
		t.Fatalf("drop was not accepted: %+v", steps)
	}
	if snaps, _ := filepath.Glob(filepath.Join(snapshotDir(), "*.json")); len(snaps) != 1 {
		t.Fatalf("expected one snapshot, got %v", snaps)
	}
}

func waitDone(t *testing.T, s *Sniper, wantOK bool) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case ev := <-s.Events:
			t.Log(ev.Msg)
			if ev.Done {
				if ev.Success != wantOK {
					t.Fatalf("sniper ended success=%v: %s", ev.Success, ev.Msg)
				}
				return
			}
		case <-deadline:
			t.Fatal("sniper timed out")
		}
	}
}

func init() {
	// delete confirmation + category routes for the fake portal
	extraRoutes = func(fp *fakePortal, w http.ResponseWriter, r *http.Request, path string) bool {
		switch path {
		case "/viewRegistrationOption":
			fmt.Fprint(w, `<p><input type="radio" name="registrationOption" id="registrationOption0" value="DC"/> Discipline Core</p><p><input type="radio" name="registrationOption" id="registrationOption1" value="DE"/> Discipline Elective</p><p><input type="radio" name="registrationOption" id="registrationOption2" value="FCHSSM"/> Foundation Core - Humanities, Social Sciences and Management</p><p><input type="radio" name="registrationOption" id="registrationOption3" value="RR"/> Re - Registration</p>`)
			return true
		case "/processRegistrationOption":
			fp.primed = r.Form.Get("registrationOption")
			fp.openPage = ""
			// live list: Proceed buttons carry the course id; DC lists the
			// catalog, other categories are empty, pages past 1 repeat page 1
			var b strings.Builder
			b.WriteString(`<table>`)
			if fp.primed == "DC" {
				for code := range fakeCatalog {
					fmt.Fprintf(&b, `<tr><td>%s</td><td><button data-parameter1="CH_%s_00100" onclick="callCourseRegistration(this)">Proceed</button></td></tr>`, code, code)
				}
			}
			b.WriteString(`</table>`)
			fmt.Fprint(w, b.String())
			return true
		case "/processDeleteCourseRegistration":
			cid := r.Form.Get("courseId")
			fp.lastDelID = cid
			fmt.Fprintf(w, `<form name="DeleteConfirmation"><input type="hidden" id="mailOTP" name="mailOTP" value="A0A0A0"/>
<button data-parameter1="%s" onclick="javascript: processDeleteConfirmationCourseRegistration(this.getAttribute('data-parameter1'), this)">Confirm</button></form>`, cid)
			return true
		}
		return false
	}
}

func TestResetCachedFormFastPath(t *testing.T) {
	fp, c, _ := setup(t)
	t.Setenv("HOME", t.TempDir())
	c.FormCache = t.TempDir()
	login(t, c)
	run := func() []OpStep {
		h := heldMap(t, c)
		var all []Course
		for _, v := range h {
			all = append(all, v)
		}
		var steps []OpStep
		if err := (DropOp{Held: h["BMGT102L"], Registered: all, AllowDrop: true}).Run(c, func(s OpStep) { steps = append(steps, s) }); err != nil {
			t.Fatalf("reset failed: %v\n%+v", err, steps)
		}
		if fp.held["BMGT102L"] != "CH2026279901103" {
			t.Fatalf("not restored: %v", fp.held)
		}
		return steps
	}
	run() // first reset: no cache yet, reloads the course page and caches it
	if _, _, ok := c.loadForm("CH_BMGT102L_00100"); !ok {
		t.Fatal("course page was not cached")
	}

	before := fp.pageCalls
	steps := run()
	if fp.pageCalls != before {
		t.Fatalf("fast path still loaded the course page (%d calls)", fp.pageCalls-before)
	}
	found := false
	for _, s := range steps {
		if s.Step == "re-add" && s.Status == "ok" && strings.Contains(s.Detail, "cached form") {
			found = true
		}
	}
	if !found {
		t.Fatalf("cached form not used: %+v", steps)
	}

	// a rejected cached request must fall back to reloading the page
	fp.failReadds = 1
	before = fp.pageCalls
	steps = run()
	if fp.pageCalls == before {
		t.Fatalf("no fallback reload after cached form failed: %+v", steps)
	}
}

func TestFindCourseID(t *testing.T) {
	_, c, _ := setup(t)
	login(t, c)
	id, cat, err := c.FindCourseID("bcse303l")
	if err != nil || id != "CH_BCSE303L_00100" || cat != "DC" {
		t.Fatalf("got %q %q %v", id, cat, err)
	}
	if _, _, err := c.FindCourseID("ZZZZ999L"); err == nil {
		t.Fatal("unknown course must fail")
	}
}

func TestModifyResetRoundTrip(t *testing.T) {
	fp, c, _ := setup(t)
	t.Setenv("HOME", t.TempDir())
	login(t, c)
	h := heldMap(t, c)
	var all []Course
	for _, v := range h {
		all = append(all, v)
	}
	var steps []OpStep
	if err := (ModResetOp{Held: h["BSTS302P"], Registered: all}).Run(c, func(s OpStep) { steps = append(steps, s) }); err != nil {
		t.Fatalf("modify reset failed: %v\n%+v", err, steps)
	}
	if fp.held["BSTS302P"] != "CH2026279900101" || fp.updateCalls != 2 || fp.dropCalls != 0 {
		t.Fatalf("not back in own class: %v updates=%d drops=%d\n%+v", fp.held, fp.updateCalls, fp.dropCalls, steps)
	}
}

// A Re-registration course: View/Modify shows its original category, but its
// course page only loads with "Re - Registration" selected. The re-add must
// find it there instead of failing.
func TestResetReRegistrationCategory(t *testing.T) {
	fp, c, _ := setup(t)
	t.Setenv("HOME", t.TempDir())
	login(t, c)
	fp.rrOnly = map[string]bool{"BMGT102L": true}
	h := heldMap(t, c)
	var all []Course
	for _, v := range h {
		all = append(all, v)
	}
	var steps []OpStep
	if err := (DropOp{Held: h["BMGT102L"], Registered: all, AllowDrop: true}).Run(c, func(s OpStep) { steps = append(steps, s) }); err != nil {
		t.Fatalf("reset failed: %v\n%+v", err, steps)
	}
	if fp.held["BMGT102L"] != "CH2026279901103" {
		t.Fatalf("not restored: %v\n%+v", fp.held, steps)
	}
	if c.categoryOf("CH_BMGT102L_00100") != "RR" {
		t.Fatalf("category not learned: %q", c.categoryOf("CH_BMGT102L_00100"))
	}
}

// Quick-peek: BCSE303L's page is refused while BMGT102L is held; the peek
// drops BMGT102L, reads BCSE303L, and re-registers BMGT102L's class.
func TestQuickPeek(t *testing.T) {
	fp, c, _ := setup(t)
	t.Setenv("HOME", t.TempDir())
	login(t, c)
	fp.creditsBy = map[string]string{"BCSE303L": "BMGT102L"}
	if _, err := c.CoursePage("CH_BCSE303L_00100"); err == nil || !IsCreditsDone(err.Error()) {
		t.Fatalf("expected the credits refusal before the peek, got %v", err)
	}
	h := heldMap(t, c)
	var all []Course
	for _, v := range h {
		all = append(all, v)
	}
	var steps []OpStep
	op := PeekOp{Held: h["BMGT102L"], Registered: all, AllowDrop: true,
		Targets: []ListedCourse{{CourseID: "CH_BCSE303L_00100", Code: "BCSE303L"}}}
	if err := op.Run(c, func(s OpStep) { steps = append(steps, s) }); err != nil {
		t.Fatalf("peek failed: %v\n%+v", err, steps)
	}
	if fp.held["BMGT102L"] != "CH2026279901103" {
		t.Fatalf("BMGT102L not restored: %v\n%+v", fp.held, steps)
	}
	for _, s := range steps {
		t.Logf("%-14s %-6s %s", s.Step, s.Status, s.Detail)
	}
	r, ok := LastPeek("CH_BCSE303L_00100")
	if !ok || len(r.Page.Theory) != 2 {
		t.Fatalf("peek result missing: %+v\n%+v", r, steps)
	}
	if err := (PeekOp{Held: h["BMGT102L"], Registered: all, Targets: op.Targets}).Run(c, func(OpStep) {}); err == nil {
		t.Fatal("peek ran with drops off")
	}
}

// registrationStart lands on the Progress Info page (no categories); the
// list must come from viewRegistrationOption, so categories missing from the
// built-in table (Discipline Elective) still show.
func TestCategoriesFromHomePage(t *testing.T) {
	_, c, _ := setup(t)
	login(t, c)
	cats := c.Categories()
	found := false
	for _, x := range cats {
		if x.Code == "DE" && x.Label == "Discipline Elective" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Discipline Elective missing: %+v", cats)
	}
}

var coreqOf = map[string]string{"BCSE307L": "BCSE307P"}

// Theory+lab reset in the portal's real order: drop → course page → theory
// select → register theory+lab. The fake answers any out-of-order theory
// select with the live "SessionTimedOut" stub; the tool must never send one,
// and must never mistake it for a logout.
func TestResetCoreqOrder(t *testing.T) {
	fp, c, _ := setup(t)
	t.Setenv("HOME", t.TempDir())
	login(t, c)
	logins := fp.logins
	h := heldMap(t, c)
	var all []Course
	for _, v := range h {
		all = append(all, v)
	}
	var steps []OpStep
	err := (DropOp{Held: h["BCSE307L"], Registered: all, AllowDrop: true}).Run(c, func(s OpStep) { steps = append(steps, s) })
	for _, s := range steps {
		t.Logf("%-10s %-6s %s", s.Step, s.Status, s.Detail)
	}
	if err != nil {
		t.Fatalf("reset failed: %v", err)
	}
	if fp.held["BCSE307L"] != "CH2026279901842" || fp.held["BCSE307P"] != "CH2026279901850" {
		t.Fatalf("not restored: %v", fp.held)
	}
	if fp.outOfOrder != 0 || fp.logins != logins || len(fp.badForms) > 0 {
		t.Fatalf("outOfOrder=%d relogins=%d bad=%v", fp.outOfOrder, fp.logins-logins, fp.badForms)
	}
}

// The live stub must not be treated as a logout when the session is alive.
func TestTimeoutStubIsNotLogout(t *testing.T) {
	fp, c, _ := setup(t)
	login(t, c)
	logins := fp.logins
	_, err := c.Post("viewCorrespondingCourse", url.Values{"courseId": {"CH_BCSE303L_00100"}})
	if !errors.Is(err, errOutOfOrder) || fp.logins != logins {
		t.Fatalf("err=%v relogins=%d", err, fp.logins-logins)
	}
}

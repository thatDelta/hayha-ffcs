package vtop

import (
	"strings"
	"time"
)

// Course is a registered course as parsed from the portal.
type Course struct {
	CourseCode  string // e.g. BCSE332L
	CourseTitle string
	CourseType  string // TH, LO, ETL, SS, ...
	CourseCat   string // e.g. "Discipline Core" (display only)
	Slot        string // e.g. A2+TA2, L3+L4
	Venue       string // e.g. AB3-603
	Faculty     string
	CourseID    string   // e.g. CH_BCSE332L_00100 (portal internal id)
	ClassIDs    []string // e.g. CH2026279901543 (from the View/Modify buttons)
	ERP         string   // faculty employee id ("NAME - 52299"), used to select the theory directly
}

// SlotParts splits "A2+TA2" into ["A2","TA2"].
func (c Course) SlotParts() []string { return SplitSlot(c.Slot) }

func SplitSlot(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == '+' || r == ',' || r == ' ' || r == '/' }) {
		if p = strings.ToUpper(strings.TrimSpace(p)); p != "" && p != "-" && p != "NIL" {
			out = append(out, p)
		}
	}
	return out
}

// Section is one offered class (faculty/slot) of a course, from the sections table.
type Section struct {
	ClassID    string
	ERP        string // faculty employee id
	Faculty    string
	Slot       string
	Venue      string
	Seats      int  // available seats
	SeatsKnown bool // false when the row didn't expose a seat count
	ClashSlot  string
	Attrs      map[string]string // every data-* / value attribute on the radio
	Full       bool              // listed without a radio (no seat): watch-only, no class id
}

// SnipeTarget describes what the sniper hunts for.
type SnipeTarget struct {
	CourseCode  string `json:"course_code"`
	CourseID    string `json:"course_id,omitempty"`    // defaults to CH_<code>_00100
	FacultyPref string `json:"faculty_pref,omitempty"` // partial, case-insensitive; "" = any
	SlotPref    string `json:"slot_pref,omitempty"`    // e.g. "A2" ; "" = any
	LabSlotPref string `json:"lab_slot_pref,omitempty"`
	ClassID     string `json:"class_id,omitempty"` // exact section, overrides prefs
	CourseType  string `json:"course_type,omitempty"`
	SwapOut     string `json:"swap_out,omitempty"`     // held course to give up when the target clashes with it
	LabClassID  string `json:"lab_class_id,omitempty"` // exact lab section (picked in Browse)
	Label       string `json:"-"`                      // display: slot · faculty
	// Choices: several acceptable sections (with their labs) for one target.
	// Used for a course you hold that VTOP won't Modify, so each check is a
	// single drop whichever section turns up.
	Choices []SnipeChoice `json:"choices,omitempty"`
}

type SnipeChoice struct {
	ClassID    string `json:"class_id"`
	LabClassID string `json:"lab_class_id,omitempty"`
	LabSlot    string `json:"lab_slot,omitempty"` // when the lab's class id isn't known
	Label      string `json:"-"`
}

type Endpoints struct {
	Base           string `json:"base"`
	CaptchaRefresh string `json:"captcha_refresh"`
	Registered     string `json:"registered"`
	Sections       string `json:"sections"`
	LabSections    string `json:"lab_sections"`
	Register       string `json:"register"`
	DropConfirm    string `json:"drop_confirm"`

	DropInit          string `json:"drop_init"`
	RegOption         string `json:"reg_option"`
	Modify            string `json:"modify"`
	Update            string `json:"update"`
	BackgroundProcess string `json:"background_process"`
	StartRegistration string `json:"start_registration"`
}

// Defaults verified on the live AddDrop portal (Winter 2026-27) by reading its
// own page scripts while logged in. Configurable in case they change.
func DefaultEndpoints() Endpoints {
	return Endpoints{
		Base:              "https://vtopregcc.vit.ac.in/AddDrop",
		CaptchaRefresh:    "viewStudentLogin1",
		Registered:        "modifySlots", // "View / Modify"
		Sections:          "processCourseRegistration",
		LabSections:       "viewCorrespondingCourse",
		Register:          "processRegisterCourse",
		DropConfirm:       "processDeleteConfirmationCourseRegistration",
		DropInit:          "processDeleteCourseRegistration",
		RegOption:         "processRegistrationOption",
		Modify:            "editRegisteredSlots",
		Update:            "UpdateRegisteredSlots",
		BackgroundProcess: "doBackGroundProcess",
		StartRegistration: "registrationStart",
	}
}

type Config struct {
	Username     string        `json:"username"`
	Password     string        `json:"password,omitempty"`
	PollMs       int           `json:"poll_ms"`
	DebugLog     bool          `json:"debug_log"`
	AutoCaptcha  bool          `json:"auto_captcha"`
	AutoRelogin  bool          `json:"auto_relogin"`
	KeepAliveSec int           `json:"keepalive_sec"`
	Endpoints    Endpoints     `json:"endpoints"`
	Targets      []SnipeTarget `json:"targets,omitempty"`
	AllowDrop    bool          `json:"allow_drop"`           // derived: !DropsOff (drops are on by default)
	DropsOff     bool          `json:"drops_off,omitempty"`  // Settings: never drop anything
	ReseatSec    int           `json:"reseat_sec,omitempty"` // sniper on a held course the portal won't Modify: seconds between drop-and-look attempts (default 20)
}

type SniperEvent struct {
	At      time.Time
	Msg     string
	Level   string // info, warn, err, ok
	Key     string // status lines: which target the live line belongs to
	Done    bool   // sniper finished (success or gave up)
	Success bool
}

// OpStep is one step of a drop/re-add or swap operation.
type OpStep struct {
	Step   string
	Status string // ok, warn, failed, CRITICAL
	Detail string
	Took   time.Duration
}

// VIT slot schedule for rendering
type SlotTime struct {
	Start string
	End   string
}

var TheoryTimes = []SlotTime{
	{"08:00", "08:50"},
	{"08:55", "09:45"},
	{"09:50", "10:40"},
	{"10:45", "11:35"},
	{"11:40", "12:30"},
	{"12:35", "13:25"},
	{"14:00", "14:50"},
	{"14:55", "15:45"},
	{"15:50", "16:40"},
	{"16:45", "17:35"},
	{"17:40", "18:30"},
	{"18:35", "19:25"},
}

var labTimes = []SlotTime{
	{"08:00", "08:50"},
	{"08:50", "09:40"},
	{"09:50", "10:40"},
	{"10:40", "11:30"},
	{"11:40", "12:30"},
	{"12:30", "13:20"},
	{"14:00", "14:50"},
	{"14:50", "15:40"},
	{"15:50", "16:40"},
	{"16:40", "17:30"},
	{"17:40", "18:30"},
	{"18:30", "19:20"},
}

// Theory slot per period per day (VIT Chennai), [mon..sun]. Verified against
// the portal's own timetable grid.
var TheorySlotMap = map[string][7]string{
	"p1":  {"A1", "B1", "C1", "D1", "E1", "X11", "Y11"},
	"p2":  {"F1", "G1", "A1", "B1", "C1", "X12", "Y12"},
	"p3":  {"D1", "E1", "F1", "G1", "TA1", "Y11", "X11"},
	"p4":  {"TB1", "TC1", "TD1", "TE1", "TF1", "Y12", "X12"},
	"p5":  {"TG1", "TAA1", "TBB1", "TCC1", "TDD1", "S8", "S10"},
	"p6":  {"S11", "-", "-", "-", "S15", "S8", "S10"},
	"p7":  {"A2", "B2", "C2", "D2", "E2", "X21", "Y21"},
	"p8":  {"F2", "G2", "A2", "B2", "C2", "Z21", "Z21"},
	"p9":  {"D2", "E2", "F2", "G2", "TA2", "Y21", "X21"},
	"p10": {"TB2", "TC2", "TD2", "TE2", "TF2", "W21", "W21"},
	"p11": {"TG2", "TAA2", "TBB2", "TCC2", "TDD2", "W22", "W22"},
	"p12": {"S3", "S1", "S4", "S2", "-", "Z22", "Z22"},
}

var LabSlotMap = map[string][7]string{
	"p1":  {"L1", "L7", "L13", "L19", "L25", "L71", "L83"},
	"p2":  {"L2", "L8", "L14", "L20", "L26", "L72", "L84"},
	"p3":  {"L3", "L9", "L15", "L21", "L27", "L73", "L85"},
	"p4":  {"L4", "L10", "L16", "L22", "L28", "L74", "L86"},
	"p5":  {"L5", "L11", "L17", "L23", "L29", "L75", "L87"},
	"p6":  {"L6", "L12", "L18", "L24", "L30", "L76", "L88"},
	"p7":  {"L31", "L37", "L43", "L49", "L55", "L77", "L89"},
	"p8":  {"L32", "L38", "L44", "L50", "L56", "L78", "L90"},
	"p9":  {"L33", "L39", "L45", "L51", "L57", "L79", "L91"},
	"p10": {"L34", "L40", "L46", "L52", "L58", "L80", "L92"},
	"p11": {"L35", "L41", "L47", "L53", "L59", "L81", "L93"},
	"p12": {"L36", "L42", "L48", "L54", "L60", "L82", "L94"},
}

var PeriodKeys = []string{"p1", "p2", "p3", "p4", "p5", "p6", "p7", "p8", "p9", "p10", "p11", "p12"}

// slotPeriods returns (day, period index) cells occupied by a slot name, and
// whether it is a lab slot.
func slotCells(slot string) (cells [][2]int, lab bool) {
	m := TheorySlotMap
	if strings.HasPrefix(slot, "L") && len(slot) > 1 && slot[1] >= '0' && slot[1] <= '9' {
		m, lab = LabSlotMap, true
	}
	for pi, pk := range PeriodKeys {
		for d, s := range m[pk] {
			if s == slot {
				cells = append(cells, [2]int{d, pi})
			}
		}
	}
	return
}

// slotsClash reports whether two slot strings ("A2+TA2", "L31+L32") overlap in
// time. Theory and lab grids have slightly different period times, but a
// theory period and the lab period at the same index always overlap.
func SlotsClash(a, b string) bool {
	occ := map[[2]int]bool{}
	for _, s := range SplitSlot(a) {
		cells, _ := slotCells(s)
		for _, c := range cells {
			occ[c] = true
		}
	}
	for _, s := range SplitSlot(b) {
		cells, _ := slotCells(s)
		for _, c := range cells {
			if occ[c] {
				return true
			}
		}
	}
	return false
}

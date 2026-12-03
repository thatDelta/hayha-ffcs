package main

import "time"

type Course struct {
	SlotType    string // "theory" or "lab"
	CourseCode  string // e.g. BCSE332L
	CourseTitle string
	SlotName    string // e.g. A1, L3+L4
	Venue       string // e.g. AB3-603
	Faculty     string
	CourseType  string // TH, LO, SS, etc.
	Available   int    // vacancy count (-1 = unknown)
	Total       int    // total seats
}

type TimetableSlot struct {
	SlotName  string
	CourseCode string
	Venue      string
	Faculty    string
}

type Timetable struct {
	Mon, Tue, Wed, Thu, Fri, Sat, Sun []TimetableSlot
}

type SnipeTarget struct {
	CourseCode  string
	SlotName    string
	FacultyPref string // partial match, "" = any
}

type Config struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Targets  []SnipeTarget `json:"targets"`
	PollMs   int    `json:"poll_ms"` // sniper poll interval in ms
	DebugLog bool   `json:"debug_log"`
}

type SniperEvent struct {
	At      time.Time
	Course  string
	Slot    string
	Faculty string
	Found   bool
	Err     error
}

// VIT slot schedule for rendering
type SlotTime struct {
	Start string
	End   string
}

var theoryTimes = []SlotTime{
	{"08:00", "08:50"},
	{"08:55", "09:45"},
	{"09:50", "10:40"},
	{"10:45", "11:35"},
	{"11:40", "12:30"},
	{"12:35", "13:25"},
	// Lunch 13:25-14:00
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
	// Lunch
	{"14:00", "14:50"},
	{"14:50", "15:40"},
	{"15:50", "16:40"},
	{"16:40", "17:30"},
	{"17:40", "18:30"},
	{"18:30", "19:20"},
}

// Map theory slot labels per day per period (VIT Chennai slot system)
var theorySlotMap = map[string][7]string{
	// period: [mon, tue, wed, thu, fri, sat, sun]
	"p1":  {"A1", "B1", "C1", "D1", "E1", "X11", "Y11"},
	"p2":  {"F1", "G1", "A1", "B1", "C1", "X12", "Y12"},
	"p3":  {"D1", "E1", "F1", "G1", "TA1", "Y11", "X11"},
	"p4":  {"TB1", "TC1", "TD1", "TE1", "TF1", "Y12", "X12"},
	"p5":  {"TG1", "TAA1", "TBB1", "TCC1", "TDD1", "S8", "S10"},
	"p6":  {"S11", "-", "-", "-", "S15", "S8", "S10"},
	// Lunch
	"p7":  {"A2", "B2", "C2", "D2", "E2", "X21", "Y21"},
	"p8":  {"F2", "G2", "A2", "B2", "C2", "Z21", "Z21"},
	"p9":  {"D2", "E2", "F2", "G2", "TA2", "Y21", "X21"},
	"p10": {"TB2", "TC2", "TD2", "TE2", "TF2", "W21", "W21"},
	"p11": {"TG2", "TAA2", "TBB2", "TCC2", "TDD2", "W22", "W22"},
	"p12": {"S3", "S1", "S4", "S2", "-", "Z22", "Z22"},
}

var labSlotMap = map[string][7]string{
	"p1":  {"L1", "L7", "L13", "L19", "L25", "L71", "L83"},
	"p2":  {"L2", "L8", "L14", "L20", "L26", "L72", "L84"},
	"p3":  {"L3", "L9", "L15", "L21", "L27", "L73", "L85"},
	"p4":  {"L4", "L10", "L16", "L22", "L28", "L74", "L86"},
	"p5":  {"L5", "L11", "L17", "L23", "L29", "L75", "L87"},
	"p6":  {"L6", "L12", "L18", "L24", "L30", "L76", "L88"},
	// Lunch
	"p7":  {"L31", "L37", "L43", "L49", "L55", "L77", "L89"},
	"p8":  {"L32", "L38", "L44", "L50", "L56", "L78", "L90"},
	"p9":  {"L33", "L39", "L45", "L51", "L57", "L79", "L91"},
	"p10": {"L34", "L40", "L46", "L52", "L58", "L80", "L92"},
	"p11": {"L35", "L41", "L47", "L53", "L59", "L81", "L93"},
	"p12": {"L36", "L42", "L48", "L54", "L60", "L82", "L94"},
}

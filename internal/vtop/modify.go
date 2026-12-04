package vtop

import (
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

// In-place section change ("View / Modify" → Modify → Update).
//
// Verified on live AddDrop: editRegisteredSlots(courseId="classId/courseId/TYPE")
// returns form ModifySlot with radios name=courseOption, value
// "classId,courseId,TYPE,clashSlots", a <span>seats</span> beside each radio,
// row cells [Slot, Venue, Faculty, radio+seats], a hidden #mailOTP the page
// pre-fills itself, and an Update button with data-parameter1=oldClassId,
// data-parameter2=gCourseType. Update posts UpdateRegisteredSlots.
//
// The portal swaps your class atomically, so you are never without the
// course — the safest way to move sections. Theory/lab co-requisite pairs
// are refused by the portal ("not allowed to modify. Please delete and enroll
// again").

type ModOption struct {
	Value   string // full radio value, sent as newCourseDetail
	ClassID string
	Slot    string
	Venue   string
	Faculty string
	Seats   int
	Clash   string
	Full    bool // listed without a radio: no seat, watch-only
}

type ModifyPage struct {
	Param       string // "classId/courseId/TYPE" used to open it
	Info        string // portal message when modify isn't allowed
	OldClassID  string
	GCourseType string
	MailOTP     string // value the page itself carries in #mailOTP
	Options     []ModOption
	LabOptions  []ModOption // courseOption3 (courses with a lab part)
	LabRequired bool        // #labSlotVal == 1
}

func (m *ModifyPage) Allowed() bool {
	for _, o := range m.Options {
		if o.ClassID != "" {
			return m.OldClassID != ""
		}
	}
	return false
}

func parseModifyPage(body, param string) *ModifyPage {
	m := &ModifyPage{Param: param, Info: infoMessage(body)}
	doc := parseHTML(body)
	walk(doc, func(n *html.Node) bool {
		if n.Type != html.ElementNode {
			return true
		}
		switch n.Data {
		case "button":
			if strings.Contains(attr(n, "onclick"), "UpdateSlots") {
				m.OldClassID = attr(n, "data-parameter1")
				m.GCourseType = attr(n, "data-parameter2")
			}
		case "input":
			id, name := attr(n, "id"), attr(n, "name")
			switch {
			case id == "mailOTP" || name == "mailOTP":
				m.MailOTP = attr(n, "value")
			case id == "labSlotVal":
				m.LabRequired = attr(n, "value") == "1"
			case name == "courseOption" && strings.EqualFold(attr(n, "type"), "radio"):
				m.Options = append(m.Options, modOptionFromRadio(n))
			case name == "courseOption3" && strings.EqualFold(attr(n, "type"), "radio"):
				m.LabOptions = append(m.LabOptions, modOptionFromRadio(n))
			}
		}
		return true
	})
	if len(m.Options) > 0 { // a real Modify page: also list full rows shown without a radio
		for _, r := range radiolessRows(doc, facultyByRow(doc), "courseOption", "courseOption3") {
			o := ModOption{Slot: r.slot, Venue: r.venue, Faculty: r.faculty, Full: true}
			if isLabSlot(r.slot) {
				m.LabOptions = append(m.LabOptions, o)
			} else {
				m.Options = append(m.Options, o)
			}
		}
	}
	return m
}

func modOptionFromRadio(n *html.Node) ModOption {
	o := ModOption{Value: attr(n, "value")}
	parts := strings.Split(o.Value, ",")
	if len(parts) > 0 {
		o.ClassID = parts[0]
	}
	if len(parts) > 3 {
		o.Clash = parts[3]
	}
	if p := n.Parent; p != nil {
		walk(p, func(x *html.Node) bool {
			if x.Type == html.ElementNode && x.Data == "span" {
				if v, err := strconv.Atoi(strings.TrimSpace(nodeText(x))); err == nil {
					o.Seats = v
					return false
				}
			}
			return true
		})
	}
	for tr := n.Parent; tr != nil; tr = tr.Parent {
		if tr.Type == html.ElementNode && tr.Data == "tr" {
			var cells []string
			for c := tr.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode && c.Data == "td" {
					cells = append(cells, nodeText(c))
				}
			}
			row := strings.Join(cells, " | ")
			o.Slot = findSlot(row)
			o.Venue = reVenue.FindString(row)
			if len(cells) >= 3 {
				o.Faculty = cells[2]
			}
			break
		}
	}
	return o
}

// modifyParam rebuilds the Modify button's data-parameter1 for a course.
func modifyParam(c Course) string {
	if len(c.ClassIDs) == 0 || c.CourseID == "" || c.CourseType == "" {
		return ""
	}
	return BareClassID(c.ClassIDs[0]) + "/" + c.CourseID + "/" + c.CourseType
}

// ModifyPage opens the in-place modify screen for a held course (read-only).
func (c *Client) ModifyPage(course Course) (*ModifyPage, error) {
	param := modifyParam(course)
	if param == "" {
		return nil, fmt.Errorf("%s: classId/courseId/type unknown", course.CourseCode)
	}
	body, err := c.Post(c.ep.Modify, url.Values{"courseId": {param}, "null": {"null"}})
	if err != nil {
		return nil, err
	}
	m := parseModifyPage(body, param)
	if !m.Allowed() {
		return m, errors.New(FirstNonEmpty(m.Info, "portal shows no modify options for "+course.CourseCode))
	}
	return m, nil
}

// UpdateSlot moves you to opt in one atomic request, exactly as the Update
// button does, then verifies against View/Modify.
func (c *Client) UpdateSlot(course Course, m *ModifyPage, opt ModOption, lab *ModOption) (RegisterResult, error) {
	if m.LabRequired && lab == nil {
		return RegisterResult{}, errors.New("this course needs a lab section chosen too")
	}
	courseOption1 := "undefined" // $('input:radio[name=courseOption3]:checked').val() with none
	if lab != nil {
		courseOption1 = lab.Value
	}
	form := url.Values{
		"newCourseDetail": {opt.Value},
		"oldClassId":      {m.OldClassID},
		"mailOTP":         {m.MailOTP},
		"gCourseType":     {m.GCourseType},
		"courseOption1":   {courseOption1},
		"null":            {"null"},
	}
	t0 := time.Now()
	body, err := c.Post(c.ep.Update, form)
	res := RegisterResult{Took: time.Since(t0)}
	if err != nil {
		return res, err
	}
	res.Msg = FirstNonEmpty(infoMessage(body), extractAlert(body), "no message")
	// Trust only the registered list.
	courses, _, verr := c.RegisteredCourses()
	if verr != nil {
		return res, fmt.Errorf("update sent (%s) but verification failed: %v — check View/Modify", res.Msg, verr)
	}
	for _, cr := range courses {
		if cr.CourseCode != course.CourseCode {
			continue
		}
		for _, id := range cr.ClassIDs {
			if BareClassID(id) == BareClassID(opt.ClassID) {
				res.OK = true
				return res, nil
			}
		}
		res.Msg += " (still in " + cr.Slot + ")"
		return res, nil
	}
	return res, fmt.Errorf("%s missing from registered list after update — check the portal NOW", course.CourseCode)
}

// SortModOptions: options in preferSlot first, then most seats.
func SortModOptions(opts []ModOption, preferSlot string) []ModOption {
	// sorted in place (not keyed by class id: full rows have none)
	out := append([]ModOption(nil), opts...)
	pref := strings.Join(SplitSlot(preferSlot), "+")
	sort.SliceStable(out, func(i, j int) bool {
		pi := pref != "" && strings.Join(SplitSlot(out[i].Slot), "+") == pref
		pj := pref != "" && strings.Join(SplitSlot(out[j].Slot), "+") == pref
		if pi != pj {
			return pi
		}
		return out[i].Seats > out[j].Seats
	})
	return out
}

func FilterModOptions(opts []ModOption, slotFilter, facultyFilter string) []ModOption {
	var out []ModOption
	want := SplitSlot(slotFilter)
	for _, o := range opts {
		if facultyFilter != "" && !strings.Contains(strings.ToUpper(o.Faculty+" "+o.Venue), strings.ToUpper(facultyFilter)) {
			continue
		}
		have := map[string]bool{}
		for _, p := range SplitSlot(o.Slot) {
			have[p] = true
		}
		ok := true
		for _, w := range want {
			if !have[w] {
				ok = false
			}
		}
		if ok {
			out = append(out, o)
		}
	}
	return out
}

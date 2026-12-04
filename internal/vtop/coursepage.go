package vtop

import (
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// CoursePage is the course-registration page the portal shows after you
// click "Proceed" on a course (processCourseRegistration). Everything the
// browser's registerCourse() reads lives here, so we can rebuild its request
// byte-for-byte instead of guessing.
//
// Verified against the live AddDrop portal (Winter 2026-27):
//   - theory radios:  <input type=radio name=classnbr1 value="GEN/CH2026..."
//     data-parameter2=ERP data-parameter3=TYPE data-parameter4=CLASSID> <span>SEATS</span>
//   - lab radios:     name=classnbr2, same shape
//   - per-row hidden: clashSlots1 / clashSlots2 (all rows share the same id;
//     the browser's $('#clashSlots1') therefore reads the FIRST)
//   - page hidden:    courseFlag, CourseOption, subCourseOption, subCourseType,
//     subCourseDate, courseCodehid, courseTypehid, courseIdhid,
//     page, searchType, searchVal, epjSlotFlag, courseType (one
//     per component), crCourseStatus, crCourseId/Code/Type, crSub*
//   - no courseCat radio exists, so the browser sends courseCat=undefined
//   - if you already hold the course: no table, infoMessage
//     "You had already registered this course."
type CoursePage struct {
	Hidden        map[string]string // first value per id/name (what jQuery's $('#x').val() returns)
	CourseTypes   []string          // all <input name=courseType> values, in order (clArr)
	Theory        []Section         // classnbr1
	Labs          []Section         // classnbr2
	Clash1        string            // first clashSlots1
	Clash2        string            // first clashSlots2
	CourseOptions []string          // CourseOption radio values (e.g. "RGR" = Regular)
	Info          string            // infoMessage (e.g. already registered)
	RegisterURL   string            // from the Register button (data-parameter1)

	// LabsBy: the labs VTOP lists for each theory section (bare class id),
	// read with viewCorrespondingCourse during a brief drop.
	LabsBy map[string][]Section
}

// LabsFor: the labs that go with theory — the ones VTOP listed for it, else
// the page's lab rows of the same teacher (VTOP pairs theory and lab by
// teacher), else nil (not read).
func (p *CoursePage) LabsFor(theory Section) []Section {
	if p == nil {
		return nil
	}
	if l, ok := p.LabsBy[BareClassID(theory.ClassID)]; ok && theory.ClassID != "" {
		return l
	}
	var same []Section
	for _, l := range p.Labs {
		if TeacherOf(l.Faculty) == TeacherOf(theory.Faculty) {
			same = append(same, l)
		}
	}
	return same
}

var reInfoMsg = regexp.MustCompile(`var\s+infoMessage\s*=\s*"([^"]*)"`)

func parseCoursePage(body string) *CoursePage {
	p := &CoursePage{Hidden: map[string]string{}}
	if m := reInfoMsg.FindStringSubmatch(body); m != nil {
		p.Info = m[1]
	}
	doc := parseHTML(body)
	facs := facultyByRow(doc)
	walk(doc, func(n *html.Node) bool {
		if n.Type != html.ElementNode {
			return true
		}
		switch n.Data {
		case "button":
			if strings.Contains(attr(n, "onclick"), "registerCourse") && p.RegisterURL == "" {
				p.RegisterURL = attr(n, "data-parameter1")
			}
		case "input":
			name, id, val := attr(n, "name"), attr(n, "id"), attr(n, "value")
			typ := strings.ToLower(attr(n, "type"))
			switch {
			case name == "CourseOption" && typ == "radio":
				// courseFlag=1 pages (verified live): <input type=radio
				// id=CourseOption value=RGR>. The browser needs it checked;
				// $('#CourseOption').val() reads the first one regardless.
				p.CourseOptions = append(p.CourseOptions, val)
				if _, ok := p.Hidden["CourseOption"]; !ok {
					p.Hidden["CourseOption"] = val
				}
			case name == "classnbr1" || name == "classnbr2":
				s := sectionFromRadio(n, facs)
				if name == "classnbr1" {
					p.Theory = append(p.Theory, s)
				} else {
					p.Labs = append(p.Labs, s)
				}
			case name == "courseType" || id == "courseType":
				p.CourseTypes = append(p.CourseTypes, val)
				if _, ok := p.Hidden["courseType"]; !ok {
					p.Hidden["courseType"] = val
				}
			case typ == "hidden" || typ == "":
				key := id
				if key == "" {
					key = name
				}
				if key == "" {
					return true
				}
				if key == "clashSlots1" && p.Clash1 == "" {
					p.Clash1 = val
				}
				if key == "clashSlots2" && p.Clash2 == "" {
					p.Clash2 = val
				}
				if _, ok := p.Hidden[key]; !ok {
					p.Hidden[key] = val
				}
			}
		}
		return true
	})
	// per-row clash strings (for display/clash checks), matched by row order
	attachRowClash(doc, p)
	// sections listed without a radio (full): shown, watchable by slot/faculty
	for _, r := range radiolessRows(doc, facs, "classnbr1", "classnbr2") {
		// "Full" (live, theory rows without a radio), or a seat count on rows
		// listed for information (e.g. a "Lab Slots" block before a theory
		// is picked): either way there's no class id to register with.
		s := Section{Slot: r.slot, Venue: r.venue, Faculty: r.faculty, SeatsKnown: true, Full: true}
		if n, err := strconv.Atoi(strings.TrimSpace(r.avail)); err == nil {
			s.Seats, s.Full = n, n <= 0
		}
		if isLabSlot(r.slot) {
			p.Labs = append(p.Labs, s)
		} else {
			p.Theory = append(p.Theory, s)
		}
	}
	return p
}

func sectionFromRadio(n *html.Node, facs map[*html.Node]string) Section {
	s := Section{
		ClassID: attr(n, "value"), // keep the "GEN/" prefix: the portal expects it
		ERP:     attr(n, "data-parameter2"),
		Attrs:   map[string]string{},
	}
	for _, a := range n.Attr {
		s.Attrs[a.Key] = a.Val
	}
	if p := n.Parent; p != nil {
		walk(p, func(x *html.Node) bool {
			if s.SeatsKnown {
				return false
			}
			if x.Type == html.ElementNode && x.Data == "span" {
				if v, err := strconv.Atoi(strings.TrimSpace(nodeText(x))); err == nil {
					s.Seats, s.SeatsKnown = v, true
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
			// this row's own clash string (full rows carry one too, so
			// matching by position would shift them)
			walk(tr, func(x *html.Node) bool {
				if x.Type == html.ElementNode && x.Data == "input" && s.ClashSlot == "" {
					if id := attr(x, "id"); id == "clashSlots1" || id == "clashSlots2" {
						s.ClashSlot = attr(x, "value")
					}
				}
				return true
			})
			s.Slot = findSlot(row)
			s.Venue = reVenue.FindString(row)
			// the column headed "Faculty" when there is one; otherwise the
			// cell that reads like a name (not seats, slot, venue or clash)
			if f, ok := facs[tr]; ok && looksLikeName(f) {
				s.Faculty = f
			} else {
				for i := len(cells) - 1; i >= 0; i-- {
					if c := clean(cells[i]); looksLikeName(c) && c != s.Venue {
						s.Faculty = c
						break
					}
				}
			}
			if !s.SeatsKnown && strings.Contains(strings.ToLower(row), "full") {
				s.SeatsKnown = true
			}
			break
		}
	}
	return s
}

func attachRowClash(doc *html.Node, p *CoursePage) {
	var c1, c2 []string
	walk(doc, func(n *html.Node) bool {
		if n.Type == html.ElementNode && n.Data == "input" {
			switch attr(n, "id") {
			case "clashSlots1":
				c1 = append(c1, attr(n, "value"))
			case "clashSlots2":
				c2 = append(c2, attr(n, "value"))
			}
		}
		return true
	})
	// fallback by order, only for sections whose row had none
	for i := range p.Theory {
		if i < len(c1) && p.Theory[i].ClashSlot == "" && !p.Theory[i].Full {
			p.Theory[i].ClashSlot = c1[i]
		}
	}
	for i := range p.Labs {
		if i < len(c2) && p.Labs[i].ClashSlot == "" && !p.Labs[i].Full {
			p.Labs[i].ClashSlot = c2[i]
		}
	}
}

// AlreadyRegistered reports the portal hiding the table because you hold it.
func (p *CoursePage) AlreadyRegistered() bool {
	return strings.Contains(strings.ToLower(p.Info), "already registered")
}

func (p *CoursePage) NeedsLab() bool {
	for _, t := range p.CourseTypes {
		if t == "ELA" || t == "EOP" || (t == "LO" && p.Hidden["crCourseStatus"] == "1") {
			return true
		}
	}
	return false
}

// RegisterForm reproduces the browser's registerCourse() request for the
// chosen theory section (and lab section for embedded theory+lab courses).
func (p *CoursePage) RegisterForm(theory Section, lab *Section) url.Values {
	h := func(k string) string { return p.Hidden[k] }
	classID2 := ""
	clash := p.Clash1 + ","
	if lab != nil {
		classID2 = lab.ClassID
		clash += p.Clash2
	}
	courseFlg := h("courseFlag")
	courseOption, subOpt, subType, subDate := "", "", "", ""
	crSubOpt, crSubType, crSubDate := "", "", ""
	// In registerCourse() the crSub* variables are only assigned when
	// courseFlg==3; otherwise they resolve to the global DOM elements with
	// those ids, so the browser literally sends "[object HTMLInputElement]".
	// Verified in a live request (2026-12-03).
	for k, dst := range map[string]*string{"crSubCourseOption": &crSubOpt, "crSubCourseType": &crSubType, "crSubCourseDate": &crSubDate} {
		if _, ok := p.Hidden[k]; ok {
			*dst = "[object HTMLInputElement]"
		}
	}
	switch courseFlg {
	case "1":
		// the checked CourseOption radio; Regular (RGR) is what a normal
		// registration picks (live: "Select the course option" if empty)
		courseOption = pickCourseOption(p.CourseOptions, h("CourseOption"))
	case "2":
		courseOption, subOpt = h("CourseOption"), h("subCourseOption")
	case "3":
		courseOption, subOpt = h("CourseOption"), h("subCourseOption")
		subType, subDate = h("subCourseType"), h("subCourseDate")
		crSubOpt, crSubType, crSubDate = h("crSubCourseOption"), h("crSubCourseType"), h("crSubCourseDate")
	}
	return url.Values{
		"ClassID":           {theory.ClassID + "," + classID2 + ","},
		"courseId":          {h("courseIdhid")},
		"courseType":        {h("courseTypehid")},
		"courseCode":        {h("courseCodehid")},
		"courseCat":         {"undefined"}, // no courseCat radio on AddDrop pages
		"courseOption":      {courseOption},
		"clashSlot":         {clash},
		"pageSize":          {"10"},
		"page":              {h("page")},
		"subCourseOption":   {subOpt},
		"subCourseType":     {subType},
		"subCourseDate":     {subDate},
		"searchType":        {h("searchType")},
		"searchVal":         {h("searchVal")},
		"clArr":             {strings.Join(p.CourseTypes, ",")},
		"epjSlotFlag":       {h("epjSlotFlag")},
		"crCourseStatus":    {h("crCourseStatus")},
		"crCourseId":        {h("crCourseId")},
		"crCourseCode":      {h("crCourseCode")},
		"crCourseType":      {h("crCourseType")},
		"crSubCourseOption": {crSubOpt},
		"crSubCourseType":   {crSubType},
		"crSubCourseDate":   {crSubDate},
		"null":              {"null"}, // csrfId: button has no data-csrf* attrs → "null=null"
	}
}

func pickCourseOption(opts []string, fallback string) string {
	for _, o := range opts {
		if o == "RGR" {
			return o
		}
	}
	if len(opts) > 0 {
		return opts[0]
	}
	return fallback
}

// bareClassID strips a "GEN/" style prefix.
func BareClassID(id string) string {
	if i := strings.LastIndex(id, "/"); i >= 0 {
		return id[i+1:]
	}
	return id
}

// FindClass returns the theory section whose class id matches (prefix-agnostic).
func (p *CoursePage) FindClass(classID string) *Section {
	want := BareClassID(classID)
	if want == "" {
		return nil
	}
	for i := range p.Theory {
		if BareClassID(p.Theory[i].ClassID) == want {
			return &p.Theory[i]
		}
	}
	return nil
}

// SortSections orders sections for display: ones in preferSlot first, then
// by most seats. Used for courses with many sections (e.g. soft skills).
func SortSections(secs []Section, preferSlot string) []Section {
	out := append([]Section(nil), secs...)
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

// FilterSections keeps sections whose slot contains every part of filter
// ("F2" matches "F2+TF2"), case-insensitive. Empty filter keeps all.
func FilterSections(secs []Section, filter string) []Section {
	want := SplitSlot(filter)
	if len(want) == 0 {
		return secs
	}
	var out []Section
	for _, s := range secs {
		have := map[string]bool{}
		for _, p := range SplitSlot(s.Slot) {
			have[p] = true
		}
		ok := true
		for _, w := range want {
			if !have[w] {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, s)
		}
	}
	return out
}

// hasClasses: at least one section with a radio. Full rows alone (no class
// ids) still mean the page's sections were shown; an "already registered"
// page has neither.
func (p *CoursePage) hasClasses() bool {
	if p.AlreadyRegistered() {
		for _, s := range p.Theory {
			if s.ClassID != "" {
				return true
			}
		}
		return false
	}
	return len(p.Theory) > 0
}

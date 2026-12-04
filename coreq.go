package main

import (
	"errors"
	"net/url"
	"strings"
)

// Theory + lab courses (verified live 2026-12-03, BCSE417L Machine Vision):
// clicking a theory radio calls viewCorrespondingCourse(courseId, erpId,
// genericCourseType, classId, page), taken from the radio's data-parameter1..5.
// The portal answers with the same page, that theory CHECKED, and only the
// labs that go with it. Its hidden fields differ from the first page
// (searchType/searchVal are empty; the first clashSlots2 is the compatible
// lab's), and registerCourse() reads them from this page. So a theory+lab
// register is: course page → SelectTheory → register(theory, lab) in ONE
// request (ClassID = theory,lab,).

// SelectTheory performs the theory radio's click. Read-only.
func (c *Client) SelectTheory(theory Section) (*CoursePage, error) {
	a := theory.Attrs
	if a["data-parameter1"] == "" || a["data-parameter4"] == "" {
		return nil, errors.New("theory section has no selection data")
	}
	c.navMu.Lock()
	// the portal only accepts this right after the course's own page
	if c.curPage != a["data-parameter1"] {
		p, err := c.coursePageLocked(a["data-parameter1"])
		if err != nil {
			c.navMu.Unlock()
			return p, err // e.g. ErrSectionsHidden: you hold it, nothing to select
		}
		if fresh := p.FindClass(a["data-parameter4"]); fresh != nil {
			a = fresh.Attrs
		}
	}
	body, err := c.Post(c.ep.LabSections, url.Values{
		"courseId":          {a["data-parameter1"]},
		"erpId":             {a["data-parameter2"]},
		"genericCourseType": {a["data-parameter3"]},
		"classId":           {a["data-parameter4"]},
		"page":              {a["data-parameter5"]},
		"null":              {"null"},
	})
	c.navMu.Unlock()
	if err != nil {
		return nil, err
	}
	p := parseCoursePage(body)
	if len(p.Theory) == 0 {
		return p, errors.New(firstNonEmpty(p.Info, "theory selection page not recognised"))
	}
	return p, nil
}

// pickLab chooses a lab from a SelectTheory page: wantClass if given (exact
// re-add), otherwise the first with a seat that matches slotPref and passes ok.
func pickLab(p *CoursePage, wantClass, slotPref string, ok func(Section) bool) *Section {
	for i := range p.Labs {
		l := &p.Labs[i]
		if wantClass != "" {
			if bareClassID(l.ClassID) == bareClassID(wantClass) {
				return l
			}
			continue
		}
		if l.SeatsKnown && l.Seats <= 0 {
			continue
		}
		if slotPref != "" && !strings.Contains(strings.ToUpper(l.Slot), strings.ToUpper(slotPref)) {
			continue
		}
		if ok != nil && !ok(*l) {
			continue
		}
		return l
	}
	return nil
}

// registerSection registers theory from page p the way the browser does: for
// theory+lab courses it selects the theory first and registers with a lab
// from the compatible list (labClass for an exact re-add, else pickLab).
// Returns the lab used (nil for theory-only).
func (c *Client) registerSection(p *CoursePage, theory Section, labClass, labPref string, labOK func(Section) bool) (RegisterResult, *Section, error) {
	if !p.needsLab() {
		res, err := c.RegisterForm(p.RegisterURL, p.RegisterForm(theory, nil))
		return res, nil, err
	}
	sel, err := c.SelectTheory(theory)
	if err != nil {
		return RegisterResult{}, nil, err
	}
	th := sel.FindClass(theory.ClassID)
	if th == nil {
		th = &theory
	}
	lab := pickLabFor(sel, *th, labClass, labPref, labOK)
	if lab == nil {
		return RegisterResult{Msg: "no compatible lab with a free seat"}, nil, nil
	}
	url := firstNonEmpty(sel.RegisterURL, p.RegisterURL)
	res, err := c.RegisterForm(url, sel.RegisterForm(*th, lab))
	return res, lab, err
}

// teacherOf: "JOHN DOE - 52299" / "JOHN DOE" -> "JOHN DOE".
func teacherOf(fac string) string {
	if i := strings.Index(fac, " - "); i >= 0 {
		fac = fac[:i]
	}
	return strings.ToUpper(strings.TrimSpace(fac))
}

// pickLabFor picks the lab for theory: the portal accepts the lab taught by
// the theory's own teacher, so a free lab of that teacher comes first; any
// other compatible lab only if the page lists none of theirs.
func pickLabFor(p *CoursePage, theory Section, wantClass, slotPref string, ok func(Section) bool) *Section {
	if wantClass == "" && theory.Faculty != "" {
		t := teacherOf(theory.Faculty)
		same := func(l Section) bool { return teacherOf(l.Faculty) == t && (ok == nil || ok(l)) }
		if l := pickLab(p, "", slotPref, same); l != nil {
			return l
		}
	}
	return pickLab(p, wantClass, slotPref, ok)
}

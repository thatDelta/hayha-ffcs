package main

import (
	"errors"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/net/html"
)

// ListedCourse is one row of a category's course list (read-only).
type ListedCourse struct {
	CourseID string // CH_BCSE417L_00110
	Code     string
	Title    string
	Type     string // TH, LO, SS, ...
	Credits  string
	Coreq    string // co-requisite course code, if any
	Status   string // button text, e.g. Proceed
}

var (
	reCodeCell = regexp.MustCompile(`^\s*([A-Z]{3,5}\d{3}[A-Z]?)\s*-\s*(.*?)\s*-\s*([A-Z]{2,4})\s*$`)
	reCredit   = regexp.MustCompile(`^\d+(\.\d+)?$`)
	reCode     = regexp.MustCompile(`^[A-Z]{3,5}\d{3}[A-Z]?$`)
)

func parseCourseList(body string) []ListedCourse {
	var out []ListedCourse
	walk(parseHTML(body), func(n *html.Node) bool {
		if n.Type != html.ElementNode || n.Data != "tr" {
			return true
		}
		var id, status string
		walk(n, func(x *html.Node) bool {
			if x.Type == html.ElementNode && strings.HasPrefix(attr(x, "data-parameter1"), "CH_") && id == "" {
				id, status = attr(x, "data-parameter1"), clean(nodeText(x))
			}
			return true
		})
		if id == "" {
			return true
		}
		var cells []string
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && (c.Data == "td" || c.Data == "th") {
				cells = append(cells, clean(nodeText(c)))
			}
		}
		lc := ListedCourse{CourseID: id, Status: status}
		for i, cell := range cells {
			if m := reCodeCell.FindStringSubmatch(cell); m != nil && lc.Code == "" {
				lc.Code, lc.Title, lc.Type = m[1], strings.TrimSuffix(strings.TrimSpace(m[2]), "-"), m[3]
				continue
			}
			if i > 0 && reCredit.MatchString(cell) && strings.Contains(cell, ".") && lc.Credits == "" {
				lc.Credits = cell
				continue
			}
			if f := strings.Fields(cell); len(f) > 0 && reCode.MatchString(f[0]) && lc.Code != "" && f[0] != lc.Code && lc.Coreq == "" {
				lc.Coreq = f[0]
			}
		}
		if lc.Code == "" { // fall back to the id: CH_<CODE>_<n>
			if p := strings.Split(id, "_"); len(p) >= 2 {
				lc.Code = p[1]
			}
		}
		out = append(out, lc)
		return false
	})
	return out
}

// CourseList returns every course in a category (all pages merged).
func (c *Client) CourseList(code string) ([]ListedCourse, error) {
	var all []ListedCourse
	seen := map[string]bool{}
	c.navMu.Lock()
	defer c.navMu.Unlock()
	for page := 1; page <= 30; page++ {
		body, err := c.listCategory(code, page)
		if err != nil {
			return all, err
		}
		if page == 1 && len(parseCourseList(body)) == 0 {
			if msg := infoMessage(body); msg != "" {
				return nil, errors.New(msg)
			}
		}
		fresh := 0
		for _, lc := range parseCourseList(body) {
			if !seen[lc.CourseID] {
				seen[lc.CourseID] = true
				all = append(all, lc)
				fresh++
			}
		}
		if fresh == 0 {
			break
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Code < all[j].Code })
	return all, nil
}

// builtinCategories is the fallback list (when the main page gave none).
func builtinCategories() []Category {
	names := map[string]string{"SPE": "Specialization Elective", "DC": "Discipline Core", "OE": "Open Elective",
		"DLES": "Discipline-linked Engineering Sciences", "FCHSSM": "Foundation Core - Humanities, Social Sciences and Management",
		"FCBSM": "Foundation Core - Basic Sciences and Mathematics", "FCBES": "Foundation Core - Basic Engineering Sciences",
		"PI": "Projects and Internship", "NGCR": "Non-graded Core Requirement", "COMP": "Compulsory Course",
		"BC": "Bridge Course", "RR": "Re-registration", "CBCSMIN": "Minor"}
	var out []Category
	for _, code := range categoryScanOrder {
		out = append(out, Category{Code: code, Label: names[code]})
	}
	return out
}

// cartItem is a section you're considering (timetable preview only).
type cartItem struct {
	Course   Course   // CourseCode, Slot (theory+lab joined), Venue, Faculty
	Replaces []string // held course codes this would push out (clashes)
}

// clashesWith lists held courses (ignoring code and its partner) clashing with slot.
func clashesWith(slot, code string, held []Course) []string {
	var out []string
	for _, h := range held {
		if h.CourseCode == code || coreqPartner(code, []Course{h}) != nil {
			continue
		}
		if slotsClash(h.Slot, slot) {
			out = append(out, h.CourseCode)
		}
	}
	return out
}

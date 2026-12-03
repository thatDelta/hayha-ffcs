package main

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// Category names as shown in View/Modify → registrationOption codes on the
// main page (verified live, Winter 2026-27).
var categoryCodes = map[string]string{
	"compulsory course": "COMP",
	"foundation core - basic sciences and mathematics":             "FCBSM",
	"foundation core - basic engineering sciences":                 "FCBES",
	"foundation core - humanities, social sciences and management": "FCHSSM",
	"discipline-linked engineering sciences":                       "DLES",
	"discipline core":                                              "DC",
	"projects and internship":                                      "PI",
	"open elective":                                                "OE",
	"non-graded core requirement":                                  "NGCR",
	"bridge course":                                                "BC",
	"specialization elective":                                      "SPE",
	"specialisation elective":                                      "SPE",
	"re - registration":                                            "RR",
	"re-registration":                                              "RR",
	"minor":                                                        "CBCSMIN",
}

func categoryCode(name string) string {
	// View/Modify may append a basket: "Foundation Core - ... (GENERAL Basket)"
	if i := strings.Index(name, "("); i > 0 {
		name = name[:i]
	}
	return categoryCodes[strings.ToLower(strings.Join(strings.Fields(name), " "))]
}

var errUnknownCategory = errors.New("unknown category")

// PrimeCategory selects the course category, as clicking it on the main page
// does (processRegistrationOption). Read-only navigation.
func (c *Client) PrimeCategory(category string) error {
	code := categoryFor(category, c.Categories())
	if code == "" {
		return fmt.Errorf("%w %q", errUnknownCategory, category)
	}
	_, err := c.Post(c.ep.RegOption, url.Values{
		"registrationOption": {code}, "pageSize": {"10"}, "page": {"1"},
		"subCourseOption": {""}, "flag": {"0"}, "null": {"null"},
	})
	return err
}

// categoryScanOrder is the order FindCourseID searches the category lists.
var categoryScanOrder = []string{"SPE", "DC", "OE", "DLES", "FCHSSM", "FCBSM", "FCBES", "PI", "NGCR", "COMP", "BC", "RR", "CBCSMIN"}

var reCourseIDAttr = regexp.MustCompile(`data-parameter1="(CH_[A-Z0-9]+_\d+)"`)

// FindCourseID looks a course code up in the category lists (read-only).
// Course ids aren't predictable: BCSE418L is CH_BCSE418L_00110, not _00100.
// The category the course was found in stays selected, which is what the
// course page expects next.
func (c *Client) FindCourseID(code string) (id, category string, err error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	prefix := "CH_" + code + "_"
	for _, cat := range c.scanOrder() {
		seen := map[string]bool{}
		for page := 1; page <= 20; page++ {
			body, err := c.Post(c.ep.RegOption, url.Values{
				"registrationOption": {cat}, "pageSize": {"10"}, "page": {strconv.Itoa(page)},
				"subCourseOption": {""}, "flag": {"0"}, "null": {"null"},
			})
			if err != nil {
				return "", "", err
			}
			fresh := 0
			for _, m := range reCourseIDAttr.FindAllStringSubmatch(body, -1) {
				if strings.HasPrefix(m[1], prefix) {
					return m[1], cat, nil
				}
				if !seen[m[1]] {
					seen[m[1]] = true
					fresh++
				}
			}
			if fresh == 0 { // empty page or the portal repeating the last one
				break
			}
		}
	}
	return "", "", errors.New(code + " not found in any category list (not offered to you?)")
}

// DeleteConfirmPage is what the Delete button opens (no drop happens yet).
type DeleteConfirmPage struct {
	CourseID string // from the confirm button
	MailOTP  string // the page's own #mailOTP value
	HasForm  bool
	Info     string
}

func parseDeleteConfirm(body string) *DeleteConfirmPage {
	p := &DeleteConfirmPage{Info: infoMessage(body)}
	walk(parseHTML(body), func(n *html.Node) bool {
		if n.Type != html.ElementNode {
			return true
		}
		switch n.Data {
		case "form":
			if strings.EqualFold(attr(n, "name"), "DeleteConfirmation") || strings.EqualFold(attr(n, "id"), "DeleteConfirmation") {
				p.HasForm = true
			}
		case "input":
			if attr(n, "id") == "mailOTP" || attr(n, "name") == "mailOTP" {
				p.MailOTP = attr(n, "value")
			}
		case "button":
			if strings.Contains(attr(n, "onclick"), "processDeleteConfirmationCourseRegistration(") {
				p.CourseID = attr(n, "data-parameter1")
				p.HasForm = true
			}
		}
		return true
	})
	return p
}

// DropInit opens the delete confirmation for courseID. Non-destructive.
func (c *Client) DropInit(courseID string) (*DeleteConfirmPage, error) {
	body, err := c.Post(c.ep.DropInit, url.Values{"courseId": {courseID}, "null": {"null"}})
	if err != nil {
		return nil, err
	}
	p := parseDeleteConfirm(body)
	if !p.HasForm {
		return p, errors.New(firstNonEmpty(p.Info, "delete confirmation form not found"))
	}
	if p.CourseID == "" {
		p.CourseID = courseID
	}
	return p, nil
}

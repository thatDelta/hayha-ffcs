package main

import (
	"errors"
	"net/url"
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

// PrimeCategory selects the course category, as clicking it on the main page
// does (processRegistrationOption). Read-only navigation.
func (c *Client) PrimeCategory(category string) error {
	code := categoryCode(category)
	if code == "" {
		return errors.New("unknown category " + category)
	}
	_, err := c.Post(c.ep.RegOption, url.Values{
		"registrationOption": {code}, "pageSize": {"10"}, "page": {"1"},
		"subCourseOption": {""}, "flag": {"0"}, "null": {"null"},
	})
	return err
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

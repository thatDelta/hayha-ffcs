package main

import (
	"net/url"
	"strconv"
	"strings"
)

// The portal ties the course page to the category selected last
// (processRegistrationOption). A Re-registration course is listed under
// "Re - Registration" even though View/Modify shows its original category,
// and several snipers in different categories share one session, so the
// client remembers which category lists each course and re-selects it
// before loading that course's page.

// listCategory selects a category (one page of its list) and records every
// course id it lists. Callers hold navMu.
func (c *Client) listCategory(code string, page int) (string, error) {
	body, err := c.Post(c.ep.RegOption, url.Values{
		"registrationOption": {code}, "pageSize": {"10"}, "page": {strconv.Itoa(page)},
		"subCourseOption": {""}, "flag": {"0"}, "null": {"null"},
	})
	if err != nil {
		return body, err
	}
	c.curCat = code
	c.curPage = "" // a category list replaces the open course page
	if c.catOf == nil {
		c.catOf = map[string]string{}
	}
	for _, m := range reCourseIDAttr.FindAllStringSubmatch(body, -1) {
		if _, ok := c.catOf[m[1]]; !ok {
			c.catOf[m[1]] = code
		}
	}
	return body, nil
}

// categoryOf returns the category known to list courseID ("" if unknown).
func (c *Client) categoryOf(courseID string) string {
	c.navMu.Lock()
	defer c.navMu.Unlock()
	return c.catOf[courseID]
}

// setCategoryOf pins courseID to a category for the next course-page load.
func (c *Client) setCategoryOf(courseID, code string) {
	c.navMu.Lock()
	defer c.navMu.Unlock()
	if c.catOf == nil {
		c.catOf = map[string]string{}
	}
	c.catOf[courseID] = code
}

// categoryCandidates is the order to try when a course page won't load under
// the category we assumed: Re-registration first, then every other one.
func (c *Client) categoryCandidates() []string {
	out := []string{}
	seen := map[string]bool{}
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, x := range c.scanOrder() {
		if x == "RR" || strings.Contains(normCat(labelOf(c, x)), "re registration") {
			add(x)
		}
	}
	for _, x := range c.scanOrder() {
		add(x)
	}
	return out
}

func labelOf(c *Client, code string) string {
	for _, x := range c.Categories() {
		if x.Code == code {
			return x.Label
		}
	}
	return ""
}

// isCreditsDone reports the portal's "already earned the required number of
// credits" refusal for a category list.
func isCreditsDone(msg string) bool {
	return strings.Contains(strings.ToLower(msg), "earned the required")
}

// PrimeCode selects a category by its registrationOption code.
func (c *Client) PrimeCode(code string) error {
	c.navMu.Lock()
	defer c.navMu.Unlock()
	_, err := c.listCategory(code, 1)
	return err
}

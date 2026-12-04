package main

import (
	"errors"
	"fmt"
	"time"
)

// markRoute records that courseID's page answered in the selected category
// (sections shown, or "already registered" while you hold it). Callers hold navMu.
func (c *Client) markRoute(courseID string) {
	if c.routeOK == nil {
		c.routeOK = map[string]string{}
	}
	c.routeOK[courseID] = c.curCat
	if c.curCat != "" {
		if c.catOf == nil {
			c.catOf = map[string]string{}
		}
		c.catOf[courseID] = c.curCat
	}
}

func (c *Client) routeKnown(courseID string) bool {
	c.navMu.Lock()
	defer c.navMu.Unlock()
	_, ok := c.routeOK[courseID]
	return ok
}

func (c *Client) currentCategory() string {
	c.navMu.Lock()
	defer c.navMu.Unlock()
	return c.curCat
}

// probeRoute proves, before anything is dropped, that th's course page can
// be reached again: for a course you hold the portal must answer "already
// registered" (or show its sections). It tries the category the course is
// known under, the one its View/Modify category maps to, then the others
// (Re-registration first). If none answers, nothing is dropped.
func probeRoute(c *Client, th Course, emit func(OpStep)) error {
	if c.routeKnown(th.CourseID) {
		return nil
	}
	t0 := time.Now()
	tried := map[string]bool{}
	order := []string{c.categoryOf(th.CourseID), categoryFor(th.CourseCat, c.Categories())}
	order = append(order, c.categoryCandidates()...)
	order = append(order, "") // only if no category is known at all: the current one
	last := "no category to try"
	for _, cat := range order {
		if tried[cat] || len(tried) >= 6 || (cat == "" && (len(tried) > 0 || len(order) > 1 && anyNonEmpty(order))) {
			continue
		}
		tried[cat] = true
		if cat != "" {
			c.setCategoryOf(th.CourseID, cat)
		}
		_, err := c.CoursePage(th.CourseID)
		if err == nil || errors.Is(err, ErrSectionsHidden) {
			emit(OpStep{Step: "route", Status: "ok", Detail: "course page reachable in category " + firstNonEmpty(cat, "(current)") + " — safe to drop", Took: time.Since(t0)})
			return nil
		}
		last = err.Error()
	}
	err := fmt.Errorf("%s: couldn't reach its course page in any category (%s) — NOT dropping, since it couldn't be re-added", th.CourseCode, last)
	emit(OpStep{Step: "route", Status: "failed", Detail: err.Error(), Took: time.Since(t0)})
	return err
}

// selectCourseCategory selects the category that lists th (before the
// View/Modify read the Delete button comes from).
func selectCourseCategory(c *Client, th Course, emit func(OpStep)) error {
	if cat := c.categoryOf(th.CourseID); cat != "" {
		if err := c.PrimeCode(cat); err != nil {
			emit(OpStep{Step: "category", Status: "failed", Detail: err.Error() + " — nothing was changed"})
			return err
		}
		return nil
	}
	if th.CourseCat != "" {
		if err := c.PrimeCategory(th.CourseCat); errors.Is(err, errUnknownCategory) {
			emit(OpStep{Step: "category", Status: "warn", Detail: err.Error() + " — continuing without selecting it"})
		} else if err != nil {
			emit(OpStep{Step: "category", Status: "failed", Detail: err.Error() + " — nothing was changed"})
			return err
		}
	}
	return nil
}

func anyNonEmpty(xs []string) bool {
	for _, x := range xs {
		if x != "" {
			return true
		}
	}
	return false
}

package vtop

import (
	"fmt"
	"sync"
	"time"
)

// Quick-peek: the portal hides the sections of every course in a category
// whose credits you've completed ("already earned the required number of
// credits"). The check is lifted only while you don't hold a course there,
// so a peek drops one held course, reads the chosen course pages, and
// re-registers the same class through the normal reset path. Your seat is
// open for the drop→re-add window (~0.1-0.2 s per course read on top).

const (
	peekMax    = 6
	peekBudget = 1500 * time.Millisecond
)

type peekResult struct {
	Page *CoursePage
	At   time.Time
}

var (
	peekMu sync.Mutex
	peeked = map[string]peekResult{} // courseId -> last peek
)

func storePeek(id string, p *CoursePage) {
	peekMu.Lock()
	defer peekMu.Unlock()
	peeked[id] = peekResult{Page: p, At: time.Now()}
}

func LastPeek(id string) (peekResult, bool) {
	peekMu.Lock()
	defer peekMu.Unlock()
	r, ok := peeked[id]
	return r, ok
}

type PeekOp struct {
	Held       Course // the course given up for the peek (same category)
	Registered []Course
	Targets    []ListedCourse
	AllowDrop  bool
}

func (op PeekOp) Run(c *Client, emit func(OpStep)) error {
	if len(op.Targets) == 0 {
		return fmt.Errorf("no courses chosen to peek at")
	}
	targets := op.Targets
	if len(targets) > peekMax {
		targets = targets[:peekMax]
	}
	d := DropOp{Held: op.Held, Registered: op.Registered, AllowDrop: op.AllowDrop}
	d.AfterDrop = func(emit func(OpStep)) {
		start := time.Now()
		for i, t := range targets {
			if time.Since(start) > peekBudget {
				emit(OpStep{Step: "peek", Status: "warn", Detail: fmt.Sprintf("time budget used — skipped %d course(s) to keep the seat window short", len(targets)-i)})
				return
			}
			t0 := time.Now()
			p, err := c.CoursePage(t.CourseID)
			if err != nil {
				emit(OpStep{Step: "peek " + t.Code, Status: "warn", Detail: err.Error(), Took: time.Since(t0)})
				continue
			}
			storePeek(t.CourseID, p)
			emit(OpStep{Step: "peek " + t.Code, Status: "ok", Detail: fmt.Sprintf("%d sections", len(p.Theory)), Took: time.Since(t0)})
		}
	}
	return d.Run(c, emit)
}

// peekDonor picks the held course to give up for a peek in category code:
// one listed in that category, preferring a lone theory course (fastest,
// single re-register) over theory+lab pairs and embedded courses.
func PeekDonor(c *Client, code string, held []Course) (Course, bool) {
	var best Course
	score := -1
	for _, h := range held {
		cat := ""
		if c != nil {
			cat = FirstNonEmpty(c.categoryOf(h.CourseID), CategoryFor(h.CourseCat, c.Categories()))
		} else {
			cat = CategoryFor(h.CourseCat, nil)
		}
		if cat != code || len(h.ClassIDs) == 0 || h.CourseID == "" {
			continue
		}
		s := 3
		if CoreqPartner(h.CourseCode, held) != nil {
			s = 1
		}
		if EmbeddedLab(h) != "" {
			s = 2
		}
		if s > score {
			best, score = h, s
		}
	}
	return best, score >= 0
}

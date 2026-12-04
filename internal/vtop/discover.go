package vtop

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Discovery is strictly READ-ONLY. After login it saves the landing page,
// extracts every endpoint name referenced by the portal's own HTML/JS, and
// fetches only the ones that are navigation views. Anything whose name hints
// at a mutation (register/delete/update/drop/otp/...) is listed but never
// requested.

var (
	reLoadDiv  = regexp.MustCompile(`loadmydiv\(\s*['"]([A-Za-z0-9_/]+)['"]`)
	reAjaxURL  = regexp.MustCompile(`url\s*:\s*['"]([A-Za-z0-9_/]+)['"]`)
	reFormAct  = regexp.MustCompile(`action\s*=\s*['"]([A-Za-z0-9_/]+)['"]`)
	reJSCall   = regexp.MustCompile(`(?:doPost|ajaxCall|callAjax|postForm|\$\.post)\(\s*['"]([A-Za-z0-9_/]+)['"]`)
	reDataKeys = regexp.MustCompile(`(?s)data\s*:\s*(\{[^}]{0,400}\}|"[^"]{0,400}"|'[^']{0,400}')`)
	reInputNm  = regexp.MustCompile(`<input[^>]*name=["']([A-Za-z0-9_]+)["']`)

	unsafeWords = []string{"delete", "drop", "register", "update", "add", "save", "submit", "confirm",
		"process", "modify", "edit", "change", "remove", "cancel", "otp", "logout", "signout", "insert", "swap", "slot"}
)

func isSafeView(ep string) bool {
	l := strings.ToLower(ep)
	if !(strings.HasPrefix(l, "view") || strings.HasPrefix(l, "get") || strings.HasPrefix(l, "show") || strings.HasPrefix(l, "load")) {
		return false
	}
	if l == "viewstudentlogin1" {
		return false // that's the captcha refresher
	}
	for _, w := range unsafeWords {
		if strings.Contains(l, w) {
			// allow the known read-only registered-courses view
			if l == "viewregisteredcourses" || l == "viewregistered" {
				return true
			}
			return false
		}
	}
	return true
}

func extractEndpoints(body string) []string {
	var out []string
	for _, re := range []*regexp.Regexp{reLoadDiv, reAjaxURL, reFormAct, reJSCall} {
		for _, m := range re.FindAllStringSubmatch(body, -1) {
			ep := strings.Trim(m[1], "/")
			if ep != "" && !strings.Contains(ep, ".") && !strings.EqualFold(ep, "AddDrop") {
				out = append(out, ep)
			}
		}
	}
	return uniq(out)
}

type discoveryReport struct {
	dir     string
	fetched []string
	skipped []string
	errors  []string
}

// Discover crawls safe views (BFS, depth 2, at most 25 pages, spaced out).
func Discover(c *Client, outDir string, progress func(string)) (discoveryReport, error) {
	rep := discoveryReport{dir: outDir}
	if err := os.MkdirAll(outDir, 0700); err != nil {
		return rep, err
	}
	save := func(name, body string) {
		_ = os.WriteFile(filepath.Join(outDir, name+".html"), []byte(body), 0600)
	}
	landing := c.landingHTML
	save("000-landing", landing)

	allEPs := map[string][]string{} // endpoint -> pages it was seen on
	pageOf := map[string]string{"000-landing": landing}
	queue := []string{}
	visited := map[string]bool{}

	note := func(src, body string) {
		for _, ep := range extractEndpoints(body) {
			allEPs[ep] = append(allEPs[ep], src)
			if !visited[ep] && isSafeView(ep) {
				visited[ep] = true
				queue = append(queue, ep)
			}
		}
	}
	note("000-landing", landing)
	if c.mainHTML != "" {
		save("000-main", c.mainHTML)
		pageOf["000-main"] = c.mainHTML
		note("000-main", c.mainHTML)
	}
	// View/Modify is read-only (verified); it's the registered-courses source.
	if body, err := c.Post(c.ep.Registered, mainForm()); err == nil {
		save("000-view-modify", body)
		pageOf["000-view-modify"] = body
	} else {
		rep.errors = append(rep.errors, c.ep.Registered+": "+err.Error())
	}
	// Always look at the registered list even if the menu names it differently.
	for _, ep := range []string{} {
		if !visited[ep] && isSafeView(ep) {
			visited[ep] = true
			queue = append(queue, ep)
		}
	}

	n := 0
	for len(queue) > 0 && n < 25 {
		ep := queue[0]
		queue = queue[1:]
		n++
		progress(fmt.Sprintf("fetching %s (%d)", ep, n))
		body, err := c.Post(ep, nil)
		if err != nil {
			rep.errors = append(rep.errors, ep+": "+err.Error())
			continue
		}
		name := fmt.Sprintf("%03d-%s", n, strings.ReplaceAll(ep, "/", "_"))
		save(name, body)
		pageOf[name] = body
		rep.fetched = append(rep.fetched, ep)
		note(name, body)
		time.Sleep(400 * time.Millisecond)
	}

	// Endpoint inventory with the parameters the portal's JS sends to them.
	var b strings.Builder
	fmt.Fprintf(&b, "# hayha-ffcs discovery %s\n# base: %s\n\n", time.Now().Format(time.RFC3339), c.ep.Base)
	keys := make([]string, 0, len(allEPs))
	for k := range allEPs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, ep := range keys {
		status := "SKIPPED (may modify data)"
		if isSafeView(ep) {
			status = "fetched"
			if !contains(rep.fetched, ep) {
				status = "safe, not fetched"
			}
		} else {
			rep.skipped = append(rep.skipped, ep)
		}
		fmt.Fprintf(&b, "%-50s %s  seen in: %s\n", ep, status, strings.Join(uniq(allEPs[ep]), ","))
	}
	b.WriteString("\n# ajax payloads seen in pages\n")
	for name, body := range pageOf {
		for _, m := range reDataKeys.FindAllStringSubmatch(body, -1) {
			fmt.Fprintf(&b, "%s: data: %s\n", name, strings.Join(strings.Fields(m[1]), " "))
		}
		if ins := uniq(flatten(reInputNm.FindAllStringSubmatch(body, -1))); len(ins) > 0 {
			fmt.Fprintf(&b, "%s: inputs: %s\n", name, strings.Join(ins, ","))
		}
	}
	b.WriteString("\n# parse check\n")
	if courses := parseRegistered(strings.Join(values(pageOf), "\n")); len(courses) > 0 {
		for _, c := range courses {
			fmt.Fprintf(&b, "course %s slot=%s type=%s cat=%s courseId=%s classIds=%v\n",
				c.CourseCode, c.Slot, c.CourseType, c.CourseCat, c.CourseID, c.ClassIDs)
		}
	} else {
		b.WriteString("no courses parsed — parser needs updating for this layout\n")
	}
	if len(rep.errors) > 0 {
		b.WriteString("\n# errors\n" + strings.Join(rep.errors, "\n") + "\n")
	}
	err := os.WriteFile(filepath.Join(outDir, "endpoints.txt"), []byte(b.String()), 0600)
	return rep, err
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func flatten(ms [][]string) []string {
	var out []string
	for _, m := range ms {
		out = append(out, m[1])
	}
	return out
}

func values(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

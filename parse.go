package main

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// Parsers are deliberately layout-tolerant: they locate columns by header
// text and pull portal IDs out of attributes/onclick handlers by pattern, so a
// moved column or a renamed CSS class doesn't silently produce wrong data.

var (
	reCourseCode  = regexp.MustCompile(`\b[A-Z]{3,5}\d{3}[A-Z]?\b`)
	reCourseID    = regexp.MustCompile(`\b[A-Z]{2}_[A-Z0-9]{4,14}_\d{5}\b`)
	reClassID     = regexp.MustCompile(`\b[A-Z]{2}\d{11,15}\b`)
	reSlot        = regexp.MustCompile(`\b(?:L\d{1,2}|T?[A-G]{1,2}\d|S\d{1,2}|[WXYZ]\d{2})(?:\+(?:L\d{1,2}|T?[A-G]{1,2}\d|S\d{1,2}|[WXYZ]\d{2}))*\b`)
	reVenue       = regexp.MustCompile(`\b[A-Z]{2,5}\d?-\d{3}[A-Z]?\b`)
	reTTCell      = regexp.MustCompile(`\b((?:L\d{1,2}|T?[A-G]{1,2}\d|S\d{1,2}|[WXYZ]\d{2}))-([A-Z]{3,5}\d{3}[A-Z]?)-([A-Z]{2,3})-([A-Z]{2,5}\d?-\d{3}[A-Z]?)-ALL\b`)
	reInt         = regexp.MustCompile(`-?\d+`)
	reModifyParam = regexp.MustCompile(`data-parameter1="([A-Z]{2}\d{11,15})/([A-Z]{2}_[A-Z0-9]{4,14}_\d{5})/([A-Z]+)"`)
	reTrailingERP = regexp.MustCompile(`\s*-\s*(?:\d{4,6}|[A-Z]{3,6})$`)
	reERP         = regexp.MustCompile(`\s-\s*(\d{4,6})\s*$`)
	reSwalTitle   = regexp.MustCompile(`swal\(\s*(?:\{[^}]*?title\s*:\s*)?["']([^"']{3,200})["']`)
)

func parseHTML(s string) *html.Node {
	doc, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return &html.Node{Type: html.DocumentNode}
	}
	return doc
}

func walk(n *html.Node, fn func(*html.Node) bool) {
	if !fn(n) {
		return
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		walk(c, fn)
	}
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func nodeText(n *html.Node) string {
	var sb strings.Builder
	walk(n, func(x *html.Node) bool {
		if x.Type == html.ElementNode && (x.Data == "script" || x.Data == "style") {
			return false
		}
		if x.Type == html.TextNode {
			sb.WriteString(x.Data)
			sb.WriteByte(' ')
		}
		return true
	})
	return strings.Join(strings.Fields(sb.String()), " ")
}

func renderNode(n *html.Node) string {
	var b bytes.Buffer
	_ = html.Render(&b, n)
	return b.String()
}

type tableRow struct {
	node  *html.Node
	cells []*html.Node
	texts []string
	isTH  bool
}

func tableRows(table *html.Node) []tableRow {
	var rows []tableRow
	walk(table, func(n *html.Node) bool {
		if n != table && n.Type == html.ElementNode && n.Data == "table" {
			return false // nested tables handled separately
		}
		if n.Type == html.ElementNode && n.Data == "tr" {
			r := tableRow{node: n}
			th := 0
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode && (c.Data == "td" || c.Data == "th") {
					r.cells = append(r.cells, c)
					r.texts = append(r.texts, nodeText(c))
					if c.Data == "th" {
						th++
					}
				}
			}
			r.isTH = th > 0 && th == len(r.cells)
			rows = append(rows, r)
			return false
		}
		return true
	})
	return rows
}

// columnMap maps a field name to a column index using header keywords.
func columnMap(header []string) map[string]int {
	m := map[string]int{}
	set := func(k string, i int) {
		if _, ok := m[k]; !ok {
			m[k] = i
		}
	}
	for i, h := range header {
		l := strings.ToLower(h)
		switch {
		case strings.Contains(l, "code"):
			set("code", i)
		case strings.Contains(l, "title"):
			set("title", i)
		case strings.Contains(l, "category") || l == "cat" || strings.Contains(l, "course option"):
			set("cat", i)
		case strings.Contains(l, "type"):
			set("type", i)
		case strings.Contains(l, "venue"):
			set("venue", i)
		case strings.Contains(l, "slot"):
			set("slot", i)
		case strings.Contains(l, "faculty"), strings.Contains(l, "teacher"), strings.Contains(l, "employee"):
			set("faculty", i)
		case strings.Contains(l, "seat"), strings.Contains(l, "avail"), strings.Contains(l, "vacan"):
			set("seats", i)
		case strings.Contains(l, "class"):
			set("class", i)
		case strings.Contains(l, "course"):
			set("course", i)
		}
	}
	return m
}

func cell(r tableRow, m map[string]int, k string) string {
	if i, ok := m[k]; ok && i < len(r.texts) {
		return r.texts[i]
	}
	return ""
}

func headerFor(rows []tableRow) (map[string]int, int) {
	for i, r := range rows {
		if i > 3 {
			break
		}
		m := columnMap(r.texts)
		if len(m) >= 2 && !reCourseCode.MatchString(strings.Join(r.texts, " ")) {
			return m, i
		}
	}
	return map[string]int{}, -1
}

func uniq(xs []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range xs {
		if x != "" && !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func typeFromCode(code string) string {
	switch {
	case strings.HasSuffix(code, "L"):
		return "TH"
	case strings.HasSuffix(code, "P"):
		return "LO"
	case strings.HasSuffix(code, "J"):
		return "PJT"
	}
	return ""
}

// parseRegistered extracts registered courses from the registered-courses page
// (table form) and/or a timetable grid ("A2-BCSE332L-TH-AB3-603-ALL" cells).
func parseRegistered(body string) []Course {
	doc := parseHTML(body)
	byCode := map[string]*Course{}
	var order []string
	get := func(code string) *Course {
		if c, ok := byCode[code]; ok {
			return c
		}
		c := &Course{CourseCode: code}
		byCode[code] = c
		order = append(order, code)
		return c
	}

	walk(doc, func(n *html.Node) bool {
		if n.Type != html.ElementNode || n.Data != "table" {
			return true
		}
		rows := tableRows(n)
		hdr, hi := headerFor(rows)
		for i, r := range rows {
			if i <= hi || r.isTH {
				continue
			}
			rowText := strings.Join(r.texts, " | ")
			if reTTCell.MatchString(rowText) {
				continue // timetable grid; handled below
			}
			code := ""
			if v := cell(r, hdr, "code"); v != "" {
				code = reCourseCode.FindString(v)
			}
			if code == "" {
				code = reCourseCode.FindString(firstNonEmpty(cell(r, hdr, "course"), rowText))
			}
			if code == "" {
				continue
			}
			c := get(code)
			raw := renderNode(r.node)
			if c.CourseTitle == "" {
				c.CourseTitle = cell(r, hdr, "title")
				if c.CourseTitle == "" {
					if v := cell(r, hdr, "course"); v != "" {
						c.CourseTitle = strings.Trim(strings.TrimSpace(strings.Replace(v, code, "", 1)), "-– ")
					}
				}
			}
			if c.CourseType == "" {
				if f := strings.Fields(cell(r, hdr, "type")); len(f) > 0 {
					c.CourseType = f[0]
				}
			}
			if c.CourseCat == "" {
				c.CourseCat = cell(r, hdr, "cat")
			}
			// Embedded theory+lab courses have two rows with the same code (theory
			// and lab): merge them into one course whose slot holds both parts
			// and whose ClassIDs are [theory, lab].
			rowSlot := findSlot(cell(r, hdr, "slot"))
			if rowSlot == "" {
				rowSlot = findSlot(cell(r, hdr, "class"))
			}
			labRow := isLabSlot(rowSlot)
			switch {
			case c.Slot == "":
				c.Slot = rowSlot
			case rowSlot != "" && !strings.Contains("+"+c.Slot+"+", "+"+rowSlot+"+"):
				if labRow {
					c.Slot += "+" + rowSlot
				} else {
					c.Slot = rowSlot + "+" + c.Slot
				}
			}
			if c.Venue == "" {
				c.Venue = firstNonEmpty(reVenue.FindString(cell(r, hdr, "venue")), cell(r, hdr, "venue"))
			}
			if c.Faculty == "" {
				c.Faculty = cell(r, hdr, "faculty")
			}
			if c.CourseID == "" {
				c.CourseID = reCourseID.FindString(raw)
			}
			if ids := reClassID.FindAllString(raw, -1); labRow || len(c.ClassIDs) == 0 {
				c.ClassIDs = uniq(append(c.ClassIDs, ids...))
			} else {
				c.ClassIDs = uniq(append(ids, c.ClassIDs...)) // theory class first
			}
			// View/Modify layout: Modify button carries "classId/courseId/TYPE",
			// "Class Detail" is "classId - ERP - venue", Faculty is "NAME - ERP".
			if m := reModifyParam.FindStringSubmatch(raw); m != nil {
				if c.CourseType == "" || !labRow {
					c.CourseType = m[3]
				}
				if c.CourseID == "" {
					c.CourseID = m[2]
				}
			}
			if c.Venue == "" {
				c.Venue = reVenue.FindString(cell(r, hdr, "class"))
			}
			if m := reERP.FindStringSubmatch(c.Faculty); m != nil {
				c.ERP = m[1]
			}
			c.Faculty = reTrailingERP.ReplaceAllString(c.Faculty, "")
			if c.Slot == "" {
				c.Slot = findSlot(cell(r, hdr, "class"))
			}
		}
		return false
	})

	// Timetable-grid cells: SLOT-CODE-TYPE-VENUE-ALL
	slots := map[string][]string{}
	for _, m := range reTTCell.FindAllStringSubmatch(nodeText(doc), -1) {
		code := m[2]
		c := get(code)
		if c.CourseType == "" {
			c.CourseType = m[3]
		}
		if c.Venue == "" {
			c.Venue = m[4]
		}
		slots[code] = append(slots[code], m[1])
	}
	for code, ss := range slots {
		if c := byCode[code]; c.Slot == "" {
			c.Slot = strings.Join(uniq(ss), "+")
		}
	}

	out := make([]Course, 0, len(order))
	for _, code := range order {
		c := byCode[code]
		if c.CourseType == "" {
			c.CourseType = typeFromCode(code)
		}
		out = append(out, *c)
	}
	return out
}

// parseSections extracts section rows (one per class radio button).
func parseSections(body string) []Section {
	doc := parseHTML(body)
	var out []Section
	seen := map[string]bool{}

	// header map from the enclosing table, computed lazily per table
	hdrCache := map[*html.Node]map[string]int{}
	tableOf := func(n *html.Node) *html.Node {
		for p := n.Parent; p != nil; p = p.Parent {
			if p.Type == html.ElementNode && p.Data == "table" {
				return p
			}
		}
		return nil
	}
	rowOf := func(n *html.Node) *html.Node {
		for p := n.Parent; p != nil; p = p.Parent {
			if p.Type == html.ElementNode && p.Data == "tr" {
				return p
			}
		}
		return nil
	}

	walk(doc, func(n *html.Node) bool {
		if n.Type != html.ElementNode || n.Data != "input" {
			return true
		}
		val := attr(n, "value")
		name := strings.ToLower(attr(n, "name"))
		typ := strings.ToLower(attr(n, "type"))
		if !(typ == "radio" || typ == "checkbox" || strings.HasPrefix(name, "classnbr")) {
			return true
		}
		cid := reClassID.FindString(val)
		if cid == "" {
			return true
		}
		if seen[cid] {
			return true
		}
		seen[cid] = true
		s := Section{ClassID: cid, Attrs: map[string]string{}}
		for _, a := range n.Attr {
			s.Attrs[a.Key] = a.Val
		}
		s.ERP = firstNonEmpty(attr(n, "data-parameter2"), attr(n, "data-erpid"), attr(n, "data-erp"))
		s.ClashSlot = firstNonEmpty(attr(n, "data-clashslot"), attr(n, "data-clash"))

		// seats: a number in a <span> next to the radio (portal's markup)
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

		if tr := rowOf(n); tr != nil {
			var texts []string
			for c := tr.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode && (c.Data == "td" || c.Data == "th") {
					texts = append(texts, nodeText(c))
				}
			}
			rowText := strings.Join(texts, " | ")
			var hdr map[string]int
			if t := tableOf(tr); t != nil {
				if h, ok := hdrCache[t]; ok {
					hdr = h
				} else {
					hdr, _ = headerFor(tableRows(t))
					hdrCache[t] = hdr
				}
			}
			r := tableRow{texts: texts}
			s.Slot = findSlot(firstNonEmpty(cell(r, hdr, "slot"), rowText))
			s.Venue = reVenue.FindString(firstNonEmpty(cell(r, hdr, "venue"), rowText))
			s.Faculty = cell(r, hdr, "faculty")
			if s.Faculty == "" {
				s.Faculty = guessFaculty(texts)
			}
			if !s.SeatsKnown {
				if strings.Contains(strings.ToLower(rowText), "full") {
					s.Seats, s.SeatsKnown = 0, true
				} else if v := cell(r, hdr, "seats"); v != "" {
					if m := reInt.FindString(v); m != "" {
						s.Seats, _ = strconv.Atoi(m)
						s.SeatsKnown = true
					}
				}
			}
			if s.ClashSlot == "" {
				s.ClashSlot = reClashAttr(renderNode(tr))
			}
		}
		out = append(out, s)
		return true
	})
	return out
}

var reClashStr = regexp.MustCompile(`\b((?:[A-Z]{1,4}\d{1,2}/){1,}[A-Z]{1,4}\d{1,2},?)`)

func reClashAttr(raw string) string { return reClashStr.FindString(raw) }

// hasNextPage: the sections table is paginated (10 rows per page server-side,
// whatever pageSize we ask for). A full page means there may be another.
func hasNextPage(body string, page int) bool {
	n := len(parseSections(body))
	if n >= 10 {
		return true
	}
	// explicit pager link to the next page
	next := fmt.Sprint(page + 1)
	return strings.Contains(body, "page="+next) || strings.Contains(body, "('"+next+"')") || strings.Contains(body, "("+next+")")
}

// findSlot returns the first slot expression in s, ignoring venue prefixes
// such as the "AB3" in "AB3-603".
func findSlot(s string) string {
	for _, ix := range reSlot.FindAllStringIndex(s, -1) {
		if ix[1] < len(s) && s[ix[1]] == '-' {
			continue
		}
		return s[ix[0]:ix[1]]
	}
	return ""
}

// guessFaculty picks the cell that looks like a person's name (letters, spaces,
// dots; mostly uppercase) and isn't a slot/venue/code.
func guessFaculty(cells []string) string {
	best := ""
	for _, t := range cells {
		t = strings.TrimSpace(t)
		if len(t) < 4 || reSlot.MatchString(t) && len(findSlot(t)) == len(t) ||
			reVenue.MatchString(t) || reCourseCode.MatchString(t) || reClassID.MatchString(t) {
			continue
		}
		letters, ok := 0, true
		for _, r := range t {
			switch {
			case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
				letters++
			case r == ' ' || r == '.' || r == '\'':
			default:
				ok = false
			}
		}
		if ok && letters >= 4 && len(t) > len(best) {
			best = t
		}
	}
	return best
}

// extractAlert pulls a human message out of a portal response.
func extractAlert(body string) string {
	if m := reJSMsg.FindStringSubmatch(body); m != nil && (m[1] != "" || m[2] != "") {
		return firstNonEmpty(m[1], m[2])
	}
	if m := reSwalTitle.FindStringSubmatch(body); m != nil {
		return m[1]
	}
	doc := parseHTML(body)
	msg := ""
	walk(doc, func(n *html.Node) bool {
		if msg != "" {
			return false
		}
		if n.Type == html.ElementNode {
			cls := strings.ToLower(attr(n, "class") + " " + attr(n, "id"))
			if strings.Contains(cls, "alert") || strings.Contains(cls, "swal-title") ||
				strings.Contains(cls, "msg") || strings.Contains(cls, "error") {
				if t := nodeText(n); len(t) >= 3 && len(t) < 300 {
					msg = t
					return false
				}
			}
		}
		return true
	})
	return msg
}

// isLabSlot: "L31+L32" (lab grid) vs "A1+TA1" (theory grid).
func isLabSlot(slot string) bool {
	p := splitSlot(slot)
	if len(p) == 0 {
		return false
	}
	_, lab := slotCells(p[0])
	return lab
}

// embeddedLab returns the lab class of an embedded course (ClassIDs[1]).
func embeddedLab(c Course) string {
	if len(c.ClassIDs) > 1 {
		return bareClassID(c.ClassIDs[1])
	}
	return ""
}

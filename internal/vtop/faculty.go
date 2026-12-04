package vtop

import (
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// facultyByRow maps each <tr> of the course page to its faculty, read from
// the column headed "Faculty" (rowspans expanded, so a faculty cell merged
// over several sections still applies to each). Rows of tables without such
// a header are left out; sectionFromRadio then guesses from the row's text.
func facultyByRow(doc *html.Node) map[*html.Node]string {
	out := map[*html.Node]string{}
	walk(doc, func(t *html.Node) bool {
		if t.Type != html.ElementNode || t.Data != "table" {
			return true
		}
		col := -1
		carry := map[int]struct {
			text string
			left int
		}{}
		for _, tr := range ownRows(t) {
			// expand cells into grid columns, honouring rowspans from above
			var cells []string
			x := 0
			next := func() {
				for {
					if c, ok := carry[x]; ok && c.left > 0 {
						cells = append(cells, c.text)
						c.left--
						carry[x] = c
						x++
						continue
					}
					return
				}
			}
			for c := tr.FirstChild; c != nil; c = c.NextSibling {
				if c.Type != html.ElementNode || (c.Data != "td" && c.Data != "th") {
					continue
				}
				next()
				txt := clean(nodeText(c))
				span, _ := strconv.Atoi(attr(c, "colspan"))
				if span < 1 {
					span = 1
				}
				rs, _ := strconv.Atoi(attr(c, "rowspan"))
				for i := 0; i < span; i++ {
					cells = append(cells, txt)
					if rs > 1 {
						carry[x] = struct {
							text string
							left int
						}{txt, rs - 1}
					}
					x++
				}
			}
			next()
			if col < 0 {
				for i, c := range cells {
					if l := strings.ToLower(c); l == "faculty" || strings.HasPrefix(l, "faculty ") || l == "faculty name" {
						col = i
					}
				}
				continue
			}
			if col < len(cells) {
				out[tr] = cells[col]
			}
		}
		return true // nested tables get their own pass
	})
	return out
}

// tableRows lists t's own rows (thead/tbody/tfoot included, nested tables not).
func ownRows(t *html.Node) []*html.Node {
	var rows []*html.Node
	var visit func(n *html.Node)
	visit = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode {
				continue
			}
			switch c.Data {
			case "tr":
				rows = append(rows, c)
			case "thead", "tbody", "tfoot":
				visit(c)
			}
		}
	}
	visit(t)
	return rows
}

// looksLikeName: faculty cells are words ("JOHN DOE", "FACE (APT)",
// "NAME - 12345"), never a number, slot list, venue or clash string.
func looksLikeName(t string) bool {
	t = strings.TrimSpace(t)
	if len(t) < 3 || reVenue.MatchString(t) && len(reVenue.FindString(t)) == len(t) {
		return false
	}
	if s := findSlot(t); s != "" && len(s) >= len(t)-1 {
		return false
	}
	letters := 0
	for _, r := range t {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
			letters++
		case r == '/':
			return false // clash strings: E2/L39/TE2
		}
	}
	return letters >= 3 && float64(letters) >= 0.5*float64(len(strings.ReplaceAll(t, " ", "")))
}

type plainRow struct{ slot, venue, faculty, avail string }

// radiolessRows finds section rows the portal lists without a radio (a full
// section can come without one): rows of a table headed "Slot" whose first
// cell is just a slot and that hold no input named in radios.
func radiolessRows(doc *html.Node, facs map[*html.Node]string, radios ...string) []plainRow {
	var out []plainRow
	walk(doc, func(t *html.Node) bool {
		if t.Type != html.ElementNode || t.Data != "table" {
			return true
		}
		rows := ownRows(t)
		headed := false
		for _, tr := range rows {
			for c := tr.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode && (c.Data == "th" || c.Data == "td") && strings.EqualFold(clean(nodeText(c)), "slot") {
					headed = true
				}
			}
		}
		if !headed {
			return true
		}
		for _, tr := range rows {
			hasRadio := false
			walk(tr, func(x *html.Node) bool {
				if x.Type == html.ElementNode && x.Data == "input" {
					for _, r := range radios {
						if attr(x, "name") == r {
							hasRadio = true
						}
					}
				}
				return !hasRadio
			})
			if hasRadio {
				continue
			}
			var cells []string
			for c := tr.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode && c.Data == "td" {
					cells = append(cells, clean(nodeText(c)))
				}
			}
			if len(cells) < 3 {
				continue
			}
			slot := findSlot(cells[0])
			if slot == "" || len(cells[0]) > len(slot)+2 {
				continue
			}
			r := plainRow{slot: slot, venue: reVenue.FindString(strings.Join(cells, " | ")), avail: cells[len(cells)-1]}
			if f, ok := facs[tr]; ok && looksLikeName(f) {
				r.faculty = f
			} else if looksLikeName(cells[2]) {
				r.faculty = cells[2]
			}
			out = append(out, r)
		}
		return true
	})
	return out
}

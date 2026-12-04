package vtop

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// Categories differ between students (Re-registration, Multidisciplinary
// Elective, baskets, ...). The main page lists them as radios
// <input type=radio name=registrationOption value=CODE> with the label next
// to them (viewRegistrationOption() reads the checked one). We read them
// from each student's own main page at login and fall back to the built-in
// table only when the page gave us nothing.

type Category struct{ Code, Label string }

func parseCategories(body string) []Category {
	var out []Category
	seen := map[string]bool{}
	walk(parseHTML(body), func(n *html.Node) bool {
		if n.Type != html.ElementNode || n.Data != "input" || attr(n, "name") != "registrationOption" {
			return true
		}
		code := strings.TrimSpace(attr(n, "value"))
		if code == "" || seen[code] {
			return true
		}
		seen[code] = true
		out = append(out, Category{Code: code, Label: radioLabel(n)})
		return true
	})
	return out
}

// radioLabel finds the visible text belonging to a radio: its <label>, else
// the nearest row/list item/div with text.
func radioLabel(n *html.Node) string {
	if id := attr(n, "id"); id != "" {
		var lbl string
		root := n
		for root.Parent != nil {
			root = root.Parent
		}
		walk(root, func(x *html.Node) bool {
			if lbl == "" && x.Type == html.ElementNode && x.Data == "label" && attr(x, "for") == id {
				lbl = nodeText(x)
			}
			return lbl == ""
		})
		if strings.TrimSpace(lbl) != "" {
			return clean(lbl)
		}
	}
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && (p.Data == "label" || p.Data == "p" || p.Data == "span" || p.Data == "tr" || p.Data == "li" || p.Data == "div" || p.Data == "td") {
			if t := clean(nodeText(p)); t != "" {
				return t
			}
		}
	}
	return ""
}

var reSpaces = regexp.MustCompile(`\s+`)

func clean(s string) string { return strings.TrimSpace(reSpaces.ReplaceAllString(s, " ")) }

func normCat(s string) string {
	if i := strings.Index(s, "("); i > 0 {
		s = s[:i]
	}
	s = strings.ToLower(s)
	s = strings.NewReplacer("-", " ", "–", " ", ",", " ", "&", " and ").Replace(s)
	s = strings.ReplaceAll(s, "specialisation", "specialization")
	return strings.Join(strings.Fields(s), " ")
}

// categoryFor maps a View/Modify category name to a registrationOption code
// using this student's own categories first.
func CategoryFor(name string, cats []Category) string {
	n := normCat(name)
	if n == "" {
		return ""
	}
	for _, c := range cats { // exact label
		if normCat(c.Label) == n {
			return c.Code
		}
	}
	for _, c := range cats { // label contains the name or vice versa
		l := normCat(c.Label)
		if l != "" && (strings.Contains(l, n) || strings.Contains(n, l)) {
			return c.Code
		}
	}
	if code := categoryCode(name); code != "" { // built-in table
		return code
	}
	for _, c := range cats { // a code typed as the name ("DC")
		if strings.EqualFold(c.Code, strings.TrimSpace(name)) {
			return c.Code
		}
	}
	return ""
}

// Categories returns the student's categories from the main page.
func (c *Client) Categories() []Category { return parseCategories(c.mainHTML) }

func (c *Client) scanOrder() []string {
	cats := c.Categories()
	if len(cats) == 0 {
		return categoryScanOrder
	}
	order := make([]string, 0, len(cats))
	for _, x := range cats {
		order = append(order, x.Code)
	}
	return order
}

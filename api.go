package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

const baseURL = "https://vtopregcc.vit.ac.in/AddDrop"

type Client struct {
	http    *http.Client
	debug   bool
	baseURL string
}

func newClient(debug bool) *Client {
	jar, _ := cookiejar.New(nil)
	c := &Client{
		debug:   debug,
		baseURL: baseURL,
	}
	c.http = &http.Client{
		Jar: jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 10 {
				return fmt.Errorf("too many redirects")
			}
			return nil
		},
	}
	if debug {
		c.http.Transport = &loggingTransport{rt: http.DefaultTransport}
	}
	return c
}

type loggingTransport struct {
	rt http.RoundTripper
}

func (t *loggingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	log.Printf("→ %s %s", req.Method, req.URL)
	resp, err := t.rt.RoundTrip(req)
	if err != nil {
		log.Printf("← ERROR: %v", err)
		return resp, err
	}
	log.Printf("← %d %s", resp.StatusCode, resp.Status)
	return resp, err
}

func newDebugLogger() *os.File {
	f, err := os.OpenFile("vtop-debug.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil
	}
	log.SetOutput(f)
	log.SetFlags(log.Ltime | log.Lmicroseconds)
	return f
}

// getLoginPage fetches the login page and returns the captcha image src (base64 data URL) and CSRF if any
func (c *Client) getLoginPage() (captchaSrc string, csrf string, err error) {
	resp, err := c.http.Get(c.baseURL + "/")
	if err != nil {
		return "", "", fmt.Errorf("get login page: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", "", err
	}
	captchaSrc = extractImgSrc(string(body), "captcha_id")
	csrf = extractCSRF(string(body))
	return captchaSrc, csrf, nil
}

// refreshCaptcha POSTs to viewStudentLogin1 and returns a new captcha src
func (c *Client) refreshCaptcha(csrf string) (string, error) {
	data := url.Values{}
	if csrf != "" {
		// Spring Security CSRF - name is usually "_csrf"
		data.Set("_csrf", csrf)
	}
	resp, err := c.http.PostForm(c.baseURL+"/viewStudentLogin1", data)
	if err != nil {
		return "", fmt.Errorf("refresh captcha: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	src := extractImgSrc(string(body), "captcha_id")
	if src == "" {
		// Try extracting from first img tag
		src = extractFirstImgSrc(string(body))
	}
	return src, nil
}

// login submits the login form; returns nil on success
func (c *Client) login(username, password, captcha string) error {
	// First get a fresh page to have proper cookies
	_, csrf, err := c.getLoginPage()
	if err != nil {
		return err
	}

	data := url.Values{
		"username":      {username},
		"password":      {password},
		"captchaString": {strings.ToUpper(captcha)},
	}
	if csrf != "" {
		data.Set("_csrf", csrf)
	}

	resp, err := c.http.PostForm(c.baseURL+"/", data)
	if err != nil {
		return fmt.Errorf("login post: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}

	bodyStr := string(body)
	// Check for login failure indicators
	if strings.Contains(bodyStr, "captcha_id") || strings.Contains(bodyStr, "studLogin") {
		// Still on login page - extract any error message
		msg := extractErrorMsg(bodyStr)
		if msg != "" {
			return fmt.Errorf("login failed: %s", msg)
		}
		return fmt.Errorf("login failed: wrong captcha or credentials")
	}
	return nil
}

// getPostFragment POSTs to a URL and returns the HTML response body
func (c *Client) getPostFragment(endpoint string, extraData url.Values) (string, error) {
	if extraData == nil {
		extraData = url.Values{}
	}
	resp, err := c.http.PostForm(c.baseURL+"/"+endpoint, extraData)
	if err != nil {
		return "", fmt.Errorf("%s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

// getRegisteredCourses fetches the student's registered course list
func (c *Client) getRegisteredCourses() ([]Course, error) {
	// Try known endpoints in order
	endpoints := []string{
		"viewStudentTT",
		"viewRegisteredCourses",
		"viewStudentCourseRegistration",
		"viewCourseRegistration",
	}
	for _, ep := range endpoints {
		body, err := c.getPostFragment(ep, nil)
		if err != nil {
			continue
		}
		if !strings.Contains(body, "studLogin") && len(body) > 500 {
			courses := parseCourseTable(body)
			if len(courses) > 0 {
				return courses, nil
			}
		}
	}
	return nil, fmt.Errorf("could not fetch course list (may need to navigate manually)")
}

// getAvailableCourses fetches courses available for a slot
func (c *Client) getAvailableCourses(slotName string) ([]Course, error) {
	// Try modification/view endpoint
	data := url.Values{"slotName": {slotName}}
	endpoints := []string{
		"viewModifyCourse",
		"viewCourseAvailability",
		"viewAvailableCourses",
		"viewRegistrationSlot",
	}
	for _, ep := range endpoints {
		body, err := c.getPostFragment(ep, data)
		if err != nil {
			continue
		}
		if !strings.Contains(body, "studLogin") && len(body) > 100 {
			return parseCourseTable(body), nil
		}
	}
	return nil, fmt.Errorf("course availability fetch failed for slot %s", slotName)
}

// dropCourse drops a course by its course code
func (c *Client) dropCourse(courseCode, slotName string) error {
	data := url.Values{
		"courseCode": {courseCode},
		"slotName":   {slotName},
	}
	body, err := c.getPostFragment("doDropCourse", data)
	if err != nil {
		return err
	}
	if strings.Contains(strings.ToLower(body), "success") {
		return nil
	}
	if strings.Contains(strings.ToLower(body), "error") || strings.Contains(strings.ToLower(body), "fail") {
		return fmt.Errorf("drop failed: %s", extractErrorMsg(body))
	}
	return nil
}

// addCourse registers a course
func (c *Client) addCourse(courseCode, slotName string) error {
	data := url.Values{
		"courseCode": {courseCode},
		"slotName":   {slotName},
	}
	body, err := c.getPostFragment("doAddCourse", data)
	if err != nil {
		return err
	}
	if strings.Contains(strings.ToLower(body), "success") {
		return nil
	}
	msg := extractErrorMsg(body)
	if msg != "" {
		return fmt.Errorf("add failed: %s", msg)
	}
	return nil
}

// --- HTML parsing helpers ---

func extractImgSrc(htmlStr, id string) string {
	re := regexp.MustCompile(`(?i)<img[^>]+id=["']` + regexp.QuoteMeta(id) + `["'][^>]+src=["']([^"']+)["']`)
	m := re.FindStringSubmatch(htmlStr)
	if len(m) > 1 {
		return m[1]
	}
	// Also try src before id
	re2 := regexp.MustCompile(`(?i)<img[^>]+src=["']([^"']+)["'][^>]+id=["']` + regexp.QuoteMeta(id) + `["']`)
	m2 := re2.FindStringSubmatch(htmlStr)
	if len(m2) > 1 {
		return m2[1]
	}
	return ""
}

func extractFirstImgSrc(htmlStr string) string {
	re := regexp.MustCompile(`(?i)<img[^>]+src=["'](data:image[^"']+)["']`)
	m := re.FindStringSubmatch(htmlStr)
	if len(m) > 1 {
		return m[1]
	}
	return ""
}

func extractCSRF(htmlStr string) string {
	re := regexp.MustCompile(`(?i)<input[^>]+name=["']_csrf["'][^>]+value=["']([^"']+)["']`)
	m := re.FindStringSubmatch(htmlStr)
	if len(m) > 1 {
		return m[1]
	}
	return ""
}

func extractErrorMsg(htmlStr string) string {
	re := regexp.MustCompile(`(?i)<[^>]*(?:class|id)=["'][^"']*(?:error|alert|msg)[^"']*["'][^>]*>([^<]{5,200})`)
	m := re.FindStringSubmatch(htmlStr)
	if len(m) > 1 {
		return strings.TrimSpace(m[1])
	}
	// Try swal alert title
	re2 := regexp.MustCompile(`swal\(\s*\{[^}]*title\s*:\s*["']([^"']+)["']`)
	m2 := re2.FindStringSubmatch(htmlStr)
	if len(m2) > 1 {
		return m2[1]
	}
	return ""
}

// parseCourseTable parses an HTML table into a list of courses
func parseCourseTable(htmlStr string) []Course {
	doc, err := html.Parse(strings.NewReader(htmlStr))
	if err != nil {
		return nil
	}
	var courses []Course
	var rows [][]string

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "tr" {
			var cells []string
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode && (c.Data == "td" || c.Data == "th") {
					cells = append(cells, nodeText(c))
				}
			}
			if len(cells) >= 4 {
				rows = append(rows, cells)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	// Try to identify header row and parse accordingly
	for i, row := range rows {
		if i == 0 {
			continue // skip header
		}
		if len(row) >= 4 {
			course := rowToCourse(row)
			if course.CourseCode != "" {
				courses = append(courses, course)
			}
		}
	}
	return courses
}

func rowToCourse(cells []string) Course {
	// VTOP course tables typically have columns like:
	// S.No | Course Code | Course Title | Slot | Venue | Faculty | Type
	// or variations
	c := Course{}
	for i, cell := range cells {
		cell = strings.TrimSpace(cell)
		switch i {
		case 1:
			if looksLikeCourseCode(cell) {
				c.CourseCode = cell
			}
		case 2:
			if c.CourseCode != "" {
				c.CourseTitle = cell
			}
		case 3:
			c.SlotName = cell
		case 4:
			c.Venue = cell
		case 5:
			c.Faculty = cell
		case 6:
			c.CourseType = cell
		}
	}
	return c
}

func looksLikeCourseCode(s string) bool {
	return len(s) >= 5 && len(s) <= 15 && regexp.MustCompile(`^[A-Z]{2,5}\d{3}[A-Z]?$`).MatchString(s)
}

func nodeText(n *html.Node) string {
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			sb.WriteString(node.Data)
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.TrimSpace(sb.String())
}

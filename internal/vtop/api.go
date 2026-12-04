package vtop

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/thatDelta/hayha-ffcs/internal/captcha"
)

var (
	ErrSessionExpired = errors.New("session expired")
	ErrBadCredentials = errors.New("login rejected: check username/password")
	ErrBadCaptcha     = errors.New("captcha rejected")
)

// Client talks to the portal. All requests on one session are serialised:
// Tomcat serialises requests per session anyway, and parallel requests only
// cause head-of-line blocking (and look like abuse).
type Client struct {
	hc *http.Client
	ep Endpoints

	mu       sync.Mutex // one in-flight request per session
	authMu   sync.Mutex // one login at a time
	lastReq  time.Time
	pollMu   sync.Mutex // spaces sniper poll reads (pace.go)
	lastPoll time.Time
	loggedIn bool

	user, pass  string
	autoRelogin bool
	captchaSrc  string // captcha currently bound to this session
	landingHTML string // page served right after login
	mainHTML    string // main registration page (after registrationStart)

	logf func(format string, args ...any)

	FormCache string // dir for cached course pages ("" = off); see formcache.go

	// Gate lets several snipers share one session: single reads take it
	// shared, multi-step actions (register, swap, reset) take it exclusive so
	// no poll lands between e.g. the Delete page and its confirm.
	Gate sync.RWMutex

	// category navigation (navcat.go)
	navMu   sync.Mutex
	curCat  string
	curPage string // course whose page the portal has open (for viewCorrespondingCourse)
	catOf   map[string]string
	routeOK map[string]string // courseId -> category its page was loaded in this session
}

func NewClient(ep Endpoints, logf func(string, ...any)) *Client {
	jar, _ := cookiejar.New(nil)
	if logf == nil {
		logf = func(string, ...any) {}
	}
	c := &Client{ep: ep, logf: logf, autoRelogin: true}
	c.hc = &http.Client{
		Jar:       jar,
		Transport: newTransport(),
		Timeout:   25 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 10 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
	return c
}

func (c *Client) url(endpoint string) string {
	if strings.HasPrefix(endpoint, "http") {
		return endpoint
	}
	return strings.TrimRight(c.ep.Base, "/") + "/" + strings.TrimLeft(endpoint, "/")
}

// multipartKey marks a form that must be sent as multipart/form-data, the way
// the portal's FormData-based calls (modifySlots, doBackGroundProcess) are.
const multipartKey = "\x00multipart"

func encodeBody(form url.Values) (io.Reader, string) {
	if form == nil {
		return nil, ""
	}
	if _, ok := form[multipartKey]; ok {
		var b bytes.Buffer
		w := multipart.NewWriter(&b)
		for k, vs := range form {
			if k == multipartKey {
				continue
			}
			for _, v := range vs {
				_ = w.WriteField(k, v)
			}
		}
		_ = w.Close()
		return &b, w.FormDataContentType()
	}
	return strings.NewReader(form.Encode()), "application/x-www-form-urlencoded; charset=UTF-8"
}

// raw performs one request, holding the session lock.
func (c *Client) raw(method, endpoint string, form url.Values) (string, int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	body, ctype := encodeBody(form)
	req, err := http.NewRequest(method, c.url(endpoint), body)
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64; rv:130.0) Gecko/20100101 Firefox/130.0")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if method == http.MethodPost && endpoint != "" && endpoint != "/" {
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
	}
	t0 := time.Now()
	resp, err := c.hc.Do(req)
	if err != nil {
		c.logf("%s %s -> ERR %v", method, endpoint, err)
		return "", 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	c.lastReq = time.Now()
	c.logf("%s %s %s -> %d %dB %s", method, endpoint, redactForm(form), resp.StatusCode, len(b), time.Since(t0).Round(time.Millisecond))
	return string(b), resp.StatusCode, err
}

func redactForm(f url.Values) string {
	if f == nil {
		return ""
	}
	g := url.Values{}
	for k, v := range f {
		if k == multipartKey {
			continue
		}
		if strings.EqualFold(k, "password") || strings.EqualFold(k, "mailOTP") {
			g[k] = []string{"***"}
		} else {
			g[k] = v
		}
	}
	return "[" + g.Encode() + "]"
}

// isLoginPage detects the portal bouncing us back to login (session expired).
func isLoginPage(body string) bool {
	return strings.Contains(body, `id="studLogin"`) ||
		strings.Contains(body, `name="studLogin"`) ||
		strings.Contains(body, "SessionTimedOut") ||
		strings.Contains(body, `id="sessionExpireCheckForm"`) && strings.Contains(body, `id="captcha_id"`)
}

// Post sends an authenticated POST. If the session has expired and
// credentials are known, it re-logs-in (auto captcha) and retries once.
func (c *Client) Post(endpoint string, form url.Values) (string, error) {
	if form == nil {
		form = url.Values{}
	}
	if len(form) == 0 {
		form.Set("null", "null") // what the portal's own JS sends
	}
	body, status, err := c.raw(http.MethodPost, endpoint, form)
	if err != nil {
		return "", err
	}
	if isTimeoutStub(body) {
		if c.sessionAlive() {
			return body, errOutOfOrder
		}
		body = `id="studLogin"` // really expired: fall through to the re-login
	}
	if isLoginPage(body) {
		c.loggedIn = false
		if !c.autoRelogin || c.user == "" || c.pass == "" {
			return "", ErrSessionExpired
		}
		c.logf("session expired on %s; re-logging in", endpoint)
		if err := c.AutoLogin(c.user, c.pass, 6); err != nil {
			return "", fmt.Errorf("%w (re-login failed: %v)", ErrSessionExpired, err)
		}
		body, status, err = c.raw(http.MethodPost, endpoint, form)
		if err != nil {
			return "", err
		}
		if isLoginPage(body) {
			return "", ErrSessionExpired
		}
	}
	if status >= 400 {
		return body, fmt.Errorf("%s: HTTP %d", endpoint, status)
	}
	return body, nil
}

// ---------- login ----------

var (
	reCaptchaImg = regexp.MustCompile(`(?is)<img[^>]*id=["']captcha_id["'][^>]*>`)
	reDataURL    = regexp.MustCompile(`data:image/[a-z]+;base64,[A-Za-z0-9+/=]+`)
	reJSMsg      = regexp.MustCompile(`var\s+msg\s*=\s*(?:"([^"]*)"|'([^']*)')`)
)

func extractCaptcha(body string) string {
	if tag := reCaptchaImg.FindString(body); tag != "" {
		if d := reDataURL.FindString(tag); d != "" {
			return d
		}
	}
	return reDataURL.FindString(body)
}

// LoadLoginPage starts a fresh session (new cookie jar) and returns its captcha.
func (c *Client) LoadLoginPage() (string, error) {
	jar, _ := cookiejar.New(nil)
	c.hc.Jar = jar
	c.loggedIn = false
	body, status, err := c.raw(http.MethodGet, "/", nil)
	if err != nil {
		return "", fmt.Errorf("load login page: %w", err)
	}
	if status != 200 {
		return "", fmt.Errorf("load login page: HTTP %d", status)
	}
	src := extractCaptcha(body)
	if src == "" {
		return "", errors.New("no captcha on login page (portal closed or layout changed)")
	}
	c.captchaSrc = src
	return src, nil
}

// RefreshCaptcha gets a new captcha on the SAME session (what the ↻ button does).
func (c *Client) RefreshCaptcha() (string, error) {
	body, _, err := c.raw(http.MethodPost, c.ep.CaptchaRefresh, url.Values{"null": {"null"}})
	if err != nil {
		return "", err
	}
	src := extractCaptcha(body)
	if src == "" {
		// fragment didn't include it; fall back to a whole new session
		return c.LoadLoginPage()
	}
	c.captchaSrc = src
	return src, nil
}

func (c *Client) CaptchaSrc() string { return c.captchaSrc }

// Login submits credentials with the captcha currently shown for this session.
// (It must NOT reload the page first: that would mint a new captcha and make
// the one the user typed wrong.)
func (c *Client) Login(user, pass, captcha string) error {
	c.authMu.Lock()
	defer c.authMu.Unlock()
	if c.captchaSrc == "" {
		return errors.New("no captcha loaded")
	}
	form := url.Values{
		"username":      {strings.ToUpper(strings.TrimSpace(user))},
		"password":      {pass},
		"captchaString": {strings.ToUpper(strings.TrimSpace(captcha))},
	}
	body, _, err := c.raw(http.MethodPost, "/", form)
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	if strings.Contains(body, `id="studLogin"`) || strings.Contains(body, `id="captcha_id"`) {
		// still on login page: capture the new captcha for the next try
		c.captchaSrc = extractCaptcha(body)
		msg := loginMessage(body)
		low := strings.ToLower(msg)
		switch {
		case strings.Contains(low, "captcha"):
			return fmt.Errorf("%w: %s", ErrBadCaptcha, msg)
		case isCredentialMsg(low):
			return fmt.Errorf("%w (%s)", ErrBadCredentials, msg)
		case msg != "":
			return errors.New("login failed: " + msg)
		default:
			return errors.New("login failed (no message from portal)")
		}
	}
	c.loggedIn = true
	c.user, c.pass = user, pass
	c.landingHTML = body
	c.logf("logged in as %s", strings.ToUpper(user))
	if err := c.enterRegistration(); err != nil {
		c.logf("enter registration: %v", err)
		return err
	}
	return nil
}

// enterRegistration replays what the browser does after login: the
// instructions page fires doBackGroundProcess, then "Start Registration"
// posts registrationStart, which lands on the main page (mainPageForm).
// Both are plain navigation; neither changes registrations.
func (c *Client) enterRegistration() error {
	if c.ep.BackgroundProcess != "" && strings.Contains(c.landingHTML, c.ep.BackgroundProcess) {
		if _, _, err := c.raw(http.MethodPost, c.ep.BackgroundProcess, url.Values{multipartKey: nil, "": {""}}); err != nil {
			return err
		}
	}
	if c.ep.StartRegistration == "" || !strings.Contains(c.landingHTML, c.ep.StartRegistration) {
		return nil // portal went straight to the main page
	}
	body, status, err := c.raw(http.MethodPost, c.ep.StartRegistration, url.Values{"": {""}})
	if err != nil {
		return err
	}
	if status >= 400 || isLoginPage(body) {
		return fmt.Errorf("%s: HTTP %d", c.ep.StartRegistration, status)
	}
	c.mainHTML = body
	// registrationStart often lands on the "Progress Info" captcha page, not
	// the category list. The portal's Home button (viewRegOption) loads the
	// list with viewRegistrationOption; read-only navigation.
	if len(parseCategories(body)) == 0 {
		if b, st, err := c.raw(http.MethodPost, "viewRegistrationOption", url.Values{multipartKey: nil, "": {""}}); err == nil && st < 400 && !isLoginPage(b) && len(parseCategories(b)) > 0 {
			c.mainHTML = b
		} else {
			c.logf("category list not found after login; using the built-in list")
		}
	}
	return nil
}

// loginMessage reads the server's message from `var msg = "...";`. The login
// page also contains client-side validation popups ("Enter Username"), so we
// must NOT fall back to scraping swal() titles here.
func loginMessage(body string) string {
	if m := reJSMsg.FindStringSubmatch(body); m != nil {
		return FirstNonEmpty(m[1], m[2])
	}
	return ""
}

func isCredentialMsg(low string) bool {
	for _, w := range []string{"password", "username", "user name", "credential", "locked", "not registered", "invalid user"} {
		if strings.Contains(low, w) {
			return true
		}
	}
	return false
}

// AutoLogin logs in with the built-in captcha solver. It refreshes low-
// confidence captchas instead of submitting them, and stops immediately on a
// credentials error so it can never lock the account by retrying.
func (c *Client) AutoLogin(user, pass string, maxSubmits int) error {
	if _, err := c.LoadLoginPage(); err != nil {
		return err
	}
	submits, refreshes := 0, 0
	for submits < maxSubmits {
		res, err := captcha.Solve(c.captchaSrc)
		if err != nil || res.Confidence < captcha.SubmitThreshold {
			refreshes++
			if refreshes > 25 {
				return errors.New("captcha solver: no confident read after 25 captchas")
			}
			if _, err := c.RefreshCaptcha(); err != nil {
				return err
			}
			continue
		}
		submits++
		err = c.Login(user, pass, res.Text)
		if err == nil {
			return nil
		}
		if errors.Is(err, ErrBadCredentials) {
			return err
		}
		c.logf("auto-login attempt %d: %v", submits, err)
		if c.captchaSrc == "" {
			if _, err := c.LoadLoginPage(); err != nil {
				return err
			}
		}
	}
	return fmt.Errorf("auto-login: gave up after %d captcha attempts", maxSubmits)
}

func (c *Client) LoggedIn() bool { return c.loggedIn }

func (c *Client) Logout() {
	jar, _ := cookiejar.New(nil)
	c.hc.Jar = jar
	c.loggedIn = false
	c.user, c.pass = "", ""
}

// KeepAlive pings the registered-courses view whenever the session has been
// idle for interval, so Tomcat's short idle timeout doesn't kill it mid-snipe.
func (c *Client) KeepAlive(interval time.Duration, stop <-chan struct{}) {
	t := time.NewTicker(interval / 2)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if c.loggedIn && time.Since(c.lastReq) >= interval {
				c.Gate.RLock()
				_, _ = c.Post(c.ep.Registered, mainForm())
				c.Gate.RUnlock()
			}
		}
	}
}

// ---------- registration API (verified on live AddDrop) ----------

// mainForm is the browser's FormData(document.getElementById("mainPageForm")):
// a single hidden input with empty name and value, sent multipart.
func mainForm() url.Values { return url.Values{multipartKey: nil, "": {""}} }

// RegisteredCourses reads "View / Modify" (modifySlots), which carries each
// course's courseId (Delete button) and classId/courseId/type (Modify button).
func (c *Client) RegisteredCourses() ([]Course, string, error) {
	body, err := c.Post(c.ep.Registered, mainForm())
	if err != nil {
		return nil, body, err
	}
	courses := parseRegistered(body)
	if len(courses) == 0 {
		return nil, body, errors.New("no courses parsed from View/Modify page")
	}
	return courses, body, nil
}

var ErrSectionsHidden = errors.New("portal hides sections for a course you already hold")

// CoursePage loads a course's registration page (what "Proceed" does).
func (c *Client) CoursePage(courseID string) (*CoursePage, error) {
	c.navMu.Lock()
	defer c.navMu.Unlock()
	return c.coursePageLocked(courseID)
}

// coursePageLocked loads a course page; callers hold navMu.
func (c *Client) coursePageLocked(courseID string) (*CoursePage, error) {
	if cat := c.catOf[courseID]; cat != "" && cat != c.curCat {
		_, _ = c.listCategory(cat, 1) // re-select the category that lists it
	}
	c.curPage = ""
	body, err := c.Post(c.ep.Sections, url.Values{
		"courseId":   {courseID},
		"page":       {"1"},
		"searchType": {"0"},
		"searchVal":  {"NONE"},
		"null":       {"null"},
	})
	if err != nil {
		return nil, err
	}
	p := parseCoursePage(body)
	if !p.hasClasses() {
		if p.AlreadyRegistered() {
			c.markRoute(courseID)
			return p, ErrSectionsHidden
		}
		if p.Info != "" {
			return p, errors.New(p.Info)
		}
		return p, errors.New("no sections on course page (wrong courseId?)")
	}
	c.curPage = courseID
	c.markRoute(courseID)
	c.saveForm(courseID, p)
	return p, nil
}

type RegisterResult struct {
	OK      bool
	Already bool // portal says it's already registered (harmless on re-add)
	Msg     string
	Took    time.Duration
}

// RegisterForm posts a form built by CoursePage.RegisterForm.
func (c *Client) RegisterForm(endpoint string, form url.Values) (RegisterResult, error) {
	if endpoint == "" {
		endpoint = c.ep.Register
	}
	t0 := time.Now()
	body, err := c.Post(endpoint, form)
	res := RegisterResult{Took: time.Since(t0)}
	if err != nil {
		return res, err
	}
	res.OK, res.Already, res.Msg = classifyRegister(body)
	return res, nil
}

func classifyRegister(body string) (ok, already bool, msg string) {
	// Prefer the page's own message: bodies embed generic swal scripts, so
	// scanning the whole body can match text that isn't the result.
	msg = FirstNonEmpty(infoMessage(body), extractAlert(body))
	low := strings.ToLower(msg)
	if msg == "" {
		low = strings.ToLower(body)
	}
	switch {
	case strings.Contains(low, "successfully registered"), strings.Contains(low, "registered successfully"):
		return true, false, FirstNonEmpty(msg, "Successfully Registered")
	case strings.Contains(low, "already registered"):
		return true, true, FirstNonEmpty(msg, "already registered")
	}
	return false, false, FirstNonEmpty(msg, "rejected (no message)")
}

func infoMessage(body string) string {
	if m := reInfoMsg.FindStringSubmatch(body); m != nil {
		return m[1]
	}
	return ""
}

// DropConfirm performs the drop. The exact AddDrop delete flow (whether the
// first Delete click already deletes, and whether mailOTP is checked) is NOT
// yet confirmed; the endpoint is configurable and every caller verifies the
// result against the registered list instead of trusting this response.
func (c *Client) DropConfirm(courseID, otp string) (ok bool, msg string, err error) {
	form := url.Values{"courseId": {courseID}, "null": {"null"}}
	if strings.TrimSpace(otp) != "" {
		form.Set("mailOTP", strings.TrimSpace(otp))
	}
	body, err := c.Post(c.ep.DropConfirm, form)
	if err != nil {
		return false, "", err
	}
	// Classify on the page's infoMessage only: every response embeds swal
	// scripts with type:'success', so scanning the whole body lies.
	// Live: "Selected course successfully deleted." / "Not a valid course to
	// delete." (the latter when anything else was requested between the
	// Delete page and this confirm).
	msg = FirstNonEmpty(infoMessage(body), extractAlert(body))
	low := strings.ToLower(msg)
	if strings.Contains(low, "deleted") && !strings.Contains(low, "not") {
		return true, msg, nil
	}
	return false, FirstNonEmpty(msg, "unrecognised response"), nil
}

func FirstNonEmpty(s ...string) string {
	for _, v := range s {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// ---------- debug log ----------

func newDebugLogger(path string) (*log.Logger, *os.File) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return nil, nil
	}
	return log.New(f, "", log.Ltime|log.Lmicroseconds), f
}

func (c *Client) Shared(f func())    { c.Gate.RLock(); defer c.Gate.RUnlock(); f() }
func (c *Client) exclusive(f func()) { c.Gate.Lock(); defer c.Gate.Unlock(); f() }

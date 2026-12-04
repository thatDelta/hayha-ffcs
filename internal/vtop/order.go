package vtop

import (
	"errors"
	"net/http"
	"strings"
)

// The portal keeps per-session state about which course page is open.
// viewCorrespondingCourse (the theory radio's click) is only valid right
// after that course's page (processCourseRegistration) was loaded; sent for
// another course, or for a course you hold, it answers with a small
// "SessionTimedOut" redirect page WITHOUT ending the session (verified live
// 2026-12-03). Treating that as a logout made the tool re-login (captcha,
// 1-3 s) in the middle of resets.

var errOutOfOrder = errors.New("portal refused the request (out of sequence) — session is still valid")

// isTimeoutStub: the tiny redirect page (flag1 → SessionTimedOut).
func isTimeoutStub(body string) bool {
	return len(body) < 2500 && strings.Contains(body, "SessionTimedOut") && strings.Contains(body, "flag1") &&
		!strings.Contains(body, `studLogin`) && !strings.Contains(body, `id="captcha_id"`)
}

// sessionAlive asks for View/Modify to tell a refused request from a real
// expiry.
func (c *Client) sessionAlive() bool {
	b, st, err := c.raw(http.MethodPost, c.ep.Registered, mainForm())
	return err == nil && st < 400 && !isLoginPage(b) && !isTimeoutStub(b)
}

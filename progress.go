package main

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// After "Start Registration" VTOP may show a Progress Info page with a
// second captcha (form conditionProgress → checkRegistration). The browser
// only reaches the category list after passing it, and for some accounts
// the registration requests are refused until it's passed. The tool's solver
// reads it like the login captcha; viewProgressInfo serves a fresh one.

const progressField = "captchaStringProgInfo"

func isProgressGate(body string) bool { return strings.Contains(body, progressField) }

func (c *Client) passProgressGate(body string) (string, error) {
	submits := 0
	for fetches := 0; isProgressGate(body) && fetches < 25 && submits < 6; fetches++ {
		src := reDataURL.FindString(reCaptchaImg.FindString(body))
		res, err := CaptchaResult{}, errors.New("no captcha image")
		if src != "" {
			res, err = solveCaptchaImage(src)
		}
		if err != nil || res.Confidence < captchaSubmitThreshold {
			// not sure of this one: get a new captcha (costs no attempt)
			b, st, ferr := c.raw(http.MethodPost, "viewProgressInfo", url.Values{"null": {"null"}})
			if ferr != nil {
				return body, ferr
			}
			if st >= 400 || isLoginPage(b) || !strings.Contains(b, "captcha_id") {
				return body, errors.New("progress captcha: couldn't load a new one")
			}
			body = b + `<input name="` + progressField + `">` // fragment of #test
			continue
		}
		submits++
		b, st, err := c.raw(http.MethodPost, "checkRegistration", url.Values{progressField: {res.Text}, "": {""}})
		if err != nil {
			return body, err
		}
		if st >= 400 || isLoginPage(b) {
			return body, errors.New("progress captcha: portal returned to the login page")
		}
		c.logf("progress captcha %s → %s", res.Text, map[bool]string{true: "retry", false: "passed"}[isProgressGate(b)])
		body = b
	}
	if isProgressGate(body) {
		return body, errors.New("progress captcha not accepted after 6 tries")
	}
	return body, nil
}

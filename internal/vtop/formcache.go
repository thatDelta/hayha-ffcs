package vtop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Register-form cache.
//
// The portal hides a course's page while you hold it, so a reset normally has
// to drop → load the course page → register (two round trips while the seat
// is free). Every course page the tool sees is cached here. A reset can then
// send the register request straight after the drop (one round trip). The
// cached copy only supplies the page's hidden fields; the class registered is
// always the one from your View/Modify snapshot. If the portal rejects the
// cached request, the reset falls back to reloading the course page.

type cachedForm struct {
	Saved time.Time   `json:"saved"`
	Page  *CoursePage `json:"page"`
}

func defaultFormCacheDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".vtop-sniper", "forms")
}

var reSafeName = regexp.MustCompile(`[^A-Za-z0-9_.-]`)

func (c *Client) formPath(courseID string) string {
	if c.FormCache == "" || courseID == "" {
		return ""
	}
	return filepath.Join(c.FormCache, reSafeName.ReplaceAllString(courseID, "_")+".json")
}

func (c *Client) saveForm(courseID string, p *CoursePage) {
	path := c.formPath(courseID)
	if path == "" || p == nil || p.RegisterURL == "" || len(p.Theory) == 0 {
		return
	}
	if err := os.MkdirAll(c.FormCache, 0700); err != nil {
		return
	}
	b, err := json.Marshal(cachedForm{Saved: time.Now(), Page: p})
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, b, 0600) == nil {
		_ = os.Rename(tmp, path)
	}
}

// loadForm returns the cached course page for courseID, if any.
func (c *Client) loadForm(courseID string) (*CoursePage, time.Time, bool) {
	path := c.formPath(courseID)
	if path == "" {
		return nil, time.Time{}, false
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, time.Time{}, false
	}
	var f cachedForm
	if json.Unmarshal(b, &f) != nil || f.Page == nil || f.Page.RegisterURL == "" {
		return nil, time.Time{}, false
	}
	if f.Page.Hidden == nil {
		f.Page.Hidden = map[string]string{}
	}
	return f.Page, f.Saved, true
}

// cachedSection picks classID from a cached page. If the class isn't listed
// (the page was cached while it was full), a bare radio value is rebuilt in
// the portal's "GEN/<classId>" form.
func cachedSection(p *CoursePage, classID string) Section {
	if s := p.FindClass(classID); s != nil {
		return *s
	}
	return Section{ClassID: "GEN/" + BareClassID(classID)}
}

func cachedLab(p *CoursePage, classID string) Section {
	for i := range p.Labs {
		if BareClassID(p.Labs[i].ClassID) == BareClassID(classID) {
			return p.Labs[i]
		}
	}
	return Section{ClassID: "GEN/" + BareClassID(classID)}
}

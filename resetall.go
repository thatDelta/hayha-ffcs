package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// --reset-all: headless end-to-end run of the attendance reset over every
// registered course (or --only CODES). One course at a time: drop → re-add
// the exact class (theory+lab together) → verify, then the next. It never
// drops everything at once, and it stops at the first course that doesn't
// come back cleanly. You log in yourself (password prompt, or VTOP_PASS /
// saved login); it asks you to type RESET before anything is dropped.

func cliLogin(c *Client, cfg Config) error {
	user, pass := cfg.Username, cfg.Password
	if user == "" {
		user = prompt("VTOP nick name: ", false)
	}
	if pass == "" {
		pass = prompt("password: ", true)
	}
	fmt.Fprintln(os.Stderr, "logging in (auto captcha)…")
	t0 := time.Now()
	if err := c.AutoLogin(user, pass, 4); err != nil {
		fmt.Fprintln(os.Stderr, "auto-login failed:", err)
		src, err := c.LoadLoginPage()
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, captchaPreview(src))
		if err := c.Login(user, pass, prompt("captcha: ", false)); err != nil {
			return err
		}
	}
	fmt.Fprintf(os.Stderr, "logged in (%s)\n", time.Since(t0).Round(time.Millisecond))
	return nil
}

// resetTargets picks one entry per drop: a theory+lab pair is reset through
// its theory (deleting the theory deletes the lab too).
func resetTargets(courses []Course, only map[string]bool) []Course {
	var out []Course
	for _, c := range courses {
		if strings.HasSuffix(c.CourseCode, "P") && coreqPartner(c.CourseCode, courses) != nil {
			continue // handled with its theory
		}
		if len(only) > 0 && !only[c.CourseCode] {
			if p := coreqPartner(c.CourseCode, courses); p == nil || !only[p.CourseCode] {
				continue
			}
		}
		out = append(out, c)
	}
	return out
}

func runResetAll(c *Client, cfg Config, onlyList string, dry bool) int {
	only := map[string]bool{}
	for _, s := range strings.Split(onlyList, ",") {
		if s = strings.ToUpper(strings.TrimSpace(s)); s != "" {
			only[s] = true
		}
	}
	if err := cliLogin(c, cfg); err != nil {
		fmt.Fprintln(os.Stderr, "login failed:", err)
		return 1
	}
	courses, _, err := c.RegisteredCourses()
	if err != nil || len(courses) == 0 {
		fmt.Fprintln(os.Stderr, "couldn't read View/Modify:", err)
		return 1
	}
	targets := resetTargets(courses, only)
	fmt.Fprintf(os.Stderr, "\n%d registered courses; plan (one at a time, stops at the first problem):\n", len(courses))
	for i, t := range targets {
		lab := ""
		if p := coreqPartner(t.CourseCode, courses); p != nil {
			lab = fmt.Sprintf("  + %s %s %s", p.CourseCode, strings.Join(p.ClassIDs, ","), p.Slot)
		}
		fmt.Fprintf(os.Stderr, "  %2d. %-9s %s %-8s %-25s [%s]%s\n", i+1, t.CourseCode, strings.Join(t.ClassIDs, ","), t.Slot, t.Faculty, categoryFor(t.CourseCat, c.Categories()), lab)
	}
	if len(targets) == 0 {
		fmt.Fprintln(os.Stderr, "nothing to do")
		return 0
	}
	if !dry {
		fmt.Fprintln(os.Stderr, "\nSoft skills / theory-only: switched to a free section and straight back (never dropped).")
		fmt.Fprintln(os.Stderr, "Theory+lab pairs (and courses with no free section): dropped and re-registered in the same classes.")
		fmt.Fprintln(os.Stderr, "Your own seat is free for about a second per course; someone else could take it.")
		if prompt("Type RESET to start: ", false) != "RESET" {
			fmt.Fprintln(os.Stderr, "cancelled — nothing was sent")
			return 1
		}
	}

	var rep strings.Builder
	fmt.Fprintf(&rep, "hayha-ffcs reset-all %s (dry=%v)\n", time.Now().Format(time.RFC3339), dry)
	start := time.Now()
	failed := ""
	for i, t := range targets {
		fresh, _, err := c.RegisteredCourses()
		if err != nil {
			failed = "couldn't re-read View/Modify: " + err.Error()
			break
		}
		var held *Course
		for j := range fresh {
			if fresh[j].CourseCode == t.CourseCode {
				held = &fresh[j]
			}
		}
		if held == nil {
			failed = t.CourseCode + " is no longer registered"
			break
		}
		fmt.Fprintf(os.Stderr, "\n[%d/%d] %s\n", i+1, len(targets), t.CourseCode)
		fmt.Fprintf(&rep, "\n[%d/%d] %s\n", i+1, len(targets), t.CourseCode)
		var dropAt, backAt time.Duration
		t0 := time.Now()
		ok := true
		emit := func(s OpStep) {
			line := fmt.Sprintf("  %-12s %-8s %7s  %s", s.Step, s.Status, s.Took.Round(time.Millisecond), s.Detail)
			fmt.Fprintln(os.Stderr, line)
			rep.WriteString(line + "\n")
			switch {
			case (s.Step == "drop" || s.Step == "switch away") && s.Status == "ok":
				dropAt = time.Since(t0)
			case (s.Step == "re-add" || s.Step == "switch back") && s.Status == "ok":
				backAt = time.Since(t0)
			case s.Status == "CRITICAL" || s.Status == "failed":
				ok = false
			}
		}
		coreq := coreqPartner(held.CourseCode, fresh) != nil
		useDrop := coreq
		if !coreq {
			mop := ModResetOp{Held: *held, Registered: fresh}
			if dry {
				if tmp, perr := mop.Plan(c); perr == nil {
					emit(OpStep{Step: "plan", Status: "ok", Detail: fmt.Sprintf("modify: switch to %s %s %s (%d free) and straight back — never dropped", tmp.Slot, tmp.Venue, tmp.Faculty, tmp.Seats)})
				} else if held.CourseType == "SS" {
					emit(OpStep{Step: "plan", Status: "skip", Detail: "soft skills can't be dropped and " + perr.Error() + " — would be skipped"})
				} else {
					emit(OpStep{Step: "plan", Status: "ok", Detail: "modify not possible (" + perr.Error() + ") — would drop and re-add"})
					useDrop = true
				}
			} else {
				err = mop.Run(c, emit)
				switch {
				case errors.Is(err, errNoTempSection) && held.CourseType == "SS":
					line := "  skipped: soft skills can't be dropped and there's no section to switch through"
					fmt.Fprintln(os.Stderr, line)
					rep.WriteString(line + "\n")
					err = nil
				case errors.Is(err, errNoTempSection):
					line := "  modify not possible — dropping and re-adding instead"
					fmt.Fprintln(os.Stderr, line)
					rep.WriteString(line + "\n")
					useDrop, err = true, nil
				}
			}
		}
		if useDrop {
			err = DropOp{Held: *held, Registered: fresh, AllowDrop: true, DryRun: dry}.Run(c, emit)
		}
		if dropAt > 0 && backAt > 0 {
			line := fmt.Sprintf("  seat free for ≈ %s (drop confirmed → re-registered)", (backAt - dropAt).Round(time.Millisecond))
			fmt.Fprintln(os.Stderr, line)
			rep.WriteString(line + "\n")
		}
		if err != nil || !ok {
			failed = fmt.Sprintf("%s: %v", t.CourseCode, err)
			break
		}
	}
	sum := fmt.Sprintf("\ntotal %s", time.Since(start).Round(time.Millisecond))
	if failed != "" {
		sum += "\nSTOPPED: " + failed + " — check View/Modify now; snapshots are in " + snapshotDir()
	} else {
		sum += "\nall courses done"
	}
	fmt.Fprintln(os.Stderr, sum)
	rep.WriteString(sum + "\n")
	p := filepath.Join(filepath.Dir(snapshotDir()), "reset-all-"+time.Now().Format("20060102-150405")+".txt")
	if err := os.WriteFile(p, []byte(rep.String()), 0600); err == nil {
		fmt.Fprintln(os.Stderr, "report:", p)
	}
	if failed != "" {
		return 2
	}
	return 0
}

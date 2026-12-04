# hayha-ffcs

Named after Simo Häyhä, the sniper.

Terminal tool for VIT Chennai's VTOP **Add/Drop** portal (`vtopregcc.vit.ac.in/AddDrop`).
It switches sections in place, snipes course vacancies and reset attendance, and shows your timetable.
It talks to the portal directly over HTTP, with no browser, and solves the login captcha itself.

Built with Go + [Bubble Tea](https://github.com/charmbracelet/bubbletea). Single static binary, no CGo.

## Install

Needs Go 1.22+ (no C compiler):

```bash
# Linux / macOS
CGO_ENABLED=0 go install github.com/thatDelta/hayha-ffcs@latest
hayha-ffcs
```

```powershell
# Windows (PowerShell)
$env:CGO_ENABLED=0; go install github.com/thatDelta/hayha-ffcs@latest
hayha-ffcs
```

The binary goes to `$(go env GOPATH)/bin`; add that to your PATH if `hayha-ffcs` isn't found. Update with the same command.

If `@latest` still gives you an old version (the Go module proxy caches it for a while), install the release tag directly, e.g. `@v1.4.0`, or add `GOPROXY=direct`.

## Build from source

```bash
CGO_ENABLED=0 go build -o hayha-ffcs .
```

## Run

```bash
./hayha-ffcs                     # TUI
./hayha-ffcs --demo              # TUI on offline sample data (nothing sent)
./hayha-ffcs --discover out-dir  # dev: crawl read-only pages + list endpoints (CLI only)
./hayha-ffcs --debug             # log every request to vtop-debug.log (password redacted)
./hayha-ffcs --reset-all --dry-run   # plan for resetting every course, nothing dropped
./hayha-ffcs --reset-all             # drop + re-add each course in turn, with timings (type RESET to start)
./hayha-ffcs --reset-all --only BCSE418L,BMGT102L
```

Credentials: `VTOP_USER` / `VTOP_PASS` env vars, or the login screen. With both set, it logs in by itself.

**Saved login:** on the login screen, `ctrl+s` ticks "remember login". After a successful login, your username and password are saved to `~/.vtop-sniper.json` (file mode 0600, readable only by you, **not encrypted**). From then on the tool logs in by itself at start, solving the captcha too. `ctrl+f` forgets the saved password.

> VTOP allows one session per account. Logging in with the tool signs your browser out, and the other way round.

## Protocol (verified on the live AddDrop portal)

Read from the portal's own page scripts in a logged-in session. Nothing was submitted.

| Step | Request |
|---|---|
| after login | `doBackGroundProcess` (multipart), then `registrationStart` |
| your courses | `modifySlots` ("View / Modify"). The Delete button carries `courseId`. The Modify button carries `classId/courseId/TYPE` |
| course sections | `processCourseRegistration` `courseId, page=1, searchType=0, searchVal=NONE`. Radios `classnbr1` = `GEN/<classId>` with `<span>seats</span>`. Hidden `clashSlots1`. Hidden fields for everything else. **Hidden for courses you hold** |
| register | `processRegisterCourse`, rebuilt exactly like the page's `registerCourse()`. That includes `courseCat=undefined` and clashSlot = the *first* `#clashSlots1` + "," |
| in-place change | `editRegisteredSlots` → `UpdateRegisteredSlots` (`newCourseDetail, oldClassId, mailOTP` taken from the page, `gCourseType, courseOption1`) |

## Browse courses (read-only)

Menu → **Browse courses** → a category (your own list from the portal) → a course → its sections with live seats, clash warnings, and ◀ you / ≡ same-slot markers. Press `enter` on a section to see the labs that go with it, then:
- `a` **add** it (only when it fits your timetable; nothing is dropped)
- `x` **swap**: drops the one clashing course (and its lab) and takes this section. It re-checks the seat first and restores the old course if the target fails. Needs `allow_drop`.
- `w` **watch**: snipes it, with the swap course filled in when it clashes
- `c` **cart**: adds it to the timetable preview only (Timetable → `p` to preview, `x` to clear). Courses a swap would remove are hidden, cart sections show in pink, and clashes show in red.

**Quick-peek (completed categories).** Once a category's credits are complete (e.g. you hold an HSM course), the portal hides the sections of every other course in it. In that category's list, `tab` marks courses (up to 6) and `ctrl+p` peeks: it drops your course there, reads the marked courses' sections, and re-registers your same class through the reset path (snapshot first, then verify). Your seat is open for roughly 0.5–3 s, and it reads courses for 1.5 s at most. Afterwards `enter` on a peeked course (◌) shows what was read, with the time. Taking one of them still needs your course there dropped first. Needs drops on (`D`).

## Sections & in-place modify (My Courses → `s`)

For a course you hold that the portal lets you modify (e.g. soft skills):
- every section is listed with live seats. Sections in **your current slot come first**, and anything that clashes with your timetable is labelled with the course it clashes with
- type to filter by slot (`F2`) or by faculty/venue text
- `enter` → `Y` switches now via the portal's own Update. It's a single atomic request, so you keep your seat until the switch succeeds. The result is verified on View/Modify.
- `ctrl+w` watches that section and switches the moment it has a seat

The portal refuses Modify for theory/lab co-requisite pairs ("delete and enroll again"), and hides their sections while you hold them. For those (needs drops on, `D`):
- `p` reads the sections: drops your class, reads the page, re-registers the same class (seat open ~0.5–1 s, same as a reset)
- `enter` on a section with a seat switches to it the same way: drop → take it if the seat is still there (with a lab that fits) → otherwise your own class straight back. Verified on View/Modify.
- `ctrl+w` watches a section: each check drops yours briefly (one check every 20 s, `reseat_sec` in the config), stops on the first check that doesn't end with you verified in a class.

**Full sections** are listed too (the portal shows them without a radio button; "full" in the seats column). `ctrl+w` watches one by slot + faculty and registers it when a seat opens.

## Sniper

No typing: in **Browse**, open a course, pick a section (and its lab) and press `w` to add it to the sniper list. In My Courses → sections, `ctrl+w` does the same. Add as many as you like, including several sections of the same course; the first one won stops the others for that course. Then go to **Sniper** and press `enter` to hunt them all on one session (`d` removes one, `c` clears the list, `x` stops).

Watching is read-only: a course you don't hold can be polled while you keep everything you have. The first poll lists every section with slot, faculty and seats.

- **Same slot as a course you hold**: a section clashing with exactly one held course (and its lab) swaps that course out automatically. You don't need to name it. With drops off it only alerts. Sections clashing with two different courses are skipped.
- **Swap out** (e.g. `BCSE419L`): when the target section clashes with a course you hold, it confirms the target still has a seat *and* a compatible lab, then drops that course, registers the target, and restores the old course if the target fails. Needs `allow_drop`; without it the sniper only alerts.
- Theory+lab courses register like the browser: select the theory (`viewCorrespondingCourse`, which lists the compatible labs), then theory+lab in one request.

- **Queue**: `ctrl+a` adds the form to the queue and `ctrl+s` hunts everything queued at once, on one session. Reads interleave, while every register, swap or reset gets the session to itself, so a poll can never land between the Delete page and its confirm. If two queued swaps name the same course, the second finds it already gone and changes nothing.
- **Categories** are read from your own main page at login (`registrationOption` radios), so names like Re-registration, Multidisciplinary Elective or baskets work. The built-in table is only a fallback.
- **Re-registration courses**: View/Modify shows a re-registered course under its original category, but the portal lists it under "Re - Registration". The tool remembers which category lists each course, and if a course page won't load after a drop it tries the other categories (Re-registration first) until it finds it.
- **"Already earned the required number of credits"**: once a category's credits are complete (e.g. Open Elective via soft skills), the portal shows no sections for any course in it. This check runs on VIT's server for each course. `processSearch` only repeats the list and `processViewSlots` errors (tested live), so nothing can show them until you drop the course in that category.

Without a swap course it never drops anything:
- **course you hold** → polls the Modify screen and switches in place (slot filter defaults to your current slot)
- **course you don't hold** → polls its sections and registers with the browser-identical request. Clashing sections are skipped.

Requests on one session go out one at a time. The poll floor is 250 ms. A keep-alive and an automatic re-login keep the session alive.

## Attendance reset (off by default)

In **My Courses**: `space` selects courses (a theory selects its lab too), `t` selects everything with a class today, `A` selects all, and `a` resets the selection (or the highlighted course). Courses run one after another, so only one seat is ever open. A live timer shows total time and how long each seat was open.

**Drops on/off**: press `D` on the main menu (or the reset screen). The setting is saved. With drops off, only Modify resets and plain adds run; theory+lab resets and swaps are skipped or alert-only.

There are two methods. The tool picks per course:
- **Modify (never dropped):** soft skills (which can't be dropped) and theory-only courses with a free section. It switches to another section (same slot first, never one that clashes) and straight back to your class via the portal's Update. You hold the course throughout; the worst case is ending up in the temporary section.
- **Drop + re-add:** theory+lab pairs (the portal refuses Modify for them) and theory-only courses with no free section.

**Before any drop** the tool proves it can reach the course's page again: for a course you hold, the portal must answer "already registered" in the course's category, trying the known category, then the others with Re-registration first. If none answers, it does not drop. This is checked once per course per session, and it leaves the right category selected, so the separate category request is skipped.

Sequence: drop → reload the course page (it appears once dropped) → register **your same class** with the page's exact request (30 ms retries for 8 s) → verify. A snapshot is written to `~/.vtop-sniper/snapshots/` first, and `d` does a dry run.

The delete flow was verified live (2026-12-03, one course dropped and re-added to the same class):
- **Delete** opens a confirmation. Nothing is dropped yet.
- **Confirm** (`courseId`, `mailOTP` taken from that page) must be the very next request. Anything in between gets "Not a valid course to delete.", and nothing is dropped.
- Results are read from `infoMessage` only.
- On courses whose page has `courseFlag=1`, the register request needs `courseOption=RGR` (the "Regular" radio).

**Form cache (fast path).** Every course page the tool loads is saved to `~/.vtop-sniper/forms/`. With a cached form, a reset sends the register request straight after the drop (drop → register), skipping the course-page reload. The cache only supplies the page's hidden fields; the class registered is always your own class from View/Modify. If the portal rejects the cached request, the reset falls back to reloading the page. The page is hidden while you hold a course, so the first reset of a course uses the slow path, and later ones are fast.

It's still **off by default** (`"allow_drop": false`): you turn it on. Dropping a theory course also drops its lab, so for a theory+lab pair the reset re-registers both (theory selected first, then the same lab class).

## Captcha

Pure-Go solver trained on 1,176 glyphs from real portal captchas: 94.6% per glyph (leave-one-out). It only submits reads where every glyph's margin is ≥ 0.7, and 96.7% of those were correct. Otherwise it fetches a fresh captcha, which costs no attempt. A wrong password stops auto-login immediately.

## Notes

- **"lookup vtopregcc.vit.ac.in: no such host"**: your network's DNS can't find the portal. The tool then asks public DNS (1.1.1.1 / 8.8.8.8) itself and connects to that address, still verifying the portal's certificate. If that fails too, pass the address yourself: `hayha-ffcs --ip 122.187.117.185` (or set `VTOP_IP`).
- The server sends an incomplete TLS chain. The client fetches the missing intermediate (as browsers do) and still verifies the full chain.
- Not affiliated with VIT. Use responsibly and within university rules.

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

If `@latest` still gives you an old version (the Go module proxy caches it for a while), install the release tag directly, e.g. `@v1.4.2`, or add `GOPROXY=direct`.

## Build from source

```bash
CGO_ENABLED=0 go build -o hayha-ffcs .
CGO_ENABLED=0 go test ./...
```

| Folder | What's in it |
|---|---|
| `main.go` | entry point (two lines) |
| `internal/vtop` | the portal client: login, categories, course pages, register, drop, sniper, resets, safety checks, and the fake-portal tests |
| `internal/tui` | the guided terminal UI |
| `internal/captcha` | the built-in captcha solver and its labelled samples |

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

**Saved login:** on the login screen, `ctrl+s` ticks "remember me". After a successful login, your username and password are saved to `~/.vtop-sniper.json` (file mode 0600, readable only by you, **not encrypted**). From then on the tool logs in by itself at start, solving the captcha too. Settings → forget the saved login removes it. Leave the captcha box empty and the app reads the captcha itself.

> VTOP allows one session per account. Logging in with the tool signs your browser out, and the other way round.

## Using it

After login the app asks **What do you want to do?** Each choice walks you through a few steps. The keys are the same everywhere:

| Key | Does |
|---|---|
| `↑` `↓` | move |
| `enter` | choose; on a section: preview it in your timetable |
| `space` | tick more sections, or courses to reset |
| `esc` | back |
| `y` / `n` | the one confirm before anything is sent |

### Get a seat in a course
1. Pick the **category**, then the **course**. Type to search; `● you have it` marks your own courses.
2. **Tick the sections** you'd take. The list shows slot, venue, faculty and seats, full sections included (waiting for those is the point). Each row also says:
   - `replaces BMGT102L`: same slot as a course you have. When a seat opens, that course is dropped and this one registered. If registering fails, your course is put back.
   - `clashes …`: it clashes with more than one of your courses, so it can't be taken.
3. **`enter` on a section previews it**: your timetable with that theory and its lab in place, the lab choices (↑↓), and what it replaces. It's a simulation and nothing is sent: `esc` keeps everything as it is, `y` goes for it (together with anything you ticked with `space`).
4. **Confirm with `y`.** A live panel shows each section's seats on every check, plus a log. The first ticked section with a seat is registered and the rest stop. For theory + lab courses, the lab of the **same teacher** is picked automatically (the portal only accepts that pair).

Picking a course you already have takes you to *Change the section* for it.

**Category credits complete** (e.g. you hold an HSM course): VTOP hides every other course in that category. The app offers to drop your course there for about a second, read the sections, and put it back. You can then tick a section with a seat and swap it for your course right away. If that fails, your course is re-registered.

### Change the section of a course I have
Pick the course, then `enter` on a section to preview it in your timetable (nothing is sent), `y` to go for it, and `y` again to start.
- **Courses VTOP lets you modify** (soft skills, most theory-only courses): you're moved in one request when a seat opens. Nothing is dropped.
- **Theory + lab courses** (VTOP says "delete and enroll again"): their sections are hidden while you hold them. The app offers to read them, labs included, by dropping your class for 1–2 seconds and putting your same class straight back. After that, the preview shows each section with its lab in your timetable before you decide, and nothing more is dropped until you start. When sniping, each check (every 20 s, `reseat_sec`) drops your class, takes a ticked section if it has a seat (with the same teacher's lab), and otherwise puts your class back. It stops on the first check that doesn't end with you verified in a class.

### Reset attendance
Tick courses (`a` all, `t` today's classes), `enter`, then `y`. They run one at a time, so only one seat is ever open, with a timer for each:
- **Switch away and back** (never dropped): soft skills, and theory-only courses that have a free section.
- **Drop + re-add the same class**: theory + lab pairs, and theory-only courses with no free section.

A snapshot is saved to `~/.vtop-sniper/snapshots/` first, and the run stops at the first course that doesn't come back cleanly.

### My courses and timetable
Your courses and the weekly grid.

### Settings
- **Check every** 0.5 / 1 / 2 / 3 / 5 s (default 0.5 s, ±25% random). With the request itself, that's a check about every 0.8–1.1 s. Several targets share one session, and their checks are spaced at least 0.25 s apart. Registering, swapping and dropping are never delayed.
- **Drops**: **on by default**. Turn them off and nothing is ever dropped: theory + lab resets, swaps and section changes are skipped or alert-only.
- Forget the saved login, view the log.

## Protocol (verified on the live AddDrop portal)

Read from the portal's own page scripts in a logged-in session. Nothing was submitted.

| Step | Request |
|---|---|
| after login | `doBackGroundProcess` (multipart), then `registrationStart` |
| your courses | `modifySlots` ("View / Modify"). The Delete button carries `courseId`. The Modify button carries `classId/courseId/TYPE` |
| course sections | `processCourseRegistration` `courseId, page=1, searchType=0, searchVal=NONE`. Radios `classnbr1` = `GEN/<classId>` with `<span>seats</span>`. Hidden `clashSlots1`. Hidden fields for everything else. **Hidden for courses you hold** |
| register | `processRegisterCourse`, rebuilt exactly like the page's `registerCourse()`. That includes `courseCat=undefined` and clashSlot = the *first* `#clashSlots1` + "," |
| in-place change | `editRegisteredSlots` → `UpdateRegisteredSlots` (`newCourseDetail, oldClassId, mailOTP` taken from the page, `gCourseType, courseOption1`) |


## Safety

- **Before any drop**, the tool proves it can reach the course's page again. For a course you hold, the portal must answer "already registered" in its category; it tries the known category, then the others (Re-registration first). If none answers, nothing is dropped.
- **Delete sequence (verified live)**: Delete opens a confirmation, and the confirm (`courseId`, `mailOTP` from that page) must be the very next request. Results are read from `infoMessage` only.
- **Re-adds** retry every 30 ms for up to 8 s, into **your exact class** (and lab), read from View/Modify right before the drop.
- **Every result is verified** against View/Modify, and a snapshot is written first.
- **Form cache**: the hidden fields of every course page loaded are saved to `~/.vtop-sniper/forms/`. A theory-only reset then registers straight after the drop, without reloading the page.

## Captcha

Pure-Go solver trained on 1,176 glyphs from real portal captchas: 94.6% per glyph (leave-one-out). It only submits reads where every glyph's margin is ≥ 0.7, and 96.7% of those were correct. Otherwise it fetches a fresh captcha, which costs no attempt. A wrong password stops auto-login immediately.

## Notes

- **"lookup vtopregcc.vit.ac.in: no such host"**: your network's DNS can't find the portal. The tool then asks public DNS (1.1.1.1 / 8.8.8.8) itself and connects to that address, still verifying the portal's certificate. If that fails too, pass the address yourself: `hayha-ffcs --ip 122.187.117.185` (or set `VTOP_IP`).
- The server sends an incomplete TLS chain. The client fetches the missing intermediate (as browsers do) and still verifies the full chain.
- Not affiliated with VIT. Use responsibly and within university rules.

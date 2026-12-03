# vtop-sniper

Fast TUI tool for VIT Chennai VTOP Add/Drop registration — snipe course vacancies, manage attendance resets, and view your timetable.

Built with Go + [Bubble Tea](https://github.com/charmbracelet/bubbletea).

## Install

```bash
go install github.com/thatDelta/vtop-sniper@latest
```

Or build from source (requires Go 1.24+):

```bash
git clone https://github.com/thatDelta/vtop-sniper
cd vtop-sniper
CGO_ENABLED=0 go build -o vtop-sniper .
```

## Usage

```bash
./vtop-sniper              # launch TUI
./vtop-sniper --debug      # HTTP debug log → vtop-debug.log
```

**Env vars** (avoid storing password in config):
```bash
VTOP_USER=YOURNICKNAME VTOP_PASS=yourpassword ./vtop-sniper
```

## Config

`~/.vtop-sniper.json` is auto-created. Example:

```json
{
  "username": "YOURNICKNAME",
  "password": "",
  "poll_ms": 300,
  "debug_log": false,
  "targets": [
    {
      "course_code": "BCSE332L",
      "slot_name": "A1",
      "faculty_pref": "AYESHA"
    }
  ]
}
```

Leave `password` empty and use `VTOP_PASS` env var instead.

## Screens

| Screen | Key | Description |
|--------|-----|-------------|
| Login | Tab/Enter | Enter credentials + captcha (auto-solved if tesseract installed) |
| Home | ↑↓/jk + Enter | Main menu |
| Timetable | — | Visual slot grid with your courses highlighted |
| My Courses | r | List of registered courses |
| Sniper | s/x | Configure and start/stop course sniping |
| Attendance Reset | y/n | Drop + re-add same day for attendance reset |

**Captcha**: auto-solved via `tesseract` if installed (`sudo apt install tesseract-ocr`). Falls back to ASCII display + manual entry.

## Sniper

Polls every `poll_ms` milliseconds for a vacancy in the target slot. As soon as one appears, registers instantly — no browser delay.

Set `faculty_pref` to match a partial faculty name (e.g. `"AYESHA"` matches `"SK AYESHA"`). Leave empty to grab any faculty.

**Slot clash check**: the sniper checks for slot conflicts before attempting registration so a clash error doesn't burn time while someone else grabs your current slot.

## Attendance Reset

Drops the selected course and immediately re-adds it. Valid only for today's or tomorrow's courses (VIT policy). The tool checks availability before dropping to minimize exposure time.

> ⚠ Your course could theoretically be sniped in the gap between drop and add. This risk is very low (~100ms window) but non-zero.

## Notes

- Uses direct API calls, no browser — fastest possible response time
- Run `--debug` once after login to capture endpoint traffic in `vtop-debug.log`; share that file if endpoints change each semester
- Not affiliated with VIT

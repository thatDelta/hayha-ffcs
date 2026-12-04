package vtop

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/thatDelta/hayha-ffcs/internal/captcha"
)

// TUIFunc runs the interactive app (internal/tui).
type TUIFunc func(cfg Config, c *Client, logs *LogBuf, demo bool) error

// Main parses the flags, loads the config and runs the TUI or a headless
// mode. It returns the process exit code.
func Main(runTUI TUIFunc) int {
	debug := flag.Bool("debug", false, "log every request (passwords redacted) to vtop-debug.log")
	demo := flag.Bool("demo", false, "run the TUI on offline sample data (no network)")
	discover := flag.String("discover", "", "headless: log in, crawl read-only views into `DIR`, then exit")
	resetAll := flag.Bool("reset-all", false, "headless: drop and re-add every registered course, one at a time, with timings (asks you to type RESET)")
	only := flag.String("only", "", "with --reset-all: comma-separated course codes to include")
	dry := flag.Bool("dry-run", false, "with --reset-all: show the plan, send nothing destructive")
	ip := flag.String("ip", "", "connect to this IP for vtopregcc.vit.ac.in (when your DNS can't find it)")
	flag.Parse()
	hostIPOverride = FirstNonEmpty(*ip, os.Getenv("VTOP_IP"))

	cfg, err := LoadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config %s: %v (using defaults)\n", configPath(), err)
	}
	if u := os.Getenv("VTOP_USER"); u != "" {
		cfg.Username = u
	}
	if p := os.Getenv("VTOP_PASS"); p != "" {
		cfg.Password = p
	}
	if _, err := os.Stat(configPath()); os.IsNotExist(err) {
		save := cfg
		save.Password = "" // never persist a password the user didn't put there
		_ = SaveConfig(save)
	}

	var logs *LogBuf
	if *debug || cfg.DebugLog {
		l, f := newDebugLogger("vtop-debug.log")
		if f != nil {
			defer f.Close()
		}
		logs = NewLogBuf(500, l)
	} else {
		logs = NewLogBuf(500, nil)
	}

	dnsLog = logs.Printf
	client := NewClient(cfg.Endpoints, logs.Printf)
	client.autoRelogin = cfg.AutoRelogin
	if !*demo {
		client.FormCache = defaultFormCacheDir()
	}

	if *discover != "" {
		return runDiscover(client, cfg, *discover, logs)
	}
	if *resetAll {
		return runResetAll(client, cfg, *only, *dry)
	}
	if err := runTUI(cfg, client, logs, *demo); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}
func prompt(label string, secret bool) string {
	fmt.Fprint(os.Stderr, label)
	if secret && term.IsTerminal(int(os.Stdin.Fd())) {
		b, _ := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		return string(b)
	}
	s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(s)
}

func runDiscover(c *Client, cfg Config, dir string, logs *LogBuf) int {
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
		// manual fallback
		src, err := c.LoadLoginPage()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Fprintln(os.Stderr, captcha.Preview(src))
		if err := c.Login(user, pass, prompt("captcha: ", false)); err != nil {
			fmt.Fprintln(os.Stderr, "login failed:", err)
			return 1
		}
	}
	fmt.Fprintf(os.Stderr, "logged in (%s). crawling read-only views into %s …\n", time.Since(t0).Round(time.Millisecond), dir)
	rep, err := Discover(c, dir, func(s string) { fmt.Fprintln(os.Stderr, "  "+s) })
	if err != nil {
		fmt.Fprintln(os.Stderr, "discover:", err)
		return 1
	}
	fmt.Fprintf(os.Stderr, "done: %d views saved, %d mutating endpoints listed but NOT called.\n", len(rep.fetched), len(rep.skipped))
	fmt.Fprintf(os.Stderr, "see %s/endpoints.txt — review the folder before sharing (it has your registration data).\n", dir)
	return 0
}

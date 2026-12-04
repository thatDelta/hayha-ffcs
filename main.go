// hayha-ffcs: terminal tool for VIT Chennai's VTOP Add/Drop portal.
//
// The code lives in internal/:
//
//	internal/vtop     the portal client: login, courses, register, drop, sniper, resets
//	internal/tui      the guided terminal UI
//	internal/captcha  the built-in captcha solver
package main

import (
	"os"

	"github.com/thatDelta/hayha-ffcs/internal/tui"
	"github.com/thatDelta/hayha-ffcs/internal/vtop"
)

func main() {
	os.Exit(vtop.Main(tui.Run))
}

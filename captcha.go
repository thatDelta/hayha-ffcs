package main

import (
	"strings"
)

// extractCaptchaBase64 strips the data-URL prefix from an img src attribute.
func extractCaptchaBase64(src string) string {
	if idx := strings.Index(src, ","); idx != -1 {
		return src[idx+1:]
	}
	return src
}

// captchaPreview renders the captcha's ink mask with half-block characters
// (two pixel rows per text row) so it's legible in a terminal for manual entry.
func captchaPreview(src string) string {
	img, err := decodeCaptchaImage(src)
	if err != nil {
		return "[captcha decode error]"
	}
	m := inkMask(img)
	closeMask(&m)
	const sx, sy = 2, 2 // 200x40 -> 100 cols x 10 rows
	var b strings.Builder
	on := func(x, y int) bool {
		n := 0
		for dy := 0; dy < sy; dy++ {
			for dx := 0; dx < sx; dx++ {
				if y+dy < capH && x+dx < capW && m[y+dy][x+dx] {
					n++
				}
			}
		}
		return n >= 2
	}
	for y := 0; y < capH; y += 2 * sy {
		for x := 0; x < capW; x += sx {
			top, bot := on(x, y), on(x, y+sy)
			switch {
			case top && bot:
				b.WriteRune('█')
			case top:
				b.WriteRune('▀')
			case bot:
				b.WriteRune('▄')
			default:
				b.WriteByte(' ')
			}
		}
		b.WriteByte('\n')
	}
	return strings.TrimRight(b.String(), "\n")
}

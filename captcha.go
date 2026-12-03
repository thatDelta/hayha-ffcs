package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"os/exec"
	"strings"
)

// extractCaptchaBase64 strips the data URL prefix from an img src attribute
func extractCaptchaBase64(src string) string {
	if idx := strings.Index(src, ","); idx != -1 {
		return src[idx+1:]
	}
	return src
}

// captchaToASCII renders the captcha JPEG as ASCII art for TUI display
func captchaToASCII(base64Data string) string {
	raw := extractCaptchaBase64(base64Data)
	imgBytes, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return "[captcha decode error]"
	}
	img, err := jpeg.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return "[captcha render error]"
	}

	bounds := img.Bounds()
	srcW := bounds.Max.X
	srcH := bounds.Max.Y

	targetW := 72
	targetH := 18
	chars := "@%#*+=-:. "

	var sb strings.Builder
	for y := 0; y < targetH; y++ {
		for x := 0; x < targetW; x++ {
			px := (x * srcW) / targetW
			py := (y * srcH) / targetH
			c := img.At(px, py)
			gray := colorToGray(c)
			idx := int(float64(gray) / 255.0 * float64(len(chars)-1))
			if idx >= len(chars) {
				idx = len(chars) - 1
			}
			sb.WriteByte(chars[idx])
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func colorToGray(c color.Color) uint8 {
	r, g, b, _ := c.RGBA()
	lum := 0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)
	return uint8(math.Round(lum / 256.0))
}

// solveCaptcha attempts OCR via tesseract; returns "" if unavailable
func solveCaptcha(base64Data string) string {
	raw := extractCaptchaBase64(base64Data)
	imgBytes, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return ""
	}

	// decode to image for preprocessing
	img, err := jpeg.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return ""
	}

	// binarize: convert to black-and-white JPEG for better OCR
	enhanced := enhanceForOCR(img)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, enhanced, &jpeg.Options{Quality: 95}); err != nil {
		return ""
	}

	// write to temp file
	tmp, err := os.CreateTemp("", "vtop_cap_*.jpg")
	if err != nil {
		return ""
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		tmp.Close()
		return ""
	}
	tmp.Close()

	// try tesseract
	out, err := exec.Command("tesseract", tmp.Name(), "stdout",
		"--psm", "8",
		"-c", "tessedit_char_whitelist=ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789",
	).Output()
	if err != nil {
		return ""
	}
	result := strings.TrimSpace(strings.ToUpper(string(out)))
	// only return if length looks right (5-7 chars)
	if len(result) >= 5 && len(result) <= 7 {
		return result[:6]
	}
	return ""
}

// enhanceForOCR converts to high-contrast grayscale
func enhanceForOCR(src image.Image) image.Image {
	bounds := src.Bounds()
	dst := image.NewGray(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			gray := colorToGray(src.At(x, y))
			// threshold: lighter pixels -> white, darker -> black
			if gray > 128 {
				dst.SetGray(x, y, color.Gray{Y: 255})
			} else {
				dst.SetGray(x, y, color.Gray{Y: 0})
			}
		}
	}
	return dst
}

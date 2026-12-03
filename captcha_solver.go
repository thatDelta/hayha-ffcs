package main

// Pure-Go solver for the VTOP AddDrop login captcha.
//
// The captcha is a 200x40 JPEG: six glyphs drawn in saturated blue over either
// a yellow grid or a plain yellow card with light strike lines. Glyphs vary in
// font, scale and baseline, so we:
//   1. keep only "ink" pixels (blue far above red/green),
//   2. drop tiny connected components (grid-intersection specks, JPEG noise),
//   3. cut the image into exactly six column segments (merging stroke gaps that
//      grid lines punch through a glyph, splitting glyphs that touch),
//   4. crop each segment to its ink bounding box and resample to a fixed grid,
//   5. classify by k-nearest-neighbour against labelled samples embedded in
//      the binary (captcha_model.bin, built from real captchas).
//
// Answers are uppercase; the alphabet never contains 0, 1, I, L, O or Q.

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"errors"
	"image"
	"image/jpeg"
	"math"
	"sort"
)

const (
	capW      = 200
	capH      = 40
	capChars  = 6
	featW     = 16
	featH     = 20
	featLen   = featW*featH + 1 // + aspect ratio
	minBlobPx = 6
)

//go:embed captcha_model.bin
var captchaModelRaw []byte

type capSample struct {
	label byte
	feat  [featLen]float32
}

var captchaModel = loadCaptchaModel(captchaModelRaw)

// Model file format: repeated records of 1 label byte + featLen bytes (0..255).
func loadCaptchaModel(raw []byte) []capSample {
	rec := 1 + featLen
	out := make([]capSample, 0, len(raw)/rec)
	for i := 0; i+rec <= len(raw); i += rec {
		var s capSample
		s.label = raw[i]
		for j := 0; j < featLen; j++ {
			s.feat[j] = float32(raw[i+1+j]) / 255
		}
		out = append(out, s)
	}
	return out
}

func encodeCaptchaSample(label byte, f [featLen]float32) []byte {
	b := make([]byte, 1+featLen)
	b[0] = label
	for j, v := range f {
		if v < 0 {
			v = 0
		}
		if v > 1 {
			v = 1
		}
		b[1+j] = byte(math.Round(float64(v) * 255))
	}
	return b
}

// CaptchaResult is the solver output. Confidence is the minimum per-glyph margin
// in [0,1]; callers should refresh rather than submit when it is low, so a bad
// guess never burns a login attempt.
type CaptchaResult struct {
	Text       string
	Confidence float64
}

func decodeCaptchaImage(src string) (image.Image, error) {
	raw, err := base64.StdEncoding.DecodeString(extractCaptchaBase64(src))
	if err != nil {
		return nil, err
	}
	return jpeg.Decode(bytes.NewReader(raw))
}

// solveCaptchaImage runs the full pipeline on a data-URL / base64 captcha.
func solveCaptchaImage(src string) (CaptchaResult, error) {
	img, err := decodeCaptchaImage(src)
	if err != nil {
		return CaptchaResult{}, err
	}
	feats, err := captchaFeatures(img)
	if err != nil {
		return CaptchaResult{}, err
	}
	if len(captchaModel) == 0 {
		return CaptchaResult{}, errors.New("captcha model empty")
	}
	text := make([]byte, 0, capChars)
	conf := 1.0
	for _, f := range feats {
		c, m := classifyGlyph(f, captchaModel, -1)
		text = append(text, c)
		if m < conf {
			conf = m
		}
	}
	return CaptchaResult{Text: string(text), Confidence: conf}, nil
}

// captchaSubmitThreshold: on 196 labelled real captchas (leave-one-captcha-out),
// requiring every glyph's margin >= 0.7 gave 96.7% whole-captcha precision
// while accepting ~62% of captchas. Below it we fetch a fresh captcha instead
// of spending a login attempt.
const captchaSubmitThreshold = 0.7

// classifyGlyph does distance-weighted kNN. skip excludes one model index
// (leave-one-out evaluation). Returns label and a 0..1 margin between the
// best and second-best class scores.
func classifyGlyph(f [featLen]float32, model []capSample, skip int) (byte, float64) {
	const k = 3
	type nd struct {
		d float32
		l byte
	}
	best := make([]nd, 0, k+1)
	for i := range model {
		if i == skip {
			continue
		}
		var d float32
		for j := 0; j < featLen; j++ {
			x := f[j] - model[i].feat[j]
			d += x * x
		}
		if len(best) < k || d < best[len(best)-1].d {
			best = append(best, nd{d, model[i].label})
			sort.Slice(best, func(a, b int) bool { return best[a].d < best[b].d })
			if len(best) > k {
				best = best[:k]
			}
		}
	}
	score := map[byte]float64{}
	for _, b := range best {
		score[b.l] += 1 / (float64(b.d) + 1e-3)
	}
	var top, second float64
	var lab byte
	for l, s := range score {
		if s > top {
			second, top, lab = top, s, l
		} else if s > second {
			second = s
		}
	}
	if top == 0 {
		return '?', 0
	}
	return lab, (top - second) / top
}

// --- image pipeline ---

func inkMask(img image.Image) [capH][capW]bool {
	var m [capH][capW]bool
	b := img.Bounds()
	for y := 0; y < capH && y < b.Dy(); y++ {
		for x := 0; x < capW && x < b.Dx(); x++ {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			r8, g8, b8 := int(r>>8), int(g>>8), int(bl>>8)
			m[y][x] = b8 > 140 && b8-r8 > 90 && b8-g8 > 90
		}
	}
	// remove small 8-connected components
	var seen [capH][capW]bool
	stack := make([][2]int, 0, 256)
	comp := make([][2]int, 0, 256)
	for y := 0; y < capH; y++ {
		for x := 0; x < capW; x++ {
			if !m[y][x] || seen[y][x] {
				continue
			}
			comp = comp[:0]
			stack = append(stack[:0], [2]int{y, x})
			seen[y][x] = true
			for len(stack) > 0 {
				p := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				comp = append(comp, p)
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						ny, nx := p[0]+dy, p[1]+dx
						if ny >= 0 && ny < capH && nx >= 0 && nx < capW && m[ny][nx] && !seen[ny][nx] {
							seen[ny][nx] = true
							stack = append(stack, [2]int{ny, nx})
						}
					}
				}
			}
			if len(comp) < minBlobPx {
				for _, p := range comp {
					m[p[0]][p[1]] = false
				}
			}
		}
	}
	return m
}

// closeMask fills 1px holes that grid lines punch through strokes.
func closeMask(m *[capH][capW]bool) {
	var d [capH][capW]bool
	for y := 0; y < capH; y++ {
		for x := 0; x < capW; x++ {
			switch {
			case m[y][x]:
				d[y][x] = true
			case x > 0 && x < capW-1 && m[y][x-1] && m[y][x+1]:
				d[y][x] = true
			case y > 0 && y < capH-1 && m[y-1][x] && m[y+1][x]:
				d[y][x] = true
			}
		}
	}
	*m = d
}

type colSeg struct{ x0, x1 int } // inclusive

func segmentColumns(m *[capH][capW]bool) []colSeg {
	var proj [capW]int
	for x := 0; x < capW; x++ {
		for y := 0; y < capH; y++ {
			if m[y][x] {
				proj[x]++
			}
		}
	}
	var segs []colSeg
	for x := 0; x < capW; {
		if proj[x] == 0 {
			x++
			continue
		}
		s := x
		for x < capW && proj[x] > 0 {
			x++
		}
		segs = append(segs, colSeg{s, x - 1})
	}
	w := func(s colSeg) int { return s.x1 - s.x0 + 1 }

	// Merge: grid lines punch 1-2px gaps through glyphs. Repeatedly merge the
	// adjacent pair with the smallest gap (ties: narrowest result) while we have
	// too many segments or a sliver that can't be a glyph on its own.
	for {
		sliver := -1
		for i, s := range segs {
			if w(s) <= 2 {
				sliver = i
				break
			}
		}
		if len(segs) <= capChars && sliver < 0 {
			break
		}
		if len(segs) < 2 {
			break
		}
		bi, bg, bw := -1, 1<<30, 1<<30
		for i := 0; i+1 < len(segs); i++ {
			if sliver >= 0 && len(segs) <= capChars && i != sliver && i+1 != sliver {
				continue
			}
			g := segs[i+1].x0 - segs[i].x1
			cw := segs[i+1].x1 - segs[i].x0
			if g < bg || (g == bg && cw < bw) {
				bi, bg, bw = i, g, cw
			}
		}
		if bi < 0 {
			break
		}
		segs[bi] = colSeg{segs[bi].x0, segs[bi+1].x1}
		segs = append(segs[:bi+1], segs[bi+2:]...)
	}

	// Split: touching glyphs. Split the widest segment at its weakest column
	// near the middle until we have six.
	for len(segs) < capChars && len(segs) > 0 {
		wi := 0
		for i, s := range segs {
			if w(s) > w(segs[wi]) {
				wi = i
			}
		}
		s := segs[wi]
		if w(s) < 6 {
			break
		}
		// how many glyphs this segment likely holds, by width vs the others
		lo, hi := s.x0+w(s)/4, s.x1-w(s)/4
		cut, cv := (s.x0+s.x1)/2, 1<<30
		mid := float64(s.x0+s.x1) / 2
		for x := lo; x <= hi; x++ {
			// prefer low ink, lightly biased toward the centre
			v := proj[x]*4 + int(math.Abs(float64(x)-mid))
			if v < cv {
				cut, cv = x, v
			}
		}
		left, right := colSeg{s.x0, cut}, colSeg{cut + 1, s.x1}
		segs = append(segs[:wi], append([]colSeg{left, right}, segs[wi+1:]...)...)
	}
	return segs
}

func captchaFeatures(img image.Image) ([][featLen]float32, error) {
	m := inkMask(img)
	closeMask(&m)
	segs := segmentColumns(&m)
	if len(segs) != capChars {
		return nil, errors.New("captcha segmentation failed")
	}
	out := make([][featLen]float32, 0, capChars)
	for _, s := range segs {
		out = append(out, glyphFeature(&m, s))
	}
	return out, nil
}

func glyphFeature(m *[capH][capW]bool, s colSeg) [featLen]float32 {
	y0, y1 := capH, -1
	x0, x1 := capW, -1
	for y := 0; y < capH; y++ {
		for x := s.x0; x <= s.x1; x++ {
			if m[y][x] {
				if y < y0 {
					y0 = y
				}
				if y > y1 {
					y1 = y
				}
				if x < x0 {
					x0 = x
				}
				if x > x1 {
					x1 = x
				}
			}
		}
	}
	var f [featLen]float32
	if y1 < 0 {
		return f
	}
	bw, bh := x1-x0+1, y1-y0+1
	// area-average resample of the bbox onto featW x featH
	for fy := 0; fy < featH; fy++ {
		sy0 := y0 + fy*bh/featH
		sy1 := y0 + ((fy+1)*bh+featH-1)/featH
		for fx := 0; fx < featW; fx++ {
			sx0 := x0 + fx*bw/featW
			sx1 := x0 + ((fx+1)*bw+featW-1)/featW
			on, n := 0, 0
			for y := sy0; y < sy1 && y <= y1; y++ {
				for x := sx0; x < sx1 && x <= x1; x++ {
					n++
					if m[y][x] {
						on++
					}
				}
			}
			if n > 0 {
				f[fy*featW+fx] = float32(on) / float32(n)
			}
		}
	}
	// aspect ratio helps separate narrow glyphs (J, 7) from wide (M, W)
	ar := float32(bw) / float32(bh)
	if ar > 2 {
		ar = 2
	}
	f[featLen-1] = ar / 2 * 3 // weighted
	if f[featLen-1] > 1 {
		f[featLen-1] = 1
	}
	return f
}

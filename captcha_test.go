package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixtureCaptchas(t *testing.T) map[string]string {
	files, _ := filepath.Glob("testdata/captcha/*.jpg")
	if len(files) == 0 {
		t.Fatal("no captcha fixtures")
	}
	out := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		label := strings.TrimSuffix(filepath.Base(f), ".jpg")
		out[label] = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b)
	}
	return out
}

func TestCaptchaSolverFixtures(t *testing.T) {
	caps := fixtureCaptchas(t)
	ok, confident, confidentOK := 0, 0, 0
	for label, src := range caps {
		res, err := solveCaptchaImage(src)
		if err != nil {
			t.Errorf("%s: %v", label, err)
			continue
		}
		if res.Text == label {
			ok++
		}
		if res.Confidence >= captchaSubmitThreshold {
			confident++
			if res.Text == label {
				confidentOK++
			}
		}
	}
	t.Logf("exact %d/%d, confident %d (correct %d)", ok, len(caps), confident, confidentOK)
	// fixtures are in the model, so this is a pipeline regression check
	if ok < len(caps)*9/10 {
		t.Fatalf("solver regressed: %d/%d", ok, len(caps))
	}
	if confident > 0 && confidentOK < confident {
		t.Fatalf("a confident read was wrong (%d/%d) — threshold too low", confidentOK, confident)
	}
}

func TestCaptchaModelLeaveOneOut(t *testing.T) {
	// Glyph-level LOO over the embedded model: guards against a corrupted
	// or mis-encoded model file.
	wrong := 0
	for i, s := range captchaModel {
		if got, _ := classifyGlyph(s.feat, captchaModel, i); got != s.label {
			wrong++
		}
	}
	acc := 1 - float64(wrong)/float64(len(captchaModel))
	t.Logf("model: %d glyphs, LOO glyph accuracy %.1f%%", len(captchaModel), acc*100)
	if acc < 0.9 {
		t.Fatalf("LOO accuracy %.3f too low", acc)
	}
}

func TestCaptchaPreview(t *testing.T) {
	for _, src := range fixtureCaptchas(t) {
		p := captchaPreview(src)
		if strings.Count(p, "\n") != 9 || !strings.ContainsAny(p, "█▀▄") {
			t.Fatalf("bad preview:\n%s", p)
		}
		return
	}
}

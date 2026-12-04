package vtop

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// The request the live portal accepted on 2026-12-03 ("Selected Course
// Successfully Registered"), as sent by the page's own registerCourse().
const liveBCSE418LRegister = "ClassID=GEN/CH2026279900656,,&courseId=CH_BCSE418L_00110&courseType=TH&courseCode=BCSE418L&courseCat=undefined&courseOption=RGR&clashSlot=G2/L38/L51,&pageSize=10&page=1&subCourseOption=&subCourseType=&subCourseDate=&searchType=0&searchVal=NONE&clArr=TH&epjSlotFlag=2&crCourseStatus=2&crCourseId=&crCourseCode=&crCourseType=&crSubCourseOption=[object HTMLInputElement]&crSubCourseType=[object HTMLInputElement]&crSubCourseDate=[object HTMLInputElement]&null=null"

func TestCachedFormReproducesLiveRequest(t *testing.T) {
	dir := t.TempDir()
	b, err := os.ReadFile("testdata/sample_form.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "CH_BCSE418L_00110.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	c := &Client{FormCache: dir}
	p, _, ok := c.loadForm("CH_BCSE418L_00110")
	if !ok {
		t.Fatal("seed not loadable")
	}
	got := p.RegisterForm(cachedSection(p, "CH2026279900656"), nil)
	want := url.Values{}
	for _, kv := range splitRaw(liveBCSE418LRegister) {
		want.Set(kv[0], kv[1])
	}
	if len(got) != len(want) {
		t.Errorf("field count %d want %d", len(got), len(want))
	}
	for k := range want {
		if got.Get(k) != want.Get(k) {
			t.Errorf("%s=%q want %q", k, got.Get(k), want.Get(k))
		}
	}
}

// splitRaw splits the browser's unencoded "a=b&c=d" string.
func splitRaw(s string) [][2]string {
	var out [][2]string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == '&' {
			part := s[start:i]
			for j := 0; j < len(part); j++ {
				if part[j] == '=' {
					out = append(out, [2]string{part[:j], part[j+1:]})
					break
				}
			}
			start = i + 1
		}
	}
	return out
}

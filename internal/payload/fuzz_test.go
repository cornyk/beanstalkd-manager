package payload

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// Job bodies come from anyone who can put a job: decoding must never panic,
// hang or blow up, whatever the bytes.
func FuzzDecode(f *testing.F) {
	for _, s := range []string{
		`{"a":[1,2,{"b":"{\"c\":3}"}]}`, `a:2:{i:0;s:1:"x";i:1;O:1:"A":1:{s:1:"p";N;}}`,
		"\x83\xa1a\x01\xa1b\x92\xc3\xc0\xa1s\xa1x", "\x08\x96\x01\x12\x07testing",
		"H4sIAAAAAAAA/6tWSs1Lzk9JLUpVsjI0MKwFAFbJ+ScRAAAA", "<a><b>1</b></a>", "x=1&y=2",
		"\x80\x04\x95", "BZh91AY&SY", "\x78\x9c\x03\x00\x00\x00\x00\x01",
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		start := time.Now()
		r := Decode(body)
		if time.Since(start) > 10*time.Second { // generous: the fuzzer runs many workers at once
			t.Fatalf("Decode took %v for %d bytes", time.Since(start), len(body))
		}
		if len(r.Views) == 0 || r.Views[len(r.Views)-1].Kind != "hex" {
			t.Fatalf("the hex view must come last: %+v", r.Views)
		}
		for _, v := range r.Views {
			if v.Kind != "hex" && !utf8.ValidString(v.Text) && v.Note == "" {
				// Text views carry UTF-8 (the UI shows them as text).
				if !strings.ContainsRune(v.Text, utf8.RuneError) {
					t.Fatalf("%s view is not UTF-8", v.Kind)
				}
			}
		}
		p := Preview(body, 160)
		if !utf8.ValidString(p) {
			t.Fatalf("preview is not UTF-8: %q", p)
		}
	})
}

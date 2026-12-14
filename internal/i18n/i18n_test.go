package i18n

import (
	"errors"
	"regexp"
	"testing"
)

var verb = regexp.MustCompile(`%(\[\d+\])?[-+# 0]*\d*(\.\d+)?[vsdqTxXfgeEtp]`)

// Every key has all languages and the same number of verbs (unless indexed).
func TestMessagesComplete(t *testing.T) {
	for key, m := range messages {
		for _, lang := range Languages {
			if m[lang] == "" {
				t.Errorf("%s: missing %s translation", key, lang)
			}
		}
		base := len(verb.FindAllString(m[ZhCN], -1))
		for _, lang := range Languages {
			s := m[lang]
			if regexp.MustCompile(`%\[\d+\]`).MatchString(s) {
				continue
			}
			if n := len(verb.FindAllString(s, -1)); n != base {
				t.Errorf("%s/%s has %d verbs, zh-CN has %d", key, lang, n, base)
			}
		}
	}
}

func TestNormalizeAndT(t *testing.T) {
	cases := map[string]string{"zh_TW": ZhTW, "zh-HK": ZhTW, "zh-Hant-TW": ZhTW, "zh": ZhCN, "zh-Hans-CN": ZhCN, "en-US": En, "ja": En, "": ""}
	for in, want := range cases {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
	defer Set(ZhCN)
	Set("en-GB")
	if got := T("bs.notfound", 7); got != "Job 7 does not exist (deleted, or taken by a worker)" {
		t.Errorf("en = %q", got)
	}
	Set("zh-TW")
	if got := T("bs.notfound", 7); got != "任務 7 不存在（可能已被刪除或被 worker 取走）" {
		t.Errorf("zh-TW = %q", got)
	}
	Set("")
	if Current() != ZhTW {
		t.Error("an empty language must not change the current language")
	}
	if T("no.such.key") != "no.such.key" {
		t.Error("unknown keys must be returned as is")
	}
	base := errors.New("boom")
	if err := Errorf("cfg.parse", base); !errors.Is(err, base) {
		t.Error("Errorf must wrap the original error")
	}
}

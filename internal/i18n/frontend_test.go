package i18n

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var (
	langBlock = regexp.MustCompile(`(?m)^  '?([a-zA-Z-]+)'?: \{\n((?:.|\n)*?)\n  \},?$`)
	keyDef    = regexp.MustCompile(`(?m)^    '([\w.]+)':`)
	keyUse    = regexp.MustCompile(`'([a-z]+\.[a-zA-Z0-9]+)'`)
)

// TestFrontendMessages checks frontend/i18n.js: every language defines the same
// keys, and every key literal used by the UI exists.
func TestFrontendMessages(t *testing.T) {
	root := filepath.Join("..", "..", "frontend")
	src, err := os.ReadFile(filepath.Join(root, "i18n.js"))
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]map[string]bool{}
	for _, m := range langBlock.FindAllStringSubmatch(string(src), -1) {
		set := map[string]bool{}
		for _, k := range keyDef.FindAllStringSubmatch(m[2], -1) {
			set[k[1]] = true
		}
		keys[m[1]] = set
	}
	for _, lang := range Languages {
		if len(keys[lang]) == 0 {
			t.Fatalf("no messages found for %s in i18n.js", lang)
		}
	}
	base := keys[ZhCN]
	if len(base) < 80 {
		t.Fatalf("only %d keys parsed from i18n.js; is the parser broken?", len(base))
	}
	for _, lang := range Languages {
		for k := range base {
			if !keys[lang][k] {
				t.Errorf("i18n.js: %s is missing %q", lang, k)
			}
		}
		for k := range keys[lang] {
			if !base[k] {
				t.Errorf("i18n.js: %s has extra key %q", lang, k)
			}
		}
	}

	namespaces := map[string]bool{}
	for k := range base {
		namespaces[strings.SplitN(k, ".", 2)[0]] = true
	}
	var missing []string
	for _, f := range []string{"app.js", "index.html"} {
		data, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range keyUse.FindAllStringSubmatch(string(data), -1) {
			k := m[1]
			if namespaces[strings.SplitN(k, ".", 2)[0]] && !base[k] {
				missing = append(missing, f+": "+k)
			}
		}
	}
	sort.Strings(missing)
	for _, m := range missing {
		t.Errorf("unknown UI message key %s", m)
	}
}

// Package payload recognizes common job body formats and renders them as
// readable text: JSON, Laravel queue payloads, PHP serialize, MessagePack,
// XML, URL-encoded forms, Protobuf (without schema), Base64, gzip / zlib /
// bzip2, GB18030 text, and a hex dump for everything else.
package payload

import (
	"encoding/hex"
	"strconv"
	"strings"
	"unicode/utf8"
)

// node is a decoded value, shared by all structured formats so that they
// render the same way.
type node struct {
	kind  nodeKind
	str   string // string value, number text, class name
	bytes []byte
	items []*node // array items
	pairs []*pair // object members
	note  string  // shown as a comment, e.g. the format of an expanded string
	inner *node   // decoded content of a string (nested JSON, PHP, Base64 …)
}

type pair struct {
	key  string
	mark string // visibility of PHP properties: "protected" or "private"
	val  *node
}

type nodeKind int

const (
	kNull nodeKind = iota
	kBool
	kNumber
	kString
	kBytes
	kArray
	kObject
	kRaw // text shown as is (custom-serialized PHP data, references …)
)

// render writes n as indented JSON-like text. Objects with a class name are
// written as `Class {…}`; keys are quoted like JSON strings.
func render(n *node) string {
	var b strings.Builder
	renderTo(&b, n, 0)
	return b.String()
}

const maxRenderString = 1 << 20

func renderTo(b *strings.Builder, n *node, depth int) {
	ind := strings.Repeat("  ", depth+1)
	switch n.kind {
	case kNull:
		b.WriteString("null")
	case kBool, kNumber, kRaw:
		b.WriteString(n.str)
	case kString:
		if n.inner != nil {
			if n.note != "" {
				b.WriteString("/* " + n.note + " */ ")
			}
			renderTo(b, n.inner, depth)
			return
		}
		s := n.str
		if len(s) > maxRenderString {
			s = s[:maxRenderString] + "…"
		}
		b.WriteString(strconv.Quote(s))
	case kBytes:
		if n.inner != nil {
			b.WriteString("/* " + n.note + " */ ")
			renderTo(b, n.inner, depth)
			return
		}
		b.WriteString("<" + strconv.Itoa(len(n.bytes)) + " bytes: " + shortHex(n.bytes) + ">")
	case kArray:
		if len(n.items) == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[\n")
		for i, it := range n.items {
			b.WriteString(ind)
			renderTo(b, it, depth+1)
			if i < len(n.items)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(ind[2:] + "]")
	case kObject:
		if n.str != "" {
			b.WriteString(n.str + " ")
		}
		if len(n.pairs) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, p := range n.pairs {
			b.WriteString(ind)
			if p.mark != "" {
				b.WriteString(p.mark + " ")
			}
			b.WriteString(strconv.Quote(p.key) + ": ")
			renderTo(b, p.val, depth+1)
			if i < len(n.pairs)-1 {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(ind[2:] + "}")
	}
}

func shortHex(b []byte) string {
	const max = 32
	if len(b) <= max {
		return hex.EncodeToString(b)
	}
	return hex.EncodeToString(b[:max]) + "…"
}

// expandStrings replaces string values that hold another structured format
// (JSON, PHP serialize, Base64 of those) with their decoded form, recursively.
func expandStrings(n *node, depth int) {
	if n == nil || depth > maxDepth {
		return
	}
	switch n.kind {
	case kString:
		if inner, note := decodeEmbedded([]byte(n.str), depth+1); inner != nil {
			n.inner, n.note = inner, note
		}
	case kBytes:
		if inner, note := decodeEmbedded(n.bytes, depth+1); inner != nil {
			n.inner, n.note = inner, note
		}
	case kArray:
		for _, it := range n.items {
			expandStrings(it, depth)
		}
	case kObject:
		for _, p := range n.pairs {
			expandStrings(p.val, depth)
		}
	}
}

// decodeEmbedded tries the structured formats on a string value.
func decodeEmbedded(b []byte, depth int) (*node, string) {
	if len(b) < 2 || depth > maxDepth {
		return nil, ""
	}
	t := strings.TrimSpace(string(b))
	if t == "" {
		return nil, ""
	}
	if (t[0] == '{' || t[0] == '[') && utf8.ValidString(t) {
		if n, err := parseJSON([]byte(t)); err == nil {
			expandStrings(n, depth)
			return n, "JSON"
		}
	}
	if looksPHP(t) {
		if n, err := parsePHP([]byte(t)); err == nil {
			expandStrings(n, depth)
			return n, "PHP serialize"
		}
	}
	if raw, ok := decodeBase64(t); ok {
		if inner, note := decodeEmbedded(raw, depth+1); inner != nil {
			return inner, "Base64 → " + note
		}
	}
	return nil, ""
}

const maxDepth = 6

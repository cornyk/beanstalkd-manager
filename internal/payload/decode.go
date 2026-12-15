package payload

import (
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"compress/zlib"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// View is one way to show a body.
type View struct {
	Kind   string   `json:"kind"`   // laravel, json, jsonRaw, php, msgpack, xml, form, protobuf, text, hex
	Layers []string `json:"layers"` // encodings removed first, outermost first: base64, gzip, zlib, bzip2
	Text   string   `json:"text"`
	Syntax string   `json:"syntax"` // "json" when the text can be highlighted like JSON
	Note   string   `json:"note"`   // e.g. the text encoding (GB18030)
	// Truncated is set when Text shows only the start (see maxViewText).
	Truncated bool `json:"truncated"`
}

// Result lists the views of a body, the best first. The hex view is always
// last.
type Result struct {
	Size  int    `json:"size"`
	Views []View `json:"views"`
	// Format names a binary format that is recognized but not decoded
	// (Python pickle, Java serialization, zstd …).
	Format string `json:"format"`
}

// maxInflated bounds decompression (against compression bombs).
const maxInflated = 32 << 20

// maxHexDump bounds the hex view; longer bodies are cut.
const maxHexDump = 256 << 10

// maxViewText bounds the text of the other views: the UI cannot show more
// in a reasonable time. The whole body can still be saved to a file.
const maxViewText = 256 << 10

// Decode analyses body. A decoder failing in an unexpected way leaves only the
// hex view: a strange job body must never take the app down.
func Decode(body []byte) (res Result) {
	res = Result{Size: len(body)}
	defer func() {
		if recover() != nil {
			res = Result{Size: len(body), Views: []View{{Kind: "hex", Text: hexDump(body)}}}
		}
	}()
	res.Views, res.Format = views(body, nil, 0)
	res.Views = append(res.Views, View{Kind: "hex", Text: hexDump(body), Truncated: len(body) > maxHexDump})
	for i := range res.Views {
		v := &res.Views[i]
		if len(v.Text) > maxViewText {
			cut := maxViewText
			for cut > 0 && !utf8.RuneStart(v.Text[cut]) {
				cut--
			}
			v.Text, v.Truncated = v.Text[:cut], true
		}
	}
	return res
}

func views(b []byte, layers []string, depth int) ([]View, string) {
	if depth > maxDepth {
		return nil, ""
	}
	with := func(name string) []string { return append(append([]string{}, layers...), name) }

	// Compression.
	switch {
	case len(b) > 2 && b[0] == 0x1f && b[1] == 0x8b:
		if r, err := gzip.NewReader(bytes.NewReader(b)); err == nil {
			if out, err := readLimited(r); err == nil {
				return views(out, with("gzip"), depth+1)
			}
		}
	case len(b) > 2 && b[0] == 0x78 && (int(b[0])<<8|int(b[1]))%31 == 0:
		if r, err := zlib.NewReader(bytes.NewReader(b)); err == nil {
			if out, err := readLimited(r); err == nil {
				return views(out, with("zlib"), depth+1)
			}
		}
	case len(b) > 10 && bytes.HasPrefix(b, []byte("BZh")) && b[3] >= '1' && b[3] <= '9':
		if out, err := readLimited(bzip2.NewReader(bytes.NewReader(b))); err == nil {
			return views(out, with("bzip2"), depth+1)
		}
	}

	var out []View
	add := func(kind, text, syntax string) {
		out = append(out, View{Kind: kind, Layers: layers, Text: text, Syntax: syntax})
	}

	if utf8.Valid(b) {
		s := string(b)
		t := strings.TrimSpace(s)
		if t != "" && (t[0] == '{' || t[0] == '[') {
			if n, err := parseJSON([]byte(t)); err == nil {
				// The Laravel summary first when it is one, then the JSON, then
				// the JSON as sent when expanding nested data changed it.
				laravel, isLaravel := laravelSummary(n)
				var pretty bytes.Buffer
				json.Indent(&pretty, []byte(t), "", "  ")
				expandStrings(n, depth)
				expanded := render(n)
				if isLaravel {
					add("laravel", laravel, "json")
				}
				add("json", expanded, "json")
				if expanded != pretty.String() {
					add("jsonRaw", pretty.String(), "json")
				}
			}
		}
		if looksPHP(t) {
			if n, err := parsePHP([]byte(t)); err == nil {
				expandStrings(n, depth)
				add("php", render(n), "json")
			}
		}
		if strings.HasPrefix(t, "<") {
			if x, err := prettyXML([]byte(t)); err == nil {
				add("xml", x, "xml")
			}
		}
		if len(out) == 0 {
			if n, ok := parseForm(t); ok {
				expandStrings(n, depth)
				add("form", render(n), "json")
			}
		}
		if len(out) == 0 {
			if raw, ok := decodeBase64(t); ok {
				inner, format := views(raw, with("base64"), depth+1)
				if len(inner) > 0 && strongAfterBase64(inner[0], len(layers)+1) {
					// Plain text after Base64 is a weak signal: keep the original text first.
					if inner[0].Kind == "text" {
						add("text", s, "")
					}
					return append(out, inner...), format
				}
				if format != "" {
					add("text", s, "")
					return append(out, View{Kind: "hex", Layers: with("base64"), Text: hexDump(raw), Truncated: len(raw) > maxHexDump}), format
				}
			}
		}
		if printable(s) || len(out) > 0 || len(layers) > 0 {
			add("text", s, "")
			return out, ""
		}
	}

	// Binary.
	format := binaryFormat(b)
	if format == "" {
		if n, err := parseMsgpack(b); err == nil && (n.kind == kObject || n.kind == kArray) {
			expandStrings(n, depth)
			add("msgpack", render(n), "json")
		}
		if n, err := parseProtobuf(b, 0); err == nil {
			add("protobuf", render(n), "json")
		}
		if s, ok := gb18030(b); ok {
			out = append(out, View{Kind: "text", Layers: layers, Text: s, Note: "GB18030"})
		}
	}
	if len(layers) > 0 && len(out) == 0 && format == "" {
		// Decoded (e.g. from Base64) but not recognized: show the bytes.
		out = append(out, View{Kind: "hex", Layers: layers, Text: hexDump(b), Truncated: len(b) > maxHexDump})
	}
	return out, format
}

// strongAfterBase64 reports whether the content found after Base64 decoding
// is convincing: many words and identifiers are valid Base64 too, and random
// bytes often pass as Protobuf or GB18030 text.
func strongAfterBase64(v View, layers int) bool {
	switch {
	case len(v.Layers) > layers: // compressed data inside
		return true
	case v.Kind == "text":
		return v.Note == ""
	case v.Kind == "protobuf", v.Kind == "hex":
		return false
	}
	return true
}

// binaryFormat names binary formats that are recognized but not decoded.
func binaryFormat(b []byte) string {
	switch {
	case len(b) > 2 && b[0] == 0x80 && b[1] >= 2 && b[1] <= 5 && b[len(b)-1] == '.':
		return "Python pickle"
	case bytes.HasPrefix(b, []byte{0xac, 0xed, 0x00, 0x05}):
		return "Java serialization"
	case bytes.HasPrefix(b, []byte{0x28, 0xb5, 0x2f, 0xfd}):
		return "zstd"
	case bytes.HasPrefix(b, []byte{0x04, 0x22, 0x4d, 0x18}):
		return "LZ4"
	case bytes.HasPrefix(b, []byte("\xffsNaPpY")):
		return "Snappy"
	case bytes.HasPrefix(b, []byte("Obj\x01")):
		return "Avro"
	case bytes.HasPrefix(b, []byte{0x04, 0x08}) && len(b) > 2:
		return "Ruby Marshal"
	}
	return ""
}

func gb18030(b []byte) (string, bool) {
	out, err := simplifiedchinese.GB18030.NewDecoder().Bytes(b)
	if err != nil {
		return "", false
	}
	s := string(out)
	if !printable(s) {
		return "", false
	}
	// Require some CJK text: otherwise any binary that happens to decode would qualify.
	for _, r := range s {
		if r >= 0x4e00 && r <= 0x9fff {
			return s, true
		}
	}
	return "", false
}

func readLimited(r io.Reader) ([]byte, error) {
	out, err := io.ReadAll(io.LimitReader(r, maxInflated+1))
	if err != nil {
		return nil, err
	}
	if len(out) > maxInflated {
		return nil, fmt.Errorf("decompressed data is larger than %d bytes", maxInflated)
	}
	return out, nil
}

func hexDump(b []byte) string {
	cut := len(b) > maxHexDump
	if cut {
		b = b[:maxHexDump]
	}
	var sb strings.Builder
	for off := 0; off < len(b); off += 16 {
		line := b[off:min(off+16, len(b))]
		fmt.Fprintf(&sb, "%08x  ", off)
		for i := 0; i < 16; i++ {
			if i < len(line) {
				fmt.Fprintf(&sb, "%02x ", line[i])
			} else {
				sb.WriteString("   ")
			}
			if i == 7 {
				sb.WriteByte(' ')
			}
		}
		sb.WriteString(" |")
		for _, c := range line {
			if c >= 0x20 && c < 0x7f {
				sb.WriteByte(c)
			} else {
				sb.WriteByte('.')
			}
		}
		sb.WriteString("|\n")
	}
	if cut {
		sb.WriteString("…\n")
	}
	return sb.String()
}

// Preview returns a one-line summary of body for job lists. Laravel jobs
// start with their class name.
func Preview(body []byte, max int) string {
	// The body may have been cut in the middle of a character.
	for i := 1; i <= 3 && i < len(body); i++ {
		tail := body[len(body)-i:]
		if utf8.RuneStart(tail[0]) {
			if !utf8.FullRune(tail) {
				body = body[:len(body)-i]
			}
			break
		}
	}
	if utf8.Valid(body) {
		s := strings.Join(strings.Fields(string(body)), " ")
		if printable(s) || s == "" {
			if name := laravelName(s); name != "" {
				s = name + "  " + s
			}
			if len([]rune(s)) > max {
				s = string([]rune(s)[:max]) + "…"
			}
			return s
		}
	}
	if s, ok := gb18030(body); ok {
		return Preview([]byte(s), max)
	}
	n := min(len(body), max/3)
	return "0x" + strings.TrimSpace(fmt.Sprintf("% x", body[:n])) + map[bool]string{true: "…"}[len(body) > n]
}

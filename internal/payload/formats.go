package payload

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ---- JSON ----

// parseJSON decodes JSON into nodes, keeping the order of object keys and
// the exact text of numbers.
func parseJSON(data []byte) (*node, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	n, err := jsonValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data after JSON value")
	}
	return n, nil
}

func jsonValue(dec *json.Decoder) (*node, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch v := tok.(type) {
	case json.Delim:
		switch v {
		case '{':
			n := &node{kind: kObject}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				val, err := jsonValue(dec)
				if err != nil {
					return nil, err
				}
				n.pairs = append(n.pairs, &pair{key: kt.(string), val: val})
			}
			_, err := dec.Token()
			return n, err
		case '[':
			n := &node{kind: kArray, items: []*node{}}
			for dec.More() {
				val, err := jsonValue(dec)
				if err != nil {
					return nil, err
				}
				n.items = append(n.items, val)
			}
			_, err := dec.Token()
			return n, err
		}
	case json.Number:
		return &node{kind: kNumber, str: v.String()}, nil
	case string:
		return &node{kind: kString, str: v}, nil
	case bool:
		return &node{kind: kBool, str: strconv.FormatBool(v)}, nil
	case nil:
		return &node{kind: kNull}, nil
	}
	return nil, fmt.Errorf("unexpected JSON token %v", tok)
}

func find(n *node, key string) *node {
	if n == nil || n.kind != kObject {
		return nil
	}
	for _, p := range n.pairs {
		if p.key == key {
			return p.val
		}
	}
	return nil
}

// laravelSummary recognizes a Laravel queue payload and returns a short
// summary of it. "job" names the handler: for job classes it is
// "Illuminate\\Queue\\CallQueuedHandler@call" and "data.command" holds the
// serialized job; Queue::push('Class@method', $data) puts its own data there.
// Laravel 4 and 5.0–5.3 send no "displayName".
func laravelSummary(n *node) (string, bool) {
	job, data := find(n, "job"), find(n, "data")
	if job == nil || job.kind != kString || data == nil {
		return "", false
	}
	cmd := find(data, "command")
	if cmd != nil && cmd.kind != kString {
		cmd = nil
	}
	if find(n, "displayName") == nil && cmd == nil && !laravelHandler.MatchString(job.str) {
		return "", false
	}
	var b strings.Builder
	for _, k := range []string{"displayName", "job", "uuid", "maxTries", "maxExceptions", "timeout", "retryUntil", "attempts", "backoff"} {
		if v := find(n, k); v != nil && v.kind != kNull {
			val := v.str
			if v.kind == kString {
				val = strconv.Quote(v.str)
			} else if v.kind != kNumber && v.kind != kBool {
				val = render(v)
			}
			fmt.Fprintf(&b, "%-13s %s\n", k, val)
		}
	}
	if name := find(data, "commandName"); name != nil && name.kind == kString {
		fmt.Fprintf(&b, "%-13s %s\n", "commandName", strconv.Quote(name.str))
	}
	if cmd == nil {
		expandStrings(data, 1)
		b.WriteString("\ndata:\n" + render(data))
		return b.String(), true
	}
	b.WriteString("\ncommand:\n")
	if php, err := parsePHP([]byte(cmd.str)); err == nil {
		expandStrings(php, 1)
		b.WriteString(render(php))
	} else if laravelEncrypted(cmd.str) {
		b.WriteString("<encrypted (ShouldBeEncrypted): only the application can read it, with its APP_KEY>")
	} else if raw, ok := decodeBase64(cmd.str); ok {
		b.WriteString(fmt.Sprintf("<%d bytes, Base64: %s>", len(raw), shortHex(raw)))
	} else {
		b.WriteString(strconv.Quote(cmd.str))
	}
	return b.String(), true
}

// laravelHandler matches "Class@method".
var laravelHandler = regexp.MustCompile(`^[A-Za-z_][\w\\]*@[A-Za-z_]\w*$`)

// laravelEncrypted reports whether s is the output of Laravel's encrypter:
// Base64 of a JSON object with "iv", "value" and "mac".
func laravelEncrypted(s string) bool {
	raw, ok := decodeBase64(s)
	if !ok {
		return false
	}
	n, err := parseJSON(raw)
	return err == nil && find(n, "iv") != nil && find(n, "value") != nil && find(n, "mac") != nil
}

var (
	laravelJob   = regexp.MustCompile(`"job":\s*"((?:[^"\\]|\\.)+)"`)
	laravelNames = []*regexp.Regexp{
		regexp.MustCompile(`"displayName":\s*"((?:[^"\\]|\\.)+)"`),
		regexp.MustCompile(`"commandName":\s*"((?:[^"\\]|\\.)+)"`),
	}
)

// laravelName returns the job class of a Laravel payload, "" for other text.
// s may be cut, so it is searched instead of parsed.
func laravelName(s string) string {
	if !strings.HasPrefix(s, "{") || !strings.Contains(s, `"data":`) {
		return ""
	}
	text := func(re *regexp.Regexp) (v string) {
		if m := re.FindStringSubmatch(s); m != nil {
			_ = json.Unmarshal([]byte(`"`+m[1]+`"`), &v) // "" when it is not valid
		}
		return v
	}
	job := text(laravelJob)
	if job == "" {
		return ""
	}
	for _, re := range laravelNames {
		if v := text(re); v != "" {
			return v
		}
	}
	if laravelHandler.MatchString(job) {
		return job
	}
	return ""
}

// ---- PHP serialize ----

var phpStart = regexp.MustCompile(`^(?:[aOC]:\d+:|[sE]:\d+:"|[id]:-?[0-9.EINFA+-]+;|b:[01];|N;)`)

func looksPHP(s string) bool { return phpStart.MatchString(s) }

type phpParser struct {
	s   []byte
	pos int
}

func parsePHP(data []byte) (*node, error) {
	p := &phpParser{s: data}
	n, err := p.value(0)
	if err != nil {
		return nil, err
	}
	if p.pos != len(p.s) {
		return nil, fmt.Errorf("php: trailing data at %d", p.pos)
	}
	return n, nil
}

func (p *phpParser) errf(format string, a ...any) error {
	return fmt.Errorf("php at %d: %s", p.pos, fmt.Sprintf(format, a...))
}

func (p *phpParser) expect(c byte) error {
	if p.pos >= len(p.s) || p.s[p.pos] != c {
		return p.errf("expected %q", c)
	}
	p.pos++
	return nil
}

// until returns the text up to (not including) c and skips c.
func (p *phpParser) until(c byte) (string, error) {
	i := bytes.IndexByte(p.s[p.pos:], c)
	if i < 0 {
		return "", p.errf("missing %q", c)
	}
	v := string(p.s[p.pos : p.pos+i])
	p.pos += i + 1
	return v, nil
}

func (p *phpParser) int(end byte) (int, error) {
	v, err := p.until(end)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, p.errf("bad length %q", v)
	}
	return n, nil
}

// quoted reads `"<n bytes>"`.
func (p *phpParser) quoted(n int) (string, error) {
	if err := p.expect('"'); err != nil {
		return "", err
	}
	if n > len(p.s)-p.pos { // not p.pos+n: a huge n would overflow
		return "", p.errf("string runs past the end")
	}
	v := string(p.s[p.pos : p.pos+n])
	p.pos += n
	return v, p.expect('"')
}

func (p *phpParser) value(depth int) (*node, error) {
	if depth > 64 {
		return nil, p.errf("nested too deeply")
	}
	if p.pos+1 >= len(p.s) {
		return nil, p.errf("unexpected end")
	}
	t := p.s[p.pos]
	p.pos++
	if t == 'N' {
		return &node{kind: kNull}, p.expect(';')
	}
	if err := p.expect(':'); err != nil {
		return nil, err
	}
	switch t {
	case 'b':
		v, err := p.until(';')
		if err != nil || (v != "0" && v != "1") {
			return nil, p.errf("bad bool")
		}
		return &node{kind: kBool, str: map[string]string{"0": "false", "1": "true"}[v]}, nil
	case 'i', 'd':
		v, err := p.until(';')
		if err != nil {
			return nil, err
		}
		if _, err := strconv.ParseFloat(v, 64); err != nil && v != "INF" && v != "-INF" && v != "NAN" {
			return nil, p.errf("bad number %q", v)
		}
		return &node{kind: kNumber, str: v}, nil
	case 's':
		n, err := p.int(':')
		if err != nil {
			return nil, err
		}
		v, err := p.quoted(n)
		if err != nil {
			return nil, err
		}
		return &node{kind: kString, str: v}, p.expect(';')
	case 'E': // enum case: E:11:"Suit:Hearts";
		n, err := p.int(':')
		if err != nil {
			return nil, err
		}
		v, err := p.quoted(n)
		if err != nil {
			return nil, err
		}
		return &node{kind: kRaw, str: strings.Replace(v, ":", "::", 1)}, p.expect(';')
	case 'r', 'R':
		v, err := p.until(';')
		if err != nil {
			return nil, err
		}
		return &node{kind: kRaw, str: "&ref(" + v + ")"}, nil
	case 'a':
		count, err := p.int(':')
		if err != nil {
			return nil, err
		}
		if err := p.expect('{'); err != nil {
			return nil, err
		}
		pairs, list, err := p.members(count, depth, "")
		if err != nil {
			return nil, err
		}
		if list {
			n := &node{kind: kArray, items: []*node{}}
			for _, pr := range pairs {
				n.items = append(n.items, pr.val)
			}
			return n, nil
		}
		return &node{kind: kObject, pairs: pairs}, nil
	case 'O', 'C':
		n, err := p.int(':')
		if err != nil {
			return nil, err
		}
		class, err := p.quoted(n)
		if err != nil {
			return nil, err
		}
		if err := p.expect(':'); err != nil {
			return nil, err
		}
		count, err := p.int(':')
		if err != nil {
			return nil, err
		}
		if err := p.expect('{'); err != nil {
			return nil, err
		}
		if t == 'C' { // custom serialization: count bytes of opaque data
			if count >= len(p.s)-p.pos {
				return nil, p.errf("data runs past the end")
			}
			data := string(p.s[p.pos : p.pos+count])
			p.pos += count
			obj := &node{kind: kObject, str: class, pairs: []*pair{{key: "(serialized)", val: &node{kind: kString, str: data}}}}
			return obj, p.expect('}')
		}
		pairs, _, err := p.members(count, depth, class)
		if err != nil {
			return nil, err
		}
		return &node{kind: kObject, str: class, pairs: pairs}, nil
	}
	return nil, p.errf("unknown type %q", t)
}

// members reads count key/value pairs and the closing brace. list reports
// whether the keys are 0..count-1 (a PHP list).
func (p *phpParser) members(count, depth int, class string) ([]*pair, bool, error) {
	var pairs []*pair
	list := true
	for i := 0; i < count; i++ {
		k, err := p.value(depth + 1)
		if err != nil {
			return nil, false, err
		}
		if k.kind != kString && k.kind != kNumber {
			return nil, false, p.errf("bad key")
		}
		if k.kind != kNumber || k.str != strconv.Itoa(i) {
			list = false
		}
		v, err := p.value(depth + 1)
		if err != nil {
			return nil, false, err
		}
		pr := &pair{key: k.str, val: v}
		// Property names: "\0*\0name" is protected, "\0Class\0name" private.
		if class != "" && strings.HasPrefix(pr.key, "\x00") {
			if rest, ok := strings.CutPrefix(pr.key, "\x00*\x00"); ok {
				pr.key, pr.mark = rest, "protected"
			} else if i := strings.IndexByte(pr.key[1:], 0); i >= 0 {
				pr.key, pr.mark = pr.key[i+2:], "private"
			}
		}
		pairs = append(pairs, pr)
	}
	return pairs, list && count > 0, p.expect('}')
}

// ---- MessagePack ----

type mpParser struct {
	b   []byte
	pos int
}

func parseMsgpack(data []byte) (*node, error) {
	p := &mpParser{b: data}
	n, err := p.value(0)
	if err != nil {
		return nil, err
	}
	if p.pos != len(p.b) {
		return nil, errors.New("msgpack: trailing data")
	}
	return n, nil
}

var errShort = errors.New("msgpack: unexpected end")

func (p *mpParser) take(n int) ([]byte, error) {
	if n < 0 || p.pos+n > len(p.b) {
		return nil, errShort
	}
	v := p.b[p.pos : p.pos+n]
	p.pos += n
	return v, nil
}

func (p *mpParser) uint(n int) (uint64, error) {
	b, err := p.take(n)
	if err != nil {
		return 0, err
	}
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v, nil
}

func (p *mpParser) value(depth int) (*node, error) {
	if depth > 64 {
		return nil, errors.New("msgpack: nested too deeply")
	}
	tb, err := p.take(1)
	if err != nil {
		return nil, err
	}
	t := tb[0]
	switch {
	case t <= 0x7f:
		return &node{kind: kNumber, str: strconv.Itoa(int(t))}, nil
	case t >= 0xe0:
		return &node{kind: kNumber, str: strconv.Itoa(int(int8(t)))}, nil
	case t&0xf0 == 0x80:
		return p.mapN(int(t&0x0f), depth)
	case t&0xf0 == 0x90:
		return p.arrayN(int(t&0x0f), depth)
	case t&0xe0 == 0xa0:
		return p.str(int(t & 0x1f))
	}
	switch t {
	case 0xc0:
		return &node{kind: kNull}, nil
	case 0xc2:
		return &node{kind: kBool, str: "false"}, nil
	case 0xc3:
		return &node{kind: kBool, str: "true"}, nil
	case 0xc4, 0xc5, 0xc6:
		n, err := p.uint(1 << (t - 0xc4))
		if err != nil {
			return nil, err
		}
		b, err := p.take(int(n))
		return &node{kind: kBytes, bytes: b}, err
	case 0xc7, 0xc8, 0xc9:
		n, err := p.uint(1 << (t - 0xc7))
		if err != nil {
			return nil, err
		}
		return p.ext(int(n))
	case 0xca:
		v, err := p.uint(4)
		return &node{kind: kNumber, str: strconv.FormatFloat(float64(math.Float32frombits(uint32(v))), 'g', -1, 32)}, err
	case 0xcb:
		v, err := p.uint(8)
		return &node{kind: kNumber, str: strconv.FormatFloat(math.Float64frombits(v), 'g', -1, 64)}, err
	case 0xcc, 0xcd, 0xce, 0xcf:
		v, err := p.uint(1 << (t - 0xcc))
		return &node{kind: kNumber, str: strconv.FormatUint(v, 10)}, err
	case 0xd0, 0xd1, 0xd2, 0xd3:
		size := 1 << (t - 0xd0)
		v, err := p.uint(size)
		shift := 64 - 8*size
		return &node{kind: kNumber, str: strconv.FormatInt(int64(v<<shift)>>shift, 10)}, err
	case 0xd4, 0xd5, 0xd6, 0xd7, 0xd8:
		return p.ext(1 << (t - 0xd4))
	case 0xd9, 0xda, 0xdb:
		n, err := p.uint(1 << (t - 0xd9))
		if err != nil {
			return nil, err
		}
		return p.str(int(n))
	case 0xdc, 0xdd:
		n, err := p.uint(2 << (t - 0xdc))
		if err != nil {
			return nil, err
		}
		return p.arrayN(int(n), depth)
	case 0xde, 0xdf:
		n, err := p.uint(2 << (t - 0xde))
		if err != nil {
			return nil, err
		}
		return p.mapN(int(n), depth)
	}
	return nil, fmt.Errorf("msgpack: unused type byte 0x%02x", t)
}

func (p *mpParser) str(n int) (*node, error) {
	b, err := p.take(n)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(b) {
		return nil, errors.New("msgpack: string is not UTF-8")
	}
	return &node{kind: kString, str: string(b)}, nil
}

func (p *mpParser) ext(n int) (*node, error) {
	tb, err := p.take(1)
	if err != nil {
		return nil, err
	}
	b, err := p.take(n)
	if err != nil {
		return nil, err
	}
	typ := int8(tb[0])
	if typ == -1 { // timestamp
		var sec int64
		var nsec int64
		switch n {
		case 4:
			sec = int64(uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3]))
		case 8:
			v := uint64(0)
			for _, c := range b {
				v = v<<8 | uint64(c)
			}
			nsec, sec = int64(v>>34), int64(v&(1<<34-1))
		}
		return &node{kind: kRaw, str: fmt.Sprintf("timestamp(%d.%09d)", sec, nsec)}, nil
	}
	return &node{kind: kRaw, str: fmt.Sprintf("ext(%d, %s)", typ, shortHex(b))}, nil
}

func (p *mpParser) arrayN(n, depth int) (*node, error) {
	if n > len(p.b)-p.pos {
		return nil, errShort
	}
	out := &node{kind: kArray, items: make([]*node, 0, n)}
	for i := 0; i < n; i++ {
		v, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		out.items = append(out.items, v)
	}
	return out, nil
}

func (p *mpParser) mapN(n, depth int) (*node, error) {
	if 2*n > len(p.b)-p.pos {
		return nil, errShort
	}
	out := &node{kind: kObject}
	for i := 0; i < n; i++ {
		k, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		v, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		key := k.str
		if k.kind != kString && k.kind != kNumber && k.kind != kBool {
			key = render(k)
		}
		out.pairs = append(out.pairs, &pair{key: key, val: v})
	}
	return out, nil
}

// ---- Protobuf (wire format, no schema) ----

// parseProtobuf decodes the wire format into field numbers and values.
// Length-delimited fields are shown as nested messages, text or bytes,
// whichever fits.
func parseProtobuf(b []byte, depth int) (*node, error) {
	if len(b) == 0 || depth > 16 {
		return nil, errors.New("protobuf: empty or too deep")
	}
	out := &node{kind: kObject}
	for pos := 0; pos < len(b); {
		key, n := uvarint(b[pos:])
		if n <= 0 {
			return nil, errors.New("protobuf: bad key")
		}
		pos += n
		field, wt := key>>3, key&7
		if field == 0 || field > 1<<29-1 {
			return nil, errors.New("protobuf: bad field number")
		}
		var v *node
		switch wt {
		case 0:
			x, n := uvarint(b[pos:])
			if n <= 0 {
				return nil, errors.New("protobuf: bad varint")
			}
			pos += n
			v = &node{kind: kNumber, str: strconv.FormatUint(x, 10)}
		case 1:
			if pos+8 > len(b) {
				return nil, errShort
			}
			x := uint64(0)
			for i := 7; i >= 0; i-- {
				x = x<<8 | uint64(b[pos+i])
			}
			pos += 8
			v = &node{kind: kRaw, str: fmt.Sprintf("0x%016x /* double %g */", x, math.Float64frombits(x))}
		case 5:
			if pos+4 > len(b) {
				return nil, errShort
			}
			x := uint32(b[pos]) | uint32(b[pos+1])<<8 | uint32(b[pos+2])<<16 | uint32(b[pos+3])<<24
			pos += 4
			v = &node{kind: kRaw, str: fmt.Sprintf("0x%08x /* float %g */", x, math.Float32frombits(x))}
		case 2:
			l, n := uvarint(b[pos:])
			if n <= 0 || l > uint64(len(b)-pos-n) {
				return nil, errors.New("protobuf: bad length")
			}
			pos += n
			data := b[pos : pos+int(l)]
			pos += int(l)
			if utf8.Valid(data) && printable(string(data)) {
				v = &node{kind: kString, str: string(data)}
			} else if m, err := parseProtobuf(data, depth+1); err == nil {
				v = m
			} else {
				v = &node{kind: kBytes, bytes: data}
			}
		default:
			return nil, errors.New("protobuf: unsupported wire type")
		}
		out.pairs = append(out.pairs, &pair{key: strconv.FormatUint(field, 10), val: v})
	}
	return out, nil
}

func uvarint(b []byte) (uint64, int) {
	var x uint64
	for i, c := range b {
		if i == 10 {
			return 0, -1
		}
		x |= uint64(c&0x7f) << (7 * i)
		if c < 0x80 {
			return x, i + 1
		}
	}
	return 0, 0
}

// ---- XML, forms, Base64 ----

// prettyXML re-indents an XML document; it fails on anything that is not
// well-formed XML.
func prettyXML(data []byte) (string, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	var out bytes.Buffer
	enc := xml.NewEncoder(&out)
	enc.Indent("", "  ")
	elements := 0
	for {
		tok, err := dec.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.CharData:
			if len(bytes.TrimSpace(t)) == 0 {
				continue
			}
			tok = xml.CharData(bytes.TrimSpace(t))
		case xml.StartElement:
			elements++
		case xml.ProcInst:
			// The encoder does not break the line after <?xml ...?>.
			if err := enc.EncodeToken(xml.CopyToken(tok)); err != nil {
				return "", err
			}
			if err := enc.Flush(); err != nil {
				return "", err
			}
			out.WriteByte('\n')
			continue
		}
		if err := enc.EncodeToken(xml.CopyToken(tok)); err != nil {
			return "", err
		}
	}
	if err := enc.Flush(); err != nil {
		return "", err
	}
	if elements == 0 {
		return "", errors.New("no XML elements")
	}
	return out.String(), nil
}

var formKey = regexp.MustCompile(`^[A-Za-z0-9_.\-\[\]%]+$`)

// parseForm recognizes application/x-www-form-urlencoded data such as
// "a=1&b=x%20y".
func parseForm(s string) (*node, bool) {
	if !strings.Contains(s, "=") || strings.ContainsAny(s, " \n\t") || len(s) < 3 {
		return nil, false
	}
	vals, err := url.ParseQuery(s)
	if err != nil || len(vals) == 0 {
		return nil, false
	}
	parts := strings.Split(s, "&")
	out := &node{kind: kObject}
	for _, part := range parts {
		k, v, _ := strings.Cut(part, "=")
		// "key=" alone, or "==" at the end, is more likely padded Base64.
		if !formKey.MatchString(k) || strings.Contains(v, "=") || (len(parts) == 1 && v == "") {
			return nil, false
		}
		dk, err1 := url.QueryUnescape(k)
		dv, err2 := url.QueryUnescape(v)
		if err1 != nil || err2 != nil {
			return nil, false
		}
		out.pairs = append(out.pairs, &pair{key: dk, val: &node{kind: kString, str: dv}})
	}
	return out, true
}

var b64chars = regexp.MustCompile(`^[A-Za-z0-9+/_-]+={0,2}$`)

// decodeBase64 decodes standard or URL-safe Base64 (with or without padding).
// Short strings and plain words are not treated as Base64.
func decodeBase64(s string) ([]byte, bool) {
	s = strings.TrimSpace(s)
	if len(s) < 12 || !b64chars.MatchString(s) {
		return nil, false
	}
	hasUpper, hasLower, hasDigitOrSym := false, false, false
	for _, r := range s {
		switch {
		case unicode.IsUpper(r):
			hasUpper = true
		case unicode.IsLower(r):
			hasLower = true
		default:
			hasDigitOrSym = true
		}
	}
	if !(hasUpper && hasLower) && !hasDigitOrSym {
		return nil, false
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil && len(b) > 0 {
			return b, true
		}
	}
	return nil, false
}

// printable reports whether s is mostly text (few control characters).
func printable(s string) bool {
	if s == "" {
		return false
	}
	bad := 0
	for _, r := range s {
		if r == utf8.RuneError || (r < 0x20 && r != '\n' && r != '\r' && r != '\t') || r == 0x7f {
			bad++
		}
	}
	return bad == 0
}

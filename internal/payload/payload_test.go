package payload

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"encoding/base64"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func kinds(r Result) string {
	var k []string
	for _, v := range r.Views {
		k = append(k, strings.Join(append(append([]string{}, v.Layers...), v.Kind), ">"))
	}
	return strings.Join(k, ",")
}

func view(t *testing.T, r Result, kind string) View {
	t.Helper()
	for _, v := range r.Views {
		if v.Kind == kind {
			return v
		}
	}
	t.Fatalf("no %s view in %s", kind, kinds(r))
	return View{}
}

func gz(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

func TestJSON(t *testing.T) {
	r := Decode([]byte(`{"b":1,"a":"x","nested":"{\"id\":7}","n":1.50}`))
	if kinds(r) != "json,jsonRaw,text,hex" {
		t.Fatalf("views = %s", kinds(r))
	}
	j := view(t, r, "json").Text
	// Key order and number text are kept; the nested JSON string is expanded.
	if !strings.Contains(j, `"b": 1,`) || strings.Index(j, `"b"`) > strings.Index(j, `"a"`) ||
		!strings.Contains(j, `"n": 1.50`) || !strings.Contains(j, `/* JSON */ {`) || !strings.Contains(j, `"id": 7`) {
		t.Fatalf("json view:\n%s", j)
	}
	if raw := view(t, r, "jsonRaw").Text; !strings.Contains(raw, `"nested": "{\"id\":7}"`) {
		t.Fatalf("raw view:\n%s", raw)
	}
	if kinds(Decode([]byte(`[1, 2]`))) != "json,text,hex" {
		t.Fatal("plain JSON array must have a single JSON view")
	}
	if kinds(Decode([]byte(`{"a":1} trailing`))) != "text,hex" {
		t.Fatal("invalid JSON must be shown as text")
	}
}

const laravelCommand = `O:20:"App\Jobs\SendWelcome":3:{s:4:"user";O:45:"Illuminate\Contracts\Database\ModelIdentifier":2:{s:5:"class";s:15:"App\Models\User";s:2:"id";i:42;}s:8:"` + "\x00*\x00" + `tries";i:3;s:28:"` + "\x00App\\Jobs\\SendWelcome\x00" + `secret";N;}`

func TestLaravel(t *testing.T) {
	cmd := strings.ReplaceAll(strings.ReplaceAll(laravelCommand, `\`, `\\`), "\x00", `\u0000`)
	body := `{"uuid":"9b1c","displayName":"App\\Jobs\\SendWelcome","job":"Illuminate\\Queue\\CallQueuedHandler@call","maxTries":null,"timeout":null,"data":{"commandName":"App\\Jobs\\SendWelcome","command":"` + strings.ReplaceAll(cmd, `"`, `\"`) + `"}}`
	r := Decode([]byte(body))
	if !strings.HasPrefix(kinds(r), "laravel,json,jsonRaw,") {
		t.Fatalf("views = %s", kinds(r))
	}
	s := view(t, r, "laravel").Text
	for _, want := range []string{`displayName   "App\\Jobs\\SendWelcome"`, `App\Jobs\SendWelcome {`, `"class": "App\\Models\\User"`, `"id": 42`, `protected "tries": 3`, `private "secret": null`} {
		if !strings.Contains(s, want) {
			t.Errorf("laravel view lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "maxTries") {
		t.Error("null fields should be left out of the summary")
	}
}

func TestLaravelVariants(t *testing.T) {
	const handler = `"job":"Illuminate\\Queue\\CallQueuedHandler@call"`
	encrypted := base64.StdEncoding.EncodeToString([]byte(`{"iv":"AAAA","value":"BBBB","mac":"cc","tag":""}`))
	for _, c := range []struct{ name, body, want, preview string }{
		{"encrypted", `{"displayName":"App\\Jobs\\Secret",` + handler + `,"data":{"commandName":"App\\Jobs\\Secret","command":"` + encrypted + `"}}`, "<encrypted (ShouldBeEncrypted)", `App\Jobs\Secret  {`},
		{"own Base64 command", `{"displayName":"X",` + handler + `,"data":{"command":"AAECAwQFBgcICQoLDA0ODw=="}}`, "<16 bytes, Base64: 0001", "X  {"},
		{"5.0-5.3: no displayName", `{` + handler + `,"data":{"commandName":"App\\Jobs\\Old","command":"O:12:\"App\\Jobs\\Old\":0:{}"}}`, `App\Jobs\Old {}`, `App\Jobs\Old  {`},
		{"Queue::push with data", `{"displayName":"App\\Jobs\\Old","job":"App\\Jobs\\Old@fire","data":{"id":12345678901234567890}}`, `"id": 12345678901234567890`, `App\Jobs\Old  {`},
		{"Laravel 4", `{"job":"SendEmail@fire","data":{"to":"a@b.c"}}`, `"to": "a@b.c"`, "SendEmail@fire  {"},
		{"data.command that is no text", `{"displayName":"X","job":"X","data":{"command":{"a":1}}}`, `"a": 1`, "X  {"},
	} {
		r := Decode([]byte(c.body))
		if r.Views[0].Kind != "laravel" || !strings.Contains(r.Views[0].Text, c.want) {
			t.Errorf("%s: %s\n%s", c.name, kinds(r), r.Views[0].Text)
		}
		if p := Preview([]byte(c.body), 200); !strings.HasPrefix(p, c.preview) {
			t.Errorf("%s: preview %q", c.name, p)
		}
	}
	// The list reads only the start of large bodies.
	if p := Preview([]byte(`{"uuid":"u","displayName":"App\\Jobs\\Big",`+handler+`,"data":{"commandName":"App\\Jo`), 12); p != `App\Jobs\Big…` {
		t.Errorf("cut preview %q", p)
	}
	for _, other := range []string{
		`{"version":1,"task_id":"mail-delivery-11","name":"mail.send","payload":{"delivery_id":11,"site_id":2}}`,
		`{"job":"send","data":{"id":1}}`,
		`{"job":"ops@example.com","data":{"id":1}}`,
		`{"displayName":"x","data":{}}`,
	} {
		if r := Decode([]byte(other)); r.Views[0].Kind != "json" {
			t.Errorf("%s: %s", other, kinds(r))
		}
		if p := Preview([]byte(other), 500); p != other {
			t.Errorf("preview %q", p)
		}
	}
}

func TestPHP(t *testing.T) {
	r := Decode([]byte(`a:3:{i:0;s:3:"a"b";i:1;b:1;i:2;d:0.5;}`))
	if kinds(r) != "php,text,hex" || !strings.Contains(r.Views[0].Text, `"a\"b"`) || !strings.HasPrefix(r.Views[0].Text, "[") {
		t.Fatalf("views = %s\n%s", kinds(r), r.Views[0].Text)
	}
	r = Decode([]byte(`a:2:{s:4:"name";s:6:"张三";s:4:"tags";a:0:{}}`)) // lengths in bytes
	if !strings.Contains(r.Views[0].Text, `"name": "张三"`) {
		t.Fatalf("php map:\n%s", r.Views[0].Text)
	}
	for _, bad := range []string{`s:5:"abc";`, `a:1:{i:0;}`, `i:1;x`, `O:3:"Foo":1:{s:1:"a";i:1;`} {
		if _, err := parsePHP([]byte(bad)); err == nil {
			t.Errorf("parsePHP(%q) must fail", bad)
		}
	}
}

func TestCompressionAndBase64(t *testing.T) {
	js := []byte(`{"event":"signup","id":1}`)
	if k := kinds(Decode(gz(js))); k != "gzip>json,gzip>text,hex" {
		t.Fatalf("gzip: %s", k)
	}
	var zb bytes.Buffer
	zw := zlib.NewWriter(&zb)
	zw.Write(js)
	zw.Close()
	if k := kinds(Decode(zb.Bytes())); k != "zlib>json,zlib>text,hex" {
		t.Fatalf("zlib: %s", k)
	}
	b64 := base64.StdEncoding.EncodeToString(gz(js))
	if k := kinds(Decode([]byte(b64))); k != "base64>gzip>json,base64>gzip>text,hex" {
		t.Fatalf("base64(gzip): %s", k)
	}
	if k := kinds(Decode([]byte(base64.URLEncoding.EncodeToString(js)))); k != "base64>json,base64>text,hex" {
		t.Fatalf("base64url: %s", k)
	}
	// Words that happen to be valid Base64 stay text.
	for _, w := range []string{"SendWelcomeEmail", "ProcessPodcastJob", "hello world"} {
		if k := kinds(Decode([]byte(w))); k != "text,hex" {
			t.Errorf("%q: %s", w, k)
		}
	}
	// Base64 of plain text: the text first, then the decoded text.
	if k := kinds(Decode([]byte(base64.StdEncoding.EncodeToString([]byte("plain text message"))))); k != "text,base64>text,hex" {
		t.Errorf("base64 text: %s", k)
	}
	// A compression bomb is not inflated beyond the limit.
	bomb := gz(make([]byte, maxInflated+10))
	if k := kinds(Decode(bomb)); strings.Contains(k, "gzip>") {
		t.Errorf("bomb: %s", k)
	}
}

func TestBinaryFormats(t *testing.T) {
	// {"a": 1, "b": [true, nil], "s": "x"} in MessagePack.
	mp := []byte{0x83, 0xa1, 'a', 0x01, 0xa1, 'b', 0x92, 0xc3, 0xc0, 0xa1, 's', 0xa1, 'x'}
	r := Decode(mp)
	if r.Views[0].Kind != "msgpack" || !strings.Contains(r.Views[0].Text, `"b": [`) {
		t.Fatalf("msgpack: %s\n%s", kinds(r), r.Views[0].Text)
	}
	// field 1 = 150, field 2 = "testing", field 3 = {1: 1}
	pb := []byte{0x08, 0x96, 0x01, 0x12, 0x07, 't', 'e', 's', 't', 'i', 'n', 'g', 0x1a, 0x02, 0x08, 0x01}
	r = Decode(pb)
	v := view(t, r, "protobuf")
	if !strings.Contains(v.Text, `"1": 150`) || !strings.Contains(v.Text, `"2": "testing"`) || !strings.Contains(v.Text, `"3": {`) {
		t.Fatalf("protobuf:\n%s", v.Text)
	}
	gbk, _ := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("订单已支付：订单号 1024"))
	r = Decode(gbk)
	if r.Views[0].Kind != "text" || r.Views[0].Note != "GB18030" || r.Views[0].Text != "订单已支付：订单号 1024" {
		t.Fatalf("gb18030: %s %+v", kinds(r), r.Views[0])
	}
	if r := Decode([]byte("\x80\x04\x95\x10\x00\x00\x00\x00\x00\x00\x00}\x94.")); r.Format != "Python pickle" {
		t.Fatalf("pickle: %+v", r)
	}
	if r := Decode([]byte{0xac, 0xed, 0x00, 0x05, 0x73, 0x72}); r.Format != "Java serialization" || kinds(r) != "hex" {
		t.Fatalf("java: %+v", r)
	}
}

func TestXMLFormText(t *testing.T) {
	r := Decode([]byte(`<order id="1"><item>a</item><item>b</item></order>`))
	if kinds(r) != "xml,text,hex" || !strings.Contains(r.Views[0].Text, "\n  <item>a</item>") {
		t.Fatalf("xml: %s\n%s", kinds(r), r.Views[0].Text)
	}
	r = Decode([]byte(`<?xml version="1.0"?><a><b>1</b></a>`))
	if !strings.HasPrefix(r.Views[0].Text, "<?xml version=\"1.0\"?>\n<a>\n  <b>1</b>") {
		t.Fatalf("xml declaration:\n%s", r.Views[0].Text)
	}
	if k := kinds(Decode([]byte(`<not xml`))); k != "text,hex" {
		t.Fatalf("broken xml: %s", k)
	}
	r = Decode([]byte(`order_id=42&email=a%40b.com&items%5B%5D=x`))
	if r.Views[0].Kind != "form" || !strings.Contains(r.Views[0].Text, `"email": "a@b.com"`) || !strings.Contains(r.Views[0].Text, `"items[]": "x"`) {
		t.Fatalf("form: %s\n%s", kinds(r), r.Views[0].Text)
	}
	if k := kinds(Decode([]byte("a = b"))); k != "text,hex" {
		t.Fatalf("text with '=': %s", k)
	}
	if k := kinds(Decode(nil)); k != "hex" {
		t.Fatalf("empty body: %s", k)
	}
}

func TestPreviewAndHex(t *testing.T) {
	if p := Preview([]byte("line one\n  line two"), 100); p != "line one line two" {
		t.Fatal(p)
	}
	if p := Preview([]byte("你好世界你好"), 3); p != "你好世…" {
		t.Fatal(p)
	}
	cut := []byte("价格")[:5] // cut inside the second character
	if p := Preview(cut, 10); p != "价" {
		t.Fatalf("cut preview = %q", p)
	}
	if p := Preview([]byte{0, 1, 2, 0xff}, 30); p != "0x00 01 02 ff" {
		t.Fatal(p)
	}
	h := hexDump([]byte("0123456789abcdefXY"))
	if !strings.HasPrefix(h, "00000000  30 31 32 33 34 35 36 37  38 39") || !strings.Contains(h, "|0123456789abcdef|\n00000010  58 59") {
		t.Fatalf("hex:\n%s", h)
	}
}

func TestLargeBodiesAreCut(t *testing.T) {
	big := []byte(`{"data":"` + strings.Repeat("é", 2<<20) + `"}`) // about 4 MB of JSON
	r := Decode(big)
	if r.Size != len(big) {
		t.Fatalf("size = %d", r.Size)
	}
	for _, v := range r.Views {
		if len(v.Text) > maxViewText || !utf8.ValidString(v.Text) || !v.Truncated {
			t.Fatalf("%s view: %d bytes, truncated=%v, utf8=%v", v.Kind, len(v.Text), v.Truncated, utf8.ValidString(v.Text))
		}
	}
	if r := Decode([]byte(`{"a":1}`)); r.Views[0].Truncated {
		t.Fatal("small bodies are not cut")
	}
}

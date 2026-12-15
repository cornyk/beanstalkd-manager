package payload

import (
	"strings"
	"testing"
)

// compact drops the layout of rendered values.
func compact(s string) string { return strings.Join(strings.Fields(s), " ") }

func TestMsgpackTypes(t *testing.T) {
	long := strings.Repeat("y", 40)
	for in, want := range map[string]string{
		"\x7f":                                 "127",
		"\xff":                                 "-1",
		"\xc0":                                 "null",
		"\xc2":                                 "false",
		"\xc3":                                 "true",
		"\xc4\x02\x01\xff":                     "<2 bytes: 01ff>",
		"\xc5\x00\x01\xfe":                     "<1 bytes: fe>",
		"\xc6\x00\x00\x00\x01\xfe":             "<1 bytes: fe>",
		"\xca\x3f\xc0\x00\x00":                 "1.5",
		"\xcb\x3f\xf8\x00\x00\x00\x00\x00\x00": "1.5",
		"\xcc\xff":                             "255",
		"\xcd\x01\x00":                         "256",
		"\xce\xff\xff\xff\xff":                 "4294967295",
		"\xcf\xff\xff\xff\xff\xff\xff\xff\xff": "18446744073709551615",
		"\xd0\x80":                             "-128",
		"\xd1\xff\x00":                         "-256",
		"\xd2\x80\x00\x00\x00":                 "-2147483648",
		"\xd3\x80\x00\x00\x00\x00\x00\x00\x00": "-9223372036854775808",
		"\xd4\x05\xaa":                         "ext(5, aa)",
		"\xc7\x03\x05abc":                      "ext(5, 616263)",
		"\xc8\x00\x01\x05a":                    "ext(5, 61)",
		"\xc9\x00\x00\x00\x01\x05a":            "ext(5, 61)",
		"\xd6\xff\x00\x00\x00\x0a":             "timestamp(10.000000000)",
		"\xd7\xff\x00\x00\x00\x04\x00\x00\x00\x0a": "timestamp(10.000000001)",
		"\xd9\x28" + long:                          `"` + long + `"`,
		"\xda\x00\x28" + long:                      `"` + long + `"`,
		"\xdb\x00\x00\x00\x28" + long:              `"` + long + `"`,
		"\x92\x01\xa1a":                            `[ 1, "a" ]`,
		"\xdc\x00\x01\x01":                         "[ 1 ]",
		"\xdd\x00\x00\x00\x01\x01":                 "[ 1 ]",
		"\x90":                                     "[]",
		"\x80":                                     "{}",
		"\xde\x00\x01\x01\x02":                     `{ "1": 2 }`,
		"\xdf\x00\x00\x00\x01\xc3\x02":             `{ "true": 2 }`,
		"\x81\x91\x01\x02":                         `{ "[\n 1\n]": 2 }`,
	} {
		n, err := parseMsgpack([]byte(in))
		if err != nil {
			t.Errorf("% x: %v", in, err)
			continue
		}
		if got := compact(strings.ReplaceAll(render(n), `\n  `, `\n `)); got != want {
			t.Errorf("% x = %s, want %s", in, got, want)
		}
		// Every shorter version of it is refused, without a panic.
		for i := range len(in) {
			if _, err := parseMsgpack([]byte(in[:i])); err == nil {
				t.Errorf("% x (cut) must be refused", in[:i])
			}
		}
	}
	for name, in := range map[string]string{
		"unused type":    "\xc1",
		"trailing data":  "\x01\x02",
		"not UTF-8":      "\xa1\xff",
		"too deep":       strings.Repeat("\x91", 70) + "\x01",
		"too many items": "\xdd\xff\xff\xff\xff\x01",
		"too many pairs": "\xdf\xff\xff\xff\xff\x01",
		"bad key":        "\x81\xc1\x01",
	} {
		if n, err := parseMsgpack([]byte(in)); err == nil {
			t.Errorf("%s: %s", name, render(n))
		}
	}
}

func TestPHPTypes(t *testing.T) {
	for in, want := range map[string]string{
		`N;`:                     "null",
		`b:0;`:                   "false",
		`b:1;`:                   "true",
		`i:-5;`:                  "-5",
		`d:1.5E+25;`:             "1.5E+25",
		`d:-INF;`:                "-INF",
		`s:3:"a"b";`:             `"a\"b"`,
		`E:11:"Suit:Hearts";`:    "Suit::Hearts",
		`a:0:{}`:                 "{}",
		`a:2:{i:0;i:7;i:1;i:8;}`: "[ 7, 8 ]",
		`a:2:{i:1;i:7;i:0;i:8;}`: `{ "1": 7, "0": 8 }`,
		`a:2:{i:0;i:1;i:1;R:2;}`: "[ 1, &ref(2) ]",
		`C:3:"Foo":5:{a;b{c}`:    `Foo { "(serialized)": "a;b{c" }`,
		`O:3:"Foo":0:{}`:         "Foo {}",
		"O:1:\"A\":3:{s:1:\"p\";i:1;s:4:\"\x00*\x00q\";i:2;s:4:\"\x00A\x00r\";i:3;}": `A { "p": 1, protected "q": 2, private "r": 3 }`,
	} {
		n, err := parsePHP([]byte(in))
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if got := compact(render(n)); got != want {
			t.Errorf("%q = %s, want %s", in, got, want)
		}
		for i := range len(in) {
			if _, err := parsePHP([]byte(in[:i])); err == nil {
				t.Errorf("%q (cut) must be refused", in[:i])
			}
		}
	}
	for _, in := range []string{
		`b:2;`, `i:x;`, `s:-1:"";`, `s:x:"";`, `s:9:"abc";`, `s:3:abc;`, `x:1;`, `i:1;i:2;`, `a:1:{N;i:1;}`, `a:1:i:0;`,
		`O:3:"Foo";`, `O:3:"Foo":x:{}`, `O:3:"Foo":1:i`, `O:9:"Foo":0:{}`, `C:3:"Foo":99:{}`, `E:9:"a";`, `a:x:{}`,
		// Lengths so large that adding them to the position overflows.
		`s:9223372036854775807:"abc";`, `C:3:"Foo":9223372036854775807:{}`, `O:9223372036854775807:"Foo":0:{}`,
		strings.Repeat(`a:1:{i:0;`, 70),
	} {
		if n, err := parsePHP([]byte(in)); err == nil {
			t.Errorf("%.40q must be refused, got %s", in, render(n))
		}
		Decode([]byte(in)) // must not panic either
	}
}

func TestProtobufTypes(t *testing.T) {
	in := "\x09\x00\x00\x00\x00\x00\x00\xf8\x3f" + "\x15\x00\x00\xc0\x3f" + "\x1a\x02\xff\xfe"
	n, err := parseProtobuf([]byte(in), 0)
	if err != nil {
		t.Fatal(err)
	}
	want := `{ "1": 0x3ff8000000000000 /* double 1.5 */, "2": 0x3fc00000 /* float 1.5 */, "3": <2 bytes: fffe> }`
	if got := compact(render(n)); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	for name, in := range map[string]string{
		"empty": "", "key": "\xff", "field 0": "\x00\x01", "varint": "\x08\xff", "double": "\x09\x00", "float": "\x0d\x00",
		"length": "\x0a\x05a", "wire type": "\x0b", "varint too long": "\x08" + strings.Repeat("\xff", 11),
	} {
		if _, err := parseProtobuf([]byte(in), 0); err == nil {
			t.Errorf("%s must be refused", name)
		}
	}
}

func TestBinaryFormatNames(t *testing.T) {
	for in, want := range map[string]string{
		"\x28\xb5\x2f\xfd\x00": "zstd", "\x04\x22\x4d\x18\x00": "LZ4", "\xffsNaPpY": "Snappy",
		"Obj\x01\x00": "Avro", "\x04\x08\x5b\x00": "Ruby Marshal", "\x80\x04.": "Python pickle", "plain": "",
	} {
		if got := binaryFormat([]byte(in)); got != want {
			t.Errorf("% x = %q, want %q", in, got, want)
		}
	}
}

// Formats inside other formats: JSON and PHP inside strings and bytes.
func TestNested(t *testing.T) {
	r := Decode([]byte("\x82\xa1j\xc4\x07{\"a\":1}\xa1l\x91\xa8a:0:{}xx"))
	if v := view(t, r, "msgpack"); !strings.Contains(compact(v.Text), `{ "a": 1 }`) {
		t.Errorf("JSON inside bytes:\n%s", v.Text)
	}
	r = Decode([]byte(`{"data":"O:3:\"Foo\":1:{s:1:\"x\";i:1;}","list":["{\"b\":[]}"]}`))
	if got := compact(view(t, r, "json").Text); got == "" {
		t.Error("no JSON view")
	}
}

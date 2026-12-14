// Command seed fills a beanstalkd server with sample jobs in many body formats,
// for screenshots and manual testing (see scripts/gui-smoke.sh).
//
//	go run ./tools/seed <host:port> [-hold <seconds>]
//
// With -hold it then reserves a few jobs and keeps them reserved for that long,
// like busy workers, so that the "reserved" state shows up.
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"flag"
	"fmt"
	"log"
	"net"
	"strings"
	"time"

	"golang.org/x/text/encoding/simplifiedchinese"

	"github.com/cornyk/beanstalkd-manager/internal/beanstalk"
)

func main() {
	hold := flag.Int("hold", 0, "reserve a few jobs and hold them for this many seconds")
	flag.Parse()
	addr := flag.Arg(0)
	if addr == "" {
		log.Fatal("usage: seed <host:port> [-hold seconds]")
	}
	ctx := context.Background()
	dial := func() *beanstalk.Conn {
		nc, err := net.Dial("tcp", addr)
		if err != nil {
			log.Fatal(err)
		}
		return beanstalk.NewConn(nc)
	}
	c := dial()
	put := func(tube string, pri, delay uint32, body []byte) uint64 {
		id, _, err := c.Put(ctx, tube, pri, delay, 120, body)
		if err != nil {
			log.Fatalf("put %s: %v", tube, err)
		}
		return id
	}
	bury := func(id uint64) {
		if err := c.BuryJob(ctx, id); err != nil {
			log.Fatalf("bury %d: %v", id, err)
		}
	}

	// emails: Laravel queue jobs; a few failed ones are buried.
	for i := 1; i <= 24; i++ {
		id := put("emails", 1024, 0, laravel("App\\Jobs\\SendWelcomeEmail", i, fmt.Sprintf("user%d@example.com", i)))
		if i%8 == 0 {
			bury(id)
		}
	}
	put("emails", 10, 0, laravel("App\\Jobs\\SendPasswordReset", 77, "ops@example.com"))

	// orders: JSON with a nested JSON string; some delayed (retries).
	for i := 1; i <= 40; i++ {
		body := fmt.Sprintf(`{"event":"order.paid","order_id":%d,"amount":%d.%02d,"currency":"CNY","items":[{"sku":"SKU-%03d","qty":%d}],"meta":"{\"source\":\"app\",\"version\":\"3.2.%d\"}"}`,
			100230+i, 20+i*7, i%100, i, 1+i%3, i%5)
		var delay uint32
		if i%6 == 0 {
			delay = uint32(300 + i*30)
		}
		put("orders", 1024, delay, []byte(body))
	}

	// reports: gzip + Base64 JSON, and MessagePack.
	for i := 1; i <= 6; i++ {
		js := fmt.Sprintf(`{"report":"daily-sales","date":"2026-12-%02d","shops":[1,2,3],"format":"xlsx"}`, i)
		put("reports", 2048, 0, []byte(base64.StdEncoding.EncodeToString(gz([]byte(js)))))
	}
	put("reports", 2048, 0, msgpack())

	// legacy: PHP serialize, GBK text, XML, form data.
	put("legacy", 1024, 0, []byte(`a:3:{s:6:"action";s:12:"sync_members";s:4:"shop";i:42;s:5:"since";s:19:"2026-12-01 00:00:00";}`))
	gbk, _ := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("订单 100231 已发货，快递单号 SF1234567890"))
	put("legacy", 1024, 0, gbk)
	put("legacy", 1024, 0, []byte(`<?xml version="1.0"?><notify><type>refund</type><order id="100240"/><amount currency="CNY">88.00</amount></notify>`))
	put("legacy", 1024, 0, []byte(`action=resize&image=uploads%2F2026%2Fcat.jpg&width=640&height=480`))
	bury(put("legacy", 1024, 0, []byte("\x80\x04\x95\x15\x00\x00\x00\x00\x00\x00\x00}\x94\x8c\x04task\x94\x8c\x05email\x94s.")))

	// thumbnails: Protobuf without schema.
	for i := 0; i < 5; i++ {
		put("thumbnails", 1024, 0, []byte{0x08, byte(150 + i), 0x01, 0x12, 0x0b, 'c', 'a', 't', '-', '0', byte('1' + i), '.', 'j', 'p', 'e', 'g', 0x1a, 0x04, 0x08, 0x80, 0x05, 0x10})
	}

	// exports: large jobs (the test server allows up to 8 MB).
	for i := 0; i < 8; i++ {
		put("exports", 1024, 0, []byte(fmt.Sprintf(`{"export":%d,"rows":"%s"}`, i, strings.Repeat("0123456789", 70_000))))
	}
	put("exports", 1024, 0, []byte(`{"export":"full","rows":"`+strings.Repeat("abcdefghij", 150_000)+`"}`))

	// default: plain text.
	put("default", 1024, 0, []byte("hello from the seed tool"))

	if err := c.PauseTube(ctx, "reports", 3600); err != nil {
		log.Fatal(err)
	}
	if err := c.Use(ctx, "default"); err != nil {
		log.Fatal(err)
	}
	log.Printf("seeded %s", addr)

	if *hold > 0 {
		w := dial()
		w.Watch(ctx, "orders")
		w.Ignore(ctx, "default")
		for i := 0; i < 3; i++ {
			if _, err := w.Reserve(ctx, 1); err != nil {
				log.Fatal(err)
			}
		}
		log.Printf("holding 3 reserved jobs for %ds", *hold)
		time.Sleep(time.Duration(*hold) * time.Second)
	}
}

func laravel(class string, userID int, email string) []byte {
	cmd := fmt.Sprintf(`O:%d:"%s":3:{s:4:"user";O:45:"Illuminate\Contracts\Database\ModelIdentifier":2:{s:5:"class";s:15:"App\Models\User";s:2:"id";i:%d;}s:5:"email";s:%d:"%s";s:5:"queue";s:6:"emails";}`,
		len(class), class, userID, len(email), email)
	esc := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace
	return []byte(fmt.Sprintf(`{"uuid":"9b1c%04d-2f4e-4b8a-9d61-0c3e5f7a8b%02d","displayName":"%s","job":"Illuminate\\Queue\\CallQueuedHandler@call","maxTries":3,"maxExceptions":null,"failOnTimeout":false,"backoff":null,"timeout":120,"retryUntil":null,"data":{"commandName":"%s","command":"%s"}}`,
		userID, userID%100, esc(class), esc(class), esc(cmd)))
}

func gz(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

// msgpack encodes {"task": "rebuild-index", "shard": 3, "force": true, "tags": ["nightly", "search"]}.
func msgpack() []byte {
	b := []byte{0x84}
	str := func(s string) { b = append(b, 0xa0|byte(len(s))); b = append(b, s...) }
	str("task")
	str("rebuild-index")
	str("shard")
	b = append(b, 0x03)
	str("force")
	b = append(b, 0xc3)
	str("tags")
	b = append(b, 0x92)
	str("nightly")
	str("search")
	return b
}

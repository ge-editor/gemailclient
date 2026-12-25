package smtp

import (
	"io"
	"os"
	"strings"
	"testing"

	_ "github.com/emersion/go-message/charset"
	gomail "github.com/emersion/go-message/mail"
	"golang.org/x/text/encoding/japanese"

	"github.com/ge-editor/gemailclient/mailcore"
)

func readBack(t *testing.T, raw []byte) (subject, from, body, ctype, cte string) {
	t.Helper()
	r, err := gomail.CreateReader(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	subject, _ = r.Header.Subject()
	if l, err := r.Header.AddressList("From"); err == nil && len(l) == 1 {
		from = l[0].Name
	}
	p, err := r.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	ctype, cte = p.Header.Get("Content-Type"), p.Header.Get("Content-Transfer-Encoding")
	b, _ := io.ReadAll(p.Body) // go-message は charset を UTF-8 に直す（mime/charset を読み込んだとき）
	return subject, from, string(b), ctype, cte
}

func TestSendCharsetISO2022JP(t *testing.T) {
	d := mailcore.Draft{From: mailcore.Address{Name: "山田 太郎", Address: "yamada@example.jp"},
		To: []mailcore.Address{{Name: "佐藤", Address: "sato@example.jp"}}, Subject: "会議の資料について（第２回）",
		Body: "お世話になっております。\n資料を送ります。\n"}
	b, err := BuildMessage(d, BuildOptions{MessageID: "x@example.jp", Charset: CharsetISO2022JP})
	if err != nil {
		t.Fatal(err)
	}
	raw := string(b.Raw)
	if b.Charset != CharsetISO2022JP || b.Fallback != 0 {
		t.Errorf("charset %s fallback %q", b.Charset, b.Fallback)
	}
	for _, s := range raw {
		if s >= 0x80 {
			t.Fatalf("not 7bit:\n%s", raw)
		}
	}
	if !strings.Contains(raw, "Subject: =?ISO-2022-JP?B?") || !strings.Contains(raw, "From: =?ISO-2022-JP?B?") ||
		!strings.Contains(strings.ToLower(raw), "charset=iso-2022-jp") || !strings.Contains(raw, "Content-Transfer-Encoding: 7bit") {
		t.Errorf("headers:\n%s", raw)
	}
	subject, from, body, _, _ := readBack(t, b.Raw)
	if subject != d.Subject || from != "山田 太郎" {
		t.Errorf("subject %q from %q", subject, from)
	}
	// 本文は ISO-2022-JP のバイト列。デコードすると元に戻る
	dec, err := japanese.ISO2022JP.NewDecoder().String(body)
	if err != nil || strings.ReplaceAll(dec, "\r\n", "\n") != d.Body {
		if strings.ReplaceAll(body, "\r\n", "\n") != d.Body { // go-message が charset を直した場合
			t.Errorf("body %q (%v)", dec, err)
		}
	}
}

func TestSendCharsetFallback(t *testing.T) {
	d := mailcore.Draft{From: mailcore.Address{Address: "me@example.jp"}, To: []mailcore.Address{{Address: "a@example.jp"}},
		Subject: "𠮷野家と🍣", Body: "x"}
	b, err := BuildMessage(d, BuildOptions{MessageID: "x@example.jp", Charset: CharsetISO2022JP})
	if err != nil {
		t.Fatal(err)
	}
	if b.Charset != CharsetUTF8 || b.Fallback != '𠮷' || !strings.Contains(string(b.Raw), "=?UTF-8?B?") {
		t.Errorf("charset %s fallback %q\n%s", b.Charset, b.Fallback, b.Raw)
	}
	// 既定は UTF-8 のまま
	b, _ = BuildMessage(mailcore.Draft{From: d.From, To: d.To, Subject: "件名", Body: "本文"}, BuildOptions{MessageID: "y@example.jp"})
	if b.Charset != CharsetUTF8 || !strings.Contains(string(b.Raw), "charset=UTF-8") {
		t.Errorf("default:\n%s", b.Raw)
	}
	if _, err := ParseCharset("shift_jis"); err == nil {
		t.Error("shift_jis accepted")
	}
	if c, _ := ParseCharset("ISO-2022-JP"); c != CharsetISO2022JP {
		t.Error("parse")
	}
}

func TestSendCharsetISO2022JPWithAttachment(t *testing.T) {
	p := t.TempDir() + "/a.txt"
	if err := os.WriteFile(p, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := mailcore.Draft{From: mailcore.Address{Address: "me@example.jp"}, To: []mailcore.Address{{Address: "a@example.jp"}},
		Subject: "添付", Body: "本文です", Attachments: []mailcore.DraftAttachment{{Path: p, Name: "資料.txt"}}}
	b, err := BuildMessage(d, BuildOptions{MessageID: "x@example.jp", Charset: CharsetISO2022JP})
	if err != nil {
		t.Fatal(err)
	}
	raw := string(b.Raw)
	if !strings.Contains(raw, "multipart/mixed") || !strings.Contains(raw, "text/plain; charset=ISO-2022-JP") || strings.Contains(raw, "x-gemail") {
		t.Fatalf("raw:\n%s", raw)
	}
	r, err := gomail.CreateReader(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	part, err := r.NextPart()
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(part.Body)
	if string(body) != "本文です" {
		t.Errorf("body %q", body)
	}
}

func TestIDNAddress(t *testing.T) {
	d := mailcore.Draft{From: mailcore.Address{Address: "me@example.jp"}, To: []mailcore.Address{{Name: "例", Address: "info@例え.jp"}},
		Subject: "x", Body: "x"}
	b, err := BuildMessage(d, BuildOptions{MessageID: "x@example.jp"})
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Rcpt) != 1 || b.Rcpt[0] != "info@xn--r8jz45g.jp" || !strings.Contains(string(b.Raw), "<info@xn--r8jz45g.jp>") {
		t.Errorf("rcpt %v\n%s", b.Rcpt, b.Raw)
	}
	d.To = []mailcore.Address{{Address: "山田@example.jp"}}
	if _, err := BuildMessage(d, BuildOptions{MessageID: "x@example.jp"}); err == nil {
		t.Error("non-ASCII local part accepted")
	}
}

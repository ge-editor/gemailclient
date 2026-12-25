package core

import (
	"io"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/textenc"
)

// mimeMail は Content-Type 以下（ヘッダの残りと本文）からメールを作る。body の改行は CRLF にする。
func mimeMail(body string) string {
	return "From: bob@example.com\r\nTo: alice@example.com\r\nSubject: mime\r\nDate: Thu, 17 Dec 2026 10:00:00 +0000\r\n" +
		"MIME-Version: 1.0\r\n" + strings.ReplaceAll(body, "\n", "\r\n")
}

func partIDs(l []mailcore.Part) string {
	var s []string
	for _, p := range l {
		s = append(s, string(p.ID))
	}
	return strings.Join(s, " ")
}

const (
	pText = "Content-Type: text/plain; charset=utf-8\n\nplain\n"
	pHTML = "Content-Type: text/html; charset=utf-8\n\n<p>html</p>\n"
	pPNG  = "Content-Type: image/png\nContent-ID: <fig@x>\nContent-Disposition: inline; filename=\"fig.png\"\nContent-Transfer-Encoding: base64\n\nAAEC\n"
	pPDF  = "Content-Type: application/pdf; name=\"a.pdf\"\nContent-Disposition: attachment; filename=\"a.pdf\"\nContent-Transfer-Encoding: base64\n\nJVBERg==\n"
)

func multi(sub, boundary string, parts ...string) string {
	s := "Content-Type: multipart/" + sub + "; boundary=\"" + boundary + "\"\n\n"
	for _, p := range parts {
		s += "--" + boundary + "\n" + p + "\n"
	}
	return s + "--" + boundary + "--\n"
}

// 本文・HTML のパート・添付の分け方（指示書 4・11）。
func TestMIMEParts(t *testing.T) {
	attHTML := "Content-Type: text/html; name=\"r.html\"\nContent-Disposition: attachment; filename=\"r.html\"\n\n<p>report</p>\n"
	named := "Content-Type: text/html; charset=utf-8; name=\"mail.html\"\n\n<p>named</p>\n"
	cases := []struct {
		name, body             string
		text, html, body2, att string
		mark                   bool // 一覧の添付の印
	}{
		{"plain only", pText, "1", "", "", "", false},
		{"html only", pHTML, "", "1", "1", "", false},
		{"html only, named", named, "", "1", "1", "", false},
		{"alternative", multi("alternative", "A", pText, pHTML), "1", "2", "2", "", false},
		{"alternative, named html", multi("alternative", "A", pText, named), "1", "2", "2", "", false},
		{"related", multi("related", "R", pHTML, pPNG), "", "1", "1", "2", false},
		{"related with start", strings.Replace(multi("related", "R", pPNG, strings.Replace(pHTML, "\n", "\nContent-ID: <root@x>\n", 1)), "boundary", "start=\"<root@x>\"; boundary", 1),
			"", "2", "2", "1", false},
		{"mixed", multi("mixed", "M", pText, pPDF), "1", "", "", "2", true},
		{"attached html", multi("mixed", "M", pText, attHTML), "1", "", "", "2", true},
		{"only attached html", multi("mixed", "M", attHTML), "", "", "", "1", true},
		{"named html in mixed", multi("mixed", "M", pText, named), "1", "", "", "2", true},
		// HTML の後のフッターを本文と取り違えない。フッターは一覧から読める
		{"html then footer", multi("mixed", "M", pHTML, pText), "", "1", "1 2", "", false},
		{"text then html", multi("mixed", "M", pText, pHTML), "1", "2", "2", "", false},
		{"nested", multi("mixed", "M", multi("alternative", "A", pText, multi("related", "R", pHTML, pPNG)), pPDF, attHTML),
			"1.1", "1.2.1", "1.2.1", "1.2.2 2 3", true},
		{"related around alternative", multi("related", "R", multi("alternative", "A", pText, pHTML), pPNG), "1.1", "1.2", "1.2", "2", false},
		// 埋め込みの画像とみなさないもの
		{"related and pdf", multi("mixed", "M", multi("related", "R", pHTML, pPNG), pPDF), "", "1.1", "1.1", "1.2 2", true},
		{"pdf in related", multi("related", "R", pHTML, strings.Replace(pPDF, "\n", "\nContent-ID: <pdf@x>\n", 1)), "", "1", "1", "2", true},
		{"attached image in related", multi("related", "R", pHTML, strings.Replace(pPNG, "inline", "attachment", 1)), "", "1", "1", "2", true},
		{"image in related without cid", multi("related", "R", pHTML, strings.Replace(pPNG, "Content-ID: <fig@x>\n", "", 1)), "", "1", "1", "2", true},
		{"image in mixed", multi("mixed", "M", pHTML, pPNG), "", "1", "1", "2", true},
		{"related around text", multi("related", "R", pText, pPNG), "1", "", "", "2", true},
	}
	servers(t, func(t *testing.T, e *env) {
		c := e.core(t, nil)
		in := inbox(t, c)
		for _, tc := range cases {
			m, err := c.Message(tctx(t), appendTo(t, c, in, mimeMail(tc.body)))
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if string(m.TextPart) != tc.text || string(m.HTMLPart) != tc.html || partIDs(m.BodyParts) != tc.body2 || partIDs(m.Attachments) != tc.att {
				t.Errorf("%s: text %q html %q body %q attachments %q", tc.name, m.TextPart, m.HTMLPart, partIDs(m.BodyParts), partIDs(m.Attachments))
			}
			if m.Summary.HasAttachments != tc.mark {
				t.Errorf("%s: HasAttachments %v", tc.name, m.Summary.HasAttachments)
			}
			if m.Summary.HasText != (tc.text != "") || m.Summary.HasHTML != (tc.html != "") {
				t.Errorf("%s: HasText %v HasHTML %v", tc.name, m.Summary.HasText, m.Summary.HasHTML)
			}
			if tc.html != "" && strings.Contains(tc.body, "multipart/related") && strings.Contains(tc.body, "fig@x") {
				if p, ok := m.PartByCID(m.HTMLPart, "cid:fig%40x"); !ok || p.ContentType != "image/png" {
					t.Errorf("%s: cid %+v %v", tc.name, p, ok)
				}
			}
		}
	})
}

// 保存に使う OpenPart は、文字コードも変えない元のバイト列を返す。
func TestHTMLPartBytes(t *testing.T) {
	src := "<html><head><meta charset=\"Shift_JIS\"></head><body>\n<p>日本語 = 表示</p>\n</body></html>\n"
	raw := sjis(strings.ReplaceAll(src, "\n", "\r\n"))
	var qp strings.Builder
	for i := 0; i < len(raw); i++ {
		if c := raw[i]; c >= 0x80 || c == '=' {
			qp.WriteString("=" + string("0123456789ABCDEF"[c>>4]) + string("0123456789ABCDEF"[c&15]))
		} else {
			qp.WriteByte(c)
		}
	}
	servers(t, func(t *testing.T, e *env) {
		c := e.core(t, nil)
		in := inbox(t, c)
		for _, ct := range []string{"text/html; charset=Shift_JIS", "text/html"} { // 後のは <meta> の charset で読む
			for enc, body := range map[string]string{"base64": b64(raw), "quoted-printable": qp.String()} {
				id := appendTo(t, c, in, mimeMail("Content-Type: "+ct+"\nContent-Transfer-Encoding: "+enc+"\n\n")+body)
				r, err := c.OpenPart(tctx(t), id, "1")
				if err != nil {
					t.Fatal(err)
				}
				if b, _ := io.ReadAll(r); string(b) != raw {
					t.Errorf("%s %s: bytes %q", ct, enc, b)
				}
				tb, err := c.Text(tctx(t), id, "1")
				if err != nil || !strings.Contains(tb.Text, "日本語 = 表示") || tb.Lossy {
					t.Errorf("%s %s: text %+v %v", ct, enc, tb, err)
				}
			}
		}
	})
}

func TestMetaCharset(t *testing.T) {
	for in, want := range map[string]string{
		`<meta charset="windows-1252">`:                                        "windows-1252",
		`<META http-equiv="Content-Type" content="text/html; charset=x-sjis">`: "shift_jis",
		`<meta charset="no-such">`:                                             "",
		"<meta charset=utf-8>\x83\x65":                                         "",
		`<p>charset=euc-jp</p>`:                                                "",
	} {
		if got := textenc.Meta([]byte(in)); got != want {
			t.Errorf("%q: %q want %q", in, got, want)
		}
	}
}

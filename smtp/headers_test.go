package smtp

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/mail"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/mailcore"
)

// 重要度と開封通知のヘッダ（値は RFC 2156・RFC 8098、X-Priority は [MS-OXCMAIL] 2.2.3.2.5）。
func TestImportanceAndReceiptHeaders(t *testing.T) {
	base := mailcore.Draft{From: mailcore.Address{Name: "山田", Address: "me@example.jp"}, To: []mailcore.Address{{Address: "a@example.jp"}}, Body: "x"}
	names := []string{"Importance", "Priority", "X-Priority", "Disposition-Notification-To"}
	for _, cs := range []Charset{CharsetUTF8, CharsetISO2022JP} {
		for imp, want := range map[mailcore.Importance]string{"": "||", "high": "high|urgent|1", "normal": "normal|normal|3", "low": "low|non-urgent|5"} {
			d := base
			d.Importance = imp
			if imp != "" {
				d.ReceiptTo = base.From
			}
			b, err := BuildMessage(d, BuildOptions{MessageID: "x@y", Charset: cs})
			if err != nil {
				t.Fatal(err)
			}
			m, err := mail.ReadMessage(bytes.NewReader(b.Raw))
			if err != nil {
				t.Fatal(err)
			}
			if got := m.Header.Get("Importance") + "|" + m.Header.Get("Priority") + "|" + m.Header.Get("X-Priority"); got != want {
				t.Errorf("%s: %q", imp, got)
			}
			r := m.Header.Get("Disposition-Notification-To")
			if imp == "" {
				for _, n := range names {
					if _, ok := m.Header[n]; ok {
						t.Errorf("%s without a setting", n)
					}
				}
			} else if !strings.HasSuffix(r, "<me@example.jp>") || !strings.HasPrefix(r, "=?") {
				t.Errorf("receipt %q", r)
			}
		}
	}
	d := base
	d.ReceiptTo = mailcore.Address{Address: "a@b.jp\r\nX: y"}
	if _, err := BuildMessage(d, BuildOptions{MessageID: "x@y"}); !errors.Is(err, ErrHeaderInjection) {
		t.Errorf("injection: %v", err)
	}
	d = base
	d.Importance = "x"
	if _, err := BuildMessage(d, BuildOptions{MessageID: "x@y"}); err == nil {
		t.Error("an unknown importance was accepted")
	}
	// 使わなければ JSON に出ない（ジョブの ID が前の版と変わらない）
	if b, _ := json.Marshal(base); strings.Contains(string(b), "Importance") || strings.Contains(string(b), "ReceiptTo") {
		t.Errorf("json %s", b)
	}
}

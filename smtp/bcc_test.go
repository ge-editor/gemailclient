package smtp

import (
	"bytes"
	"context"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/mailcore"
)

// leaks は送ったメッセージに Bcc の宛先（名前・アドレス・ヘッダ）があれば、その語を返す。
func leaks(raw string) string {
	low := strings.ToLower(raw)
	for _, w := range []string{"\nbcc:", "hidden", "秘密", encodeWord("秘密"), encodeWordJIS("秘密")} {
		if strings.HasPrefix(low, "bcc:") || strings.Contains(low, strings.ToLower(w)) {
			return w
		}
	}
	return ""
}

// 送ったメール（全受信者に同じ DATA を 1 回）に Bcc の宛先が無く、送信済みの写しにだけあること。
// 文字コードの両方と、多くの宛先（ヘッダの折り返し）、Bcc だけのメールで確かめる。
func TestBccOnlyInSentCopy(t *testing.T) {
	bcc := []mailcore.Address{{Name: "秘密", Address: "hidden1@example.org"}}
	for _, a := range []string{"2", "3", "4", "5", "6"} {
		bcc = append(bcc, mailcore.Address{Address: "hidden" + a + "@example.org"})
	}
	for _, cs := range []Charset{CharsetUTF8, CharsetISO2022JP} {
		for _, only := range []bool{false, true} {
			srv := &mockSMTP{}
			e := newSenderEnv(t, srv, srv.start(t, nil, ""), func(c *Config) { c.Charset = cs })
			s := e.open(t)
			d := draft()
			d.Bcc = bcc
			if only {
				d.To, d.Cc = nil, nil
			}
			j, err := s.Submit(context.Background(), d, "")
			if err != nil {
				t.Fatal(err)
			}
			waitState(t, s, j.ID, mailcore.SendSaved)
			s.Close()
			got := srv.received()
			if len(got) != 1 {
				t.Fatalf("%s: received %d", cs, len(got))
			}
			if w := leaks(got[0].Data); w != "" {
				t.Errorf("%s: %q leaked into the sent message:\n%s", cs, w, got[0].Data)
			}
			if r := strings.Join(got[0].Rcpt, " "); strings.Count(r, "hidden") != len(bcc) {
				t.Errorf("%s: envelope %s", cs, r)
			}
			m, err := mail.ReadMessage(bytes.NewReader(e.saver.saved[0]))
			if err != nil {
				t.Fatal(err)
			}
			if v := m.Header.Get("Bcc"); strings.Count(v, "@example.org") != len(bcc) || len(m.Header["Bcc"]) != 1 {
				t.Errorf("%s: Bcc of the sent copy %q", cs, v)
			}
			if !only && !strings.Contains(m.Header.Get("Cc"), "suzuki@example.jp") {
				t.Errorf("%s: Cc of the sent copy %q", cs, m.Header.Get("Cc"))
			}
			hdr, _, _ := strings.Cut(string(e.saver.saved[0]), "\r\n\r\n")
			for _, l := range strings.Split(hdr, "\r\n") {
				if len(l) > 78 {
					t.Errorf("%s: header line too long (%d): %s", cs, len(l), l)
				}
			}
		}
	}
}

// 送信の失敗・保存の失敗と再起動をはさんでも、送るもの（message.eml を含む）に Bcc は入らず、
// 送信済みの写しには残る。
func TestBccAcrossRetries(t *testing.T) {
	srv := &mockSMTP{dataMode: "drop"}
	e := newSenderEnv(t, srv, srv.start(t, nil, ""), nil)
	e.saver.fail = true
	s := e.open(t)
	ctx := context.Background()
	d := draft()
	d.Bcc = []mailcore.Address{{Name: "秘密", Address: "hidden1@example.org"}}
	j, err := s.Submit(ctx, d, "d")
	if err != nil {
		t.Fatal(err)
	}
	waitState(t, s, j.ID, mailcore.SendUnknown)
	eml, err := os.ReadFile(filepath.Join(e.cfg.StateDir, string(j.ID), "message.eml"))
	if err != nil || leaks(string(eml)) != "" {
		t.Errorf("message.eml: %v\n%s", err, eml)
	}
	srv.set(func() { srv.dataMode = "" })
	if err := s.Retry(ctx, j.ID, true); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, j.ID, mailcore.SendSaveFailed)
	s.Close()
	e.saver.fail = false
	s = e.open(t)
	defer s.Close()
	if err := s.Retry(ctx, j.ID, false); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, j.ID, mailcore.SendSaved)
	for _, r := range srv.received() {
		if w := leaks(r.Data); w != "" {
			t.Errorf("%q leaked into a sent message:\n%s", w, r.Data)
		}
	}
	if e.saver.count() != 1 || !strings.Contains(string(e.saver.saved[0]), "<hidden1@example.org>") {
		t.Errorf("sent copies %q", e.saver.saved)
	}
}

package compose

import (
	"testing"
	"time"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/mailcore"
)

// 引用の見出しは画面の言語で書く（日時はローカル時刻）。
func TestAttributionLanguage(t *testing.T) {
	defer i18n.SetLang(i18n.Current())
	defer func(l *time.Location) { time.Local = l }(time.Local)
	time.Local = time.FixedZone("JST", 9*3600)
	env := mailcore.Envelope{From: []mailcore.Address{{Name: "山田", Address: "yamada@example.jp"}},
		Date: time.Date(2026, 12, 17, 22, 0, 0, 0, time.Local)}
	i18n.SetLang(i18n.Japanese)
	if got := attribution(env); got != "2026/12/17 22:00 山田 <yamada@example.jp> さんは書きました:" {
		t.Errorf("ja %q", got)
	}
	i18n.SetLang(i18n.English)
	if got := attribution(env); got != "On 2026-12-17 22:00, 山田 <yamada@example.jp> wrote:" {
		t.Errorf("en %q", got)
	}
	if got := attribution(mailcore.Envelope{}); got != "(unknown sender) wrote:" {
		t.Errorf("en no sender %q", got)
	}
}

func TestFormatAddressIDN(t *testing.T) {
	if s := FormatAddress(mailcore.Address{Name: "例", Address: "info@xn--r8jz45g.jp"}); s != "例 <info@例え.jp>" {
		t.Errorf("%q", s)
	}
}

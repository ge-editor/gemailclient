package mailmode

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ge-editor/gecore/lang"

	_ "github.com/ge-editor/gemailclient/leaf/internal/leaftest" // Fundamental を最初に登録する
)

func TestModeRegistered(t *testing.T) {
	Register()
	Register()
	n := 0
	for _, m := range lang.Modes.GetModes() {
		if m.Name() == Name {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("mode registered %d times", n)
	}
	for path, want := range map[string]string{
		"/s/compose/reply-1.eml": Name, "/s/preview/1/件名.EML": Name, "/x/a.txt": "Fundamental",
	} {
		if got := (*lang.Modes.GetMode(path)).Name(); got != want {
			t.Errorf("%s: mode %s, want %s", path, got, want)
		}
	}
}

// at は (行, 文字列) の部分に付いた色の名前。
func keysOf(src string) map[string]string {
	lines := strings.Split(src, "\n")
	got := map[string]string{}
	for _, s := range Analyze(src) {
		got[fmt.Sprintf("%d:%s", s.Row, lines[s.Row][s.From:s.To])] = s.Key
	}
	return got
}

func TestAnalyze(t *testing.T) {
	src := strings.Join([]string{
		"From: 山田 <me@example.jp>",                  // 0
		"To: 佐藤 <sato@example.jp>, kato@example.jp", // 1
		"Cc:",                    // 2
		"  next@example.jp",      // 3 続きの行
		"Subject: 見積もりの件",        // 4
		"",                       // 5
		"本文 <not@address> と a@b", // 6 本文のアドレスは色を付けない
		"> 引用",                   // 7
		"> > 二重",                 // 8
		">>> 三重",                 // 9
		"-- 添付（C-c C-s で保存） --",  // 10
		"-- ",                    // 11
		"山田",                     // 12
	}, "\n")
	got := keysOf(src)
	want := map[string]string{
		"0:From:": KeyHeader, "0:me@example.jp": KeyAddress,
		"1:To:": KeyHeader, "1:sato@example.jp": KeyAddress, "1:kato@example.jp": KeyAddress,
		"2:Cc:": KeyHeader, "3:next@example.jp": KeyAddress,
		"4:Subject:": KeyHeader, "4:見積もりの件": KeySubject,
		"7:> 引用": KeyQuote1, "8:> > 二重": KeyQuote2, "9:>>> 三重": KeyQuote3,
		"10:-- 添付（C-c C-s で保存） --": KeySeparator,
		"11:-- ":                   KeySignature, "12:山田": KeySignature,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	for k := range got {
		if strings.HasPrefix(k, "6:") {
			t.Errorf("body colored: %s", k)
		}
	}
	// 本文の窓：区切りの行で本文になる
	got = keysOf("From: a@b\n印: 返信済み\n-- HTML をテキストにして表示 --\nTo: 本文\n")
	if got["1:印:"] != KeyHeader || got["2:-- HTML をテキストにして表示 --"] != KeySeparator || got["3:To:"] != "" {
		t.Errorf("preview: %v", got)
	}
	if len(Spans(src)) != len(Analyze(src)) {
		t.Error("spans")
	}
}

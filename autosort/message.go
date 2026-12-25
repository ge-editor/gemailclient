package autosort

import (
	"strings"

	"github.com/ge-editor/gemailclient/i18n"
)

// Detail は行き先ごとの数とフラグなどを変える数を「仕事/請求 2, ML 1, フラグなど 3 通」のように書く。
func (s Summary) Detail() string {
	parts := s.MoveList()
	if n := s.FlagCount(); n > 0 {
		parts = append(parts, i18n.Tn("autosort.changed", n))
	}
	return strings.Join(parts, ", ")
}

// FlagCount は既読・フラグ・キーワードのどれかを変えるメールの数（の目安：一番多いもの）。
func (s Summary) FlagCount() int {
	n := s.Seen
	if s.Flagged > n {
		n = s.Flagged
	}
	if s.Keywords > n {
		n = s.Keywords
	}
	return n
}

// Message は振り分けの結果の文（エコー行用）。what は i18n の「新着」「今あるメール」など。
func Message(account string, p Plan, r Result, what string) string {
	return MessageWithin(account, p, r, what, 0, nil)
}

// MessageWithin は Message を幅 max（width で測る）に収める：行き先を数の少ないものから「ほか N か所」に
// まとめ、それでも収まらなければ内訳を出さない。max が 0 なら Message と同じ。
func MessageWithin(account string, p Plan, r Result, what string, max int, width func(string) int) string {
	moves := Summary{Moves: r.Moved}.MoveList()
	var kept []string
	for _, m := range moves {
		if !strings.HasSuffix(m, " 0") {
			kept = append(kept, m)
		}
	}
	tail := ""
	if r.Failed > 0 {
		reason := ""
		if r.Err != nil {
			reason = r.Err.Error()
		}
		tail = i18n.Tn("autosort.failed", r.Failed, "reason", reason)
	}
	build := func(k int, withChanged bool) string {
		parts := append([]string(nil), kept[:k]...)
		switch {
		case k == 0 && len(kept) > 0:
			parts = append(parts, i18n.Tn("autosort.places", len(kept)))
		case k < len(kept):
			parts = append(parts, i18n.Tn("autosort.more", len(kept)-k))
		}
		if withChanged && r.Changed > 0 {
			parts = append(parts, i18n.Tn("autosort.changed", r.Changed))
		}
		key := "autosort.applied"
		if len(parts) == 0 {
			key = "autosort.applied.short"
		}
		return i18n.Tn(key, len(p.Items)-r.Failed, "account", account, "what", what, "detail", strings.Join(parts, ", ")) + tail
	}
	full := build(len(kept), true)
	if max <= 0 || width == nil || width(full) <= max {
		return full
	}
	for k := len(kept) - 1; k >= 0; k-- {
		for _, changed := range []bool{true, false} {
			if s := build(k, changed); width(s) <= max {
				return s
			}
		}
	}
	// 内訳なし（呼ぶ側が、それでも収まらなければ末尾を … にする）
	return i18n.Tn("autosort.applied.short", len(p.Items)-r.Failed, "account", account, "what", what) + tail
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

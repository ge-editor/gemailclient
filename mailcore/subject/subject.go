// Package subject は件名の接頭辞（返信の Re:、転送の Fwd: とその各国語）を読む。
//
// 返信・転送で件名を作るとき（compose）と、件名で並べるとき（core）に使う。書く接頭辞は
// いつも Re: と Fwd:（RFC 5322 3.6.5 の慣習。どの言語のメールソフトも読める）で、読むほうは
// 主なメールソフトが各国語で付けるものを受ける。
package subject

import (
	"regexp"
	"strings"
)

// Kind は接頭辞の種類。
type Kind int

const (
	Reply Kind = 1 << iota
	Forward
)

// 各国語の接頭辞（小文字）。1 文字のもの（伊 R:・I: など）は普通の件名と紛れるので受けない。
var (
	replyWords = []string{
		"re", "aw", "antw", "antwort", "sv", "vs", "odp", "ynt", "rif", "res", "ref", "atb", "vá",
		"отв", "ответ", "απ", "σχετ", "回复", "回覆", "答复", "答覆", "返信", "답장", "회신",
	}
	forwardWords = []string{
		"fwd", "fw", "wg", "tr", "rv", "doorst", "vb", "vl", "enc", "fs", "pd", "pr", "továbbítás",
		"пер", "пересл", "πρθ", "转发", "轉寄", "转寄", "轉發", "転送", "전달",
	}
	// 接頭辞 1 つ：語、数（Re[2]: Re(2): Re^2:）、コロン（全角も）。
	prefixRe = regexp.MustCompile(`^\s*([\p{L}]+)\s*(?:\[\d+\]|\(\d+\)|\^\d+)?\s*[:：]\s*`)
	// 件名の頭のタグ（[ML:123] など。Base だけで除く）
	tagRe = regexp.MustCompile(`^\s*\[[^\]]*\]\s*`)
)

func kindOf(word string) Kind {
	w := strings.ToLower(word)
	for _, r := range replyWords {
		if w == r {
			return Reply
		}
	}
	for _, f := range forwardWords {
		if w == f {
			return Forward
		}
	}
	return 0
}

// Strip は頭に続く kinds の接頭辞を全部除く（「AW: Re[2]: 件名」→「件名」）。ほかの種類の接頭辞の
// ところで止まる（Reply だけなら「Re: Fwd: x」→「Fwd: x」）。
func Strip(s string, kinds Kind) string {
	s = strings.TrimSpace(s)
	for {
		m := prefixRe.FindStringSubmatchIndex(s)
		if m == nil || kindOf(s[m[2]:m[3]])&kinds == 0 {
			return s
		}
		s = s[m[1]:]
	}
}

// Has は頭に kinds の接頭辞があれば true。
func Has(s string, kinds Kind) bool { return Strip(s, kinds) != strings.TrimSpace(s) }

// ReplySubject は返信の件名：頭の返信の接頭辞（各国語）を 1 つの「Re: 」にまとめる。
func ReplySubject(s string) string { return "Re: " + Strip(s, Reply) }

// ForwardSubject は転送の件名：頭の転送の接頭辞（各国語）を 1 つの「Fwd: 」にまとめる。
func ForwardSubject(s string) string { return "Fwd: " + Strip(s, Forward) }

// Base は並べるときの件名（RFC 5256 の base subject に近いもの）：頭のタグ（[ML] など）と返信・
// 転送の接頭辞を全部除き、小文字にする。
func Base(s string) string {
	s = strings.TrimSpace(s)
	for {
		t := Strip(tagRe.ReplaceAllString(s, ""), Reply|Forward)
		t = strings.TrimSpace(strings.TrimSuffix(t, "(fwd)"))
		if t == s {
			return strings.ToLower(s)
		}
		s = t
	}
}

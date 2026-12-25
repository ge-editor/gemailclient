// Package mailmode は ge の言語モード「Mail」：.eml（作成の窓の下書き、本文の窓の表示）の
// ヘッダ名・アドレス・件名・引用（> の深さで色を変える）・署名を色分けする。
//
// ge-dev には何も足さない：gecore の lang.Modes と editorleaf の syntax に、gemail から登録する。
// 色は theme.CodeColors の "mail.*" があればそれ、無ければ下の既定の色。
package mailmode

import (
	"context"
	"strings"
	"sync"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/editorleaf/embed"
	"github.com/ge-editor/editorleaf/highlight"
	"github.com/ge-editor/editorleaf/syntax"
	"github.com/ge-editor/gecore/lang"
	"github.com/ge-editor/theme"
)

// Name はモードの名前（syntax の登録名と同じ）。
const Name = "Mail"

// Ext はこのモードで開くファイルの拡張子。
const Ext = ".eml"

var once sync.Once

// Register はモードとハイライトを登録する（何度呼んでも 1 回だけ）。ge の init の後に呼ぶ。
func Register() {
	once.Do(func() {
		lang.Modes.Register(&Mode{tab: 8})
		syntax.Register(Name, func() syntax.Parser { return &parser{} })
		embed.RegisterDetector(Name, DetectImage) // 本文の窓の画像の行（image.go）
	})
}

// Mode は lang.Mode。
type Mode struct{ tab int }

func (*Mode) Name() string { return Name }
func (*Mode) HasMatchingExtension(path string) bool {
	return strings.HasSuffix(strings.ToLower(path), Ext)
}
func (*Mode) IsFormattingBeforeSave() bool        { return false }
func (*Mode) Formatting(b []byte) ([]byte, error) { return b, nil }
func (*Mode) GetDefaultTabWidth() int             { return 8 }
func (m *Mode) GetTabWidth() int                  { return m.tab }
func (m *Mode) SetTabWidth(n int)                 { m.tab = n }
func (*Mode) GetDefaultSoftTab() bool             { return false }
func (*Mode) GetSoftTab() bool                    { return false }
func (*Mode) SetSoftTab(bool)                     {}
func (*Mode) RecommendedColumnWidth() int         { return 72 }
func (*Mode) PageLineCount() int                  { return 60 }
func (*Mode) ShowTrailingWhitespace() bool        { return false }

var _ lang.Mode = (*Mode)(nil)

// 色の名前（theme.CodeColors のキー）。
const (
	KeyHeader    = "mail.header"  // ヘッダ名（"To:"）
	KeyAddress   = "mail.address" // アドレス
	KeySubject   = "mail.subject" // 件名
	KeyQuote1    = "mail.quote1"  // 引用（> の深さで 1〜3 を繰り返す）
	KeyQuote2    = "mail.quote2"
	KeyQuote3    = "mail.quote3"
	KeySignature = "mail.signature" // 署名（"-- " の行から後）
	KeySeparator = "mail.separator" // 本文の窓の区切り（"-- 添付 … --" など）
)

func fg(r, g, b int32) tcell.Style { return theme.ColorDefault.Foreground(tcell.NewRGBColor(r, g, b)) }

var defaults = map[string]tcell.Style{
	KeyHeader:    fg(86, 156, 214).Bold(true), // 青
	KeyAddress:   fg(78, 201, 176),            // 青緑
	KeySubject:   fg(220, 220, 170).Bold(true),
	KeyQuote1:    fg(106, 153, 85), // 緑
	KeyQuote2:    fg(197, 134, 192),
	KeyQuote3:    fg(206, 145, 120),
	KeySignature: fg(128, 128, 128),
	KeySeparator: fg(128, 128, 128),
}

// Color は key の色。
func Color(key string) tcell.Style {
	if s, ok := theme.CodeColors[key]; ok {
		return s
	}
	return defaults[key]
}

// parser は syntax.Parser。メールは短いので、変わるたびに全体を見直す。
type parser struct{ spans []highlight.Span }

func (p *parser) Parse(_ context.Context, src []byte)               { p.spans = Spans(string(src)) }
func (p *parser) Edit(_ context.Context, _ syntax.Edit, src []byte) { p.spans = Spans(string(src)) }
func (p *parser) Spans() []highlight.Span                           { return p.spans }
func (p *parser) Close()                                            {}

// Span は 1 行の中の色の付いた範囲（バイト位置）。
type Span struct {
	Row, From, To int
	Key           string
}

// Spans は src（行を \n でつないだもの）の色の範囲を、行と位置の順に返す。
func Spans(src string) []highlight.Span {
	var out []highlight.Span
	for _, s := range Analyze(src) {
		st := Color(s.Key)
		out = append(out, highlight.Span{
			Start: editbuffer.RowsPos{RowIndex: s.Row, ColIndex: s.From},
			End:   editbuffer.RowsPos{RowIndex: s.Row, ColIndex: s.To},
			Color: st, ColorIfActive: st,
		})
	}
	return out
}

// addressHeaders はアドレスを書くヘッダ。
var addressHeaders = map[string]bool{"from": true, "to": true, "cc": true, "bcc": true, "reply-to": true, "sender": true,
	"disposition-notification-to": true}

// Analyze は色の範囲を求める。先頭からヘッダ（"名前: 値" と、空白で始まる続きの行）で、
// 空行かヘッダでない行で本文になる。本文では > で始まる行が引用、"-- " の行から後（次の引用まで）が署名。
func Analyze(src string) []Span {
	var out []Span
	lines := strings.Split(src, "\n")
	inHeader, inSig := true, false
	cur := "" // 今のヘッダの名前（小文字）
	for row, line := range lines {
		if inHeader {
			if line == "" {
				inHeader = false
				continue
			}
			if (line[0] == ' ' || line[0] == '\t') && cur != "" {
				out = appendValue(out, row, line, 0, cur)
				continue
			}
			if i := headerName(line); i > 0 {
				cur = strings.ToLower(line[:i])
				out = append(out, Span{row, 0, i + 1, KeyHeader})
				out = appendValue(out, row, line, i+1, cur)
				continue
			}
			inHeader = false // ヘッダの形でない行から本文
		}
		switch {
		case line == "-- " || line == "--":
			inSig = true
			out = append(out, Span{row, 0, len(line), KeySignature})
		case strings.HasPrefix(line, "-- ") && strings.HasSuffix(line, " --") && len(line) > 6:
			out = append(out, Span{row, 0, len(line), KeySeparator})
		case inSig && !strings.HasPrefix(line, ">"):
			if line != "" {
				out = append(out, Span{row, 0, len(line), KeySignature})
			}
		default:
			inSig = false // 引用の前に置いた署名は、引用まで
			if d := quoteDepth(line); d > 0 {
				out = append(out, Span{row, 0, len(line), [...]string{KeyQuote1, KeyQuote2, KeyQuote3}[(d-1)%3]})
			}
		}
	}
	return out
}

// headerName は line が "名前:" で始まれば ':' の位置を返す（無ければ 0）。名前は表示できる
// ASCII（空白と ':' を除く）。本文の窓の「印:」のような日本語の名前も受け付ける。
func headerName(line string) int {
	i := strings.IndexByte(line, ':')
	if i <= 0 {
		return 0
	}
	for _, r := range line[:i] {
		if r == ' ' || r == '\t' || r < 0x21 || r == 0x7f {
			return 0
		}
	}
	return i
}

// appendValue は値（line の from から）の色を足す。アドレスのヘッダならアドレス、件名なら全体。
func appendValue(out []Span, row int, line string, from int, name string) []Span {
	switch {
	case name == "subject":
		v := strings.TrimLeft(line[from:], " \t")
		if v != "" {
			out = append(out, Span{row, len(line) - len(v), len(line), KeySubject})
		}
	case addressHeaders[name]:
		for _, a := range addresses(line, from) {
			out = append(out, Span{row, a[0], a[1], KeyAddress})
		}
	}
	return out
}

// addresses は line[from:] の中のアドレス（<...> の中、または @ を含む語）の範囲。
func addresses(line string, from int) [][2]int {
	var out [][2]int
	i := from
	for i < len(line) {
		switch {
		case line[i] == '<':
			if j := strings.IndexByte(line[i:], '>'); j > 0 {
				out = append(out, [2]int{i + 1, i + j})
				i += j + 1
				continue
			}
		case !isSep(line[i]):
			j := i
			for j < len(line) && !isSep(line[j]) && line[j] != '<' {
				j++
			}
			if strings.Contains(line[i:j], "@") {
				out = append(out, [2]int{i, j})
			}
			i = j
			continue
		}
		i++
	}
	return out
}

func isSep(c byte) bool { return c == ' ' || c == '\t' || c == ',' || c == '"' || c == ';' }

// quoteDepth は引用の深さ（行頭の空白の後の > の数。"> >" も 2）。
func quoteDepth(line string) int {
	d := 0
	for _, c := range []byte(line) {
		switch c {
		case '>':
			d++
		case ' ', '\t':
			if d == 0 {
				continue
			}
			continue
		default:
			return d
		}
	}
	return d
}

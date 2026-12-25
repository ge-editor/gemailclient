package ui

import (
	"strings"

	"github.com/gdamore/tcell/v3"

	"github.com/ge-editor/gecore/screen"
	"github.com/ge-editor/theme"
	"github.com/ge-editor/utils"

	"github.com/ge-editor/gemailclient/i18n"
)

// 描画の色（ge の theme に合わせる）。
var (
	StyleNormal   = theme.ColorDefault.Background(theme.ColorExplorerBackground)
	StyleSelected = StyleNormal.Background(theme.ColorCursorLineBackground)
	StyleDim      = StyleNormal.Foreground(theme.ColorExplorerGitIgnored)
	StyleUnread   = StyleNormal.Bold(true)
	StyleAccent   = StyleNormal.Foreground(tcell.NewRGBColor(86, 156, 214))
	StyleWarn     = StyleNormal.Foreground(tcell.NewRGBColor(220, 220, 170))
	StyleError    = StyleNormal.Foreground(tcell.NewRGBColor(244, 71, 71))
	StyleFlag     = StyleNormal.Foreground(tcell.NewRGBColor(230, 140, 40))
	StyleHeader   = StyleNormal.Foreground(tcell.NewRGBColor(106, 153, 85))
)

// ModeLineStyle はモード行の色。
func ModeLineStyle(active bool) tcell.Style {
	if active {
		return theme.ColorModeLineActive
	}
	return theme.ColorModelineInactive
}

// Width は画面上の幅。
func Width(s string) int {
	w := 0
	for _, r := range s {
		w += utils.RuneWidth(r)
	}
	return w
}

// FilterPrompt はフィルター行（モード行のすぐ上の絞り込みの入力欄）の頭に出す。
func FilterPrompt() string { return i18n.T("ui.filter.prompt") }

// FilterRow は y 行目にフィルター行を描き、絞り込みの末尾（テキストカーソルを置く桁、
// 領域内の位置）を返す。頭の FilterPrompt は窓の背景（StyleNormal）、入力はエディタの背景で
// 入力欄に見える。収まらないときは先頭を削って末尾とカーソルを見せ、最後の 1 桁はカーソルの
// ために空ける。狭くてプロンプトが入らなければ行全体を入力にする（ge の explorerleaf と同じ）。
//
// editing（入力中）なら頭のプロンプトを強調し、入力欄はエディタの背景にする。入力中でなければ窓の背景のまま
// で、絞り込みが空なら「f で入力」と薄く出す（入力を始めるキーは hint）。
func (p Painter) FilterRow(y int, filter string, editing bool, hint string) int {
	input := theme.ColorDefault
	prompt := StyleNormal
	if editing {
		prompt = StyleSelected.Bold(true)
	} else {
		input = StyleNormal
	}
	pw := Width(FilterPrompt())
	if pw > p.Area.Width-2 {
		pw = 0
	}
	p.Line(y, 0, "", input)
	if pw > 0 {
		p.Text(y, 0, FilterPrompt(), prompt)
	}
	if !editing && filter == "" && hint != "" {
		p.Text(y, pw, TailFit(i18n.T("ui.filter.hint", "key", hint), p.Area.Width-pw-1), StyleDim)
		return pw
	}
	return p.Text(y, pw, TailFit(filter, p.Area.Width-pw-1), input)
}

// TailFit は s の末尾のうち幅 width に収まる分を返す（収まるまで先頭の文字を落とす。
// 全角は 2 桁で、半分だけ入る文字は落とす）。width が 1 未満なら ""。
func TailFit(s string, width int) string {
	if width < 1 {
		return ""
	}
	r := []rune(s)
	w, i := 0, len(r)
	for i > 0 {
		cw := utils.RuneWidth(r[i-1])
		if w+cw > width {
			break
		}
		w += cw
		i--
	}
	return string(r[i:])
}

// Fit は s を幅 w に切り詰め（はみ出すなら末尾を "…"）、足りなければ空白で埋める。
func Fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = Clean(s)
	if Width(s) <= w {
		return s + strings.Repeat(" ", w-Width(s))
	}
	var b strings.Builder
	cur := 0
	for _, r := range s {
		rw := utils.RuneWidth(r)
		if cur+rw > w-1 {
			break
		}
		b.WriteRune(r)
		cur += rw
	}
	b.WriteString("…")
	cur++
	return b.String() + strings.Repeat(" ", w-cur)
}

// Pad は s の後ろに空白を足して、画面上の幅を w 以上にする。
func Pad(s string, w int) string {
	if n := w - Width(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}

// FitLeft は右寄せ（数値の列用）。
func FitLeft(s string, w int) string {
	if Width(s) >= w {
		return Fit(s, w)
	}
	return strings.Repeat(" ", w-Width(s)) + s
}

// Clean は 1 行に出せない文字（改行・タブ・制御文字）を空白にする。
func Clean(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

// Painter は Leaf の領域への描画を助ける。
type Painter struct {
	S    *screen.Screen
	Area screen.Rect
}

// Fill は領域を塗る。
func (p Painter) Fill(st tcell.Style) {
	p.S.FillRect(p.Area, ' ', st)
}

// Line は y 行目（領域内の行番号）の x 桁目から s を描く。残りは st で埋める。
func (p Painter) Line(y int, x int, s string, st tcell.Style) int {
	if y < 0 || y >= p.Area.Height || x >= p.Area.Width {
		return x
	}
	w := p.Area.Width - x
	s = Clean(s)
	p.S.DrawString(p.Area.X+x, p.Area.Y+y, w, s, st)
	return x + min(Width(s), w)
}

// Text は y 行目の x 桁目から s を描き、描き終えた桁を返す（残りは埋めない）。
func (p Painter) Text(y int, x int, s string, st tcell.Style) int {
	if y < 0 || y >= p.Area.Height || x >= p.Area.Width {
		return x
	}
	s = Clean(s)
	for _, r := range s {
		rw := utils.RuneWidth(r)
		if x+rw > p.Area.Width {
			break
		}
		p.S.SetContent(p.Area.X+x, p.Area.Y+y, r, nil, st)
		for i := 1; i < rw; i++ {
			p.S.SetContent(p.Area.X+x+i, p.Area.Y+y, 0, nil, st)
		}
		x += rw
	}
	return x
}

// Wrap は s を幅 w で折り返した行にする（タブは 8 桁）。
func Wrap(s string, w int) []string {
	if w <= 0 {
		return nil
	}
	var out []string
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		line = expandTabs(line)
		if line == "" {
			out = append(out, "")
			continue
		}
		var b strings.Builder
		cur := 0
		for _, r := range line {
			if r < 0x20 || r == 0x7f {
				r = ' '
			}
			rw := utils.RuneWidth(r)
			if cur+rw > w {
				out = append(out, b.String())
				b.Reset()
				cur = 0
			}
			b.WriteRune(r)
			cur += rw
		}
		out = append(out, b.String())
	}
	return out
}

func expandTabs(s string) string {
	if !strings.Contains(s, "\t") {
		return s
	}
	var b strings.Builder
	col := 0
	for _, r := range s {
		if r == '\t' {
			n := 8 - col%8
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		}
		b.WriteRune(r)
		col += utils.RuneWidth(r)
	}
	return b.String()
}

// Size は大きさを短く表す（1.2K、3.4M。i18n.Size）。
func Size(n int64) string { return i18n.Size(n) }

// Style は tcell.Style の別名（Leaf のパッケージが tcell を直接使わずに済むように）。
type Style = tcell.Style

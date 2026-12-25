package ui

import (
	"github.com/ge-editor/gecore/popupmenu"
	"github.com/ge-editor/utils"
)

// Cursor は一覧の選択位置と表示の先頭行。
type Cursor struct {
	Sel int // 選択している行（0 起点）
	Top int // 表示の先頭の行
}

// Clamp は n 行の一覧に収まるように直し、height 行の表示に選択行が入るようにする。
//
// ge の popupmenu と同じく、選択行の上下に CURSOR_THRESHOLD 行（低い窓では (height-1)/2 行まで）を
// 残してスクロールする。一覧の先頭と末尾では残さず、端の行まで選べる。
func (c *Cursor) Clamp(n, height int) {
	if n <= 0 {
		c.Sel, c.Top = 0, 0
		return
	}
	c.Sel = max(0, min(c.Sel, n-1))
	if height <= 0 {
		return
	}
	keep := utils.Threshold(popupmenu.CURSOR_THRESHOLD, height)
	if c.Sel < c.Top+keep {
		c.Top = c.Sel - keep
	}
	if c.Sel >= c.Top+height-keep {
		c.Top = c.Sel + keep - height + 1
	}
	c.Top = max(0, min(c.Top, max(0, n-height)))
}

// Move は d 行動かす。
func (c *Cursor) Move(d, n, height int) {
	c.Sel += d
	c.Clamp(n, height)
}

// Page はページ単位で動かす（dir は +1 / -1）。
func (c *Cursor) Page(dir, n, height int) {
	step := max(1, height-1)
	c.Sel += dir * step
	c.Top += dir * step
	c.Clamp(n, height)
}

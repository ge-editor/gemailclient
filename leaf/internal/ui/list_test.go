package ui

import "testing"

// 選択行の上下に 2 行残してスクロールし、端では端の行まで選べる（ge の popupmenu と同じ）。
func TestCursorKeepsRowsAround(t *testing.T) {
	const n, h = 20, 7
	var c Cursor
	check := func(what string, sel, top int) {
		t.Helper()
		if c.Sel != sel || c.Top != top {
			t.Errorf("%s: sel %d top %d, want %d %d", what, c.Sel, c.Top, sel, top)
		}
	}
	c.Move(4, n, h)
	check("下に 2 行残る所まで", 4, 0)
	c.Move(1, n, h)
	check("その次でスクロール", 5, 1)
	c.Move(1<<30, n, h)
	check("末尾", 19, 13)
	c.Move(-4, n, h)
	check("上に 2 行残る所まで", 15, 13)
	c.Move(-1, n, h)
	check("その次でスクロール", 14, 12)
	c.Move(-1<<30, n, h)
	check("先頭", 0, 0)

	c.Page(1, n, h)
	check("次のページ", 6, 4)
	c.Page(1, n, h)
	check("次のページ", 12, 10)
	c.Page(-1, n, h)
	check("前のページ", 6, 4)
}

// どの高さ・どの位置でも、選択行は表示に入り、端でない限り上下に行が残る。
// 描画のたびに Clamp しても表示は動かない。
func TestCursorClampAllHeights(t *testing.T) {
	const n = 12
	for h := 1; h <= n+2; h++ {
		keep := min(2, (h-1)/2)
		for top := 0; top < n; top++ {
			for sel := 0; sel < n; sel++ {
				c := Cursor{Sel: sel, Top: top}
				c.Clamp(n, h)
				above, below := c.Sel-c.Top, c.Top+h-1-c.Sel
				if c.Sel != sel || above < min(keep, sel) || below < min(keep, n-1-sel) || c.Top < 0 || c.Top > max(0, n-h) {
					t.Fatalf("h %d sel %d top %d: got %+v", h, sel, top, c)
				}
				again := c
				again.Clamp(n, h)
				if again != c {
					t.Fatalf("h %d: %+v -> %+v", h, c, again)
				}
			}
		}
	}
}

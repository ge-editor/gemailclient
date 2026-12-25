package maildirleaf

import (
	"context"
	"strings"
	"testing"

	"github.com/ge-editor/gecore/screen"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/mailcore"
)

// 購読しているメールボックスの行の左端に印を出す。S で切り替えたら、一覧の取り直しを待たずに変わる。
func TestSubscribedMark(t *testing.T) {
	e, _ := setup(t)
	l := newLeaf(t, e)
	e.Until(l, "boxes", func() bool { return strings.Contains(e.Text(), "2026年") && !l.loading })
	row := func(name string) string {
		for _, r := range strings.Split(e.Text(), "\n") {
			if strings.Contains(r, name) {
				return r
			}
		}
		return ""
	}
	// 名前・開閉の印の位置は変わらない。アカウントの行には出さない
	for name, want := range map[string]string{"INBOX": "✓   INBOX", "仕事": "✓ ▾ 仕事", "2026年": "✓     2026年", "自宅": "▾ 自宅"} {
		if r := row(name); !strings.HasPrefix(r, want) {
			t.Errorf("row %q, want prefix %q", r, want)
		}
	}
	for l.rows[l.cur.Sel].label != "仕事" {
		l.Move(1)
	}
	// 取り直しが終わらなくても印が変わる
	slow := make(chan struct{})
	defer close(slow)
	e.Core.Slow = map[mailcore.AccountID]chan struct{}{"home": slow}
	l.DispatchKey(leaftest.Key("S"))
	e.Until(l, "unsubscribed", func() bool { return strings.HasPrefix(row("仕事"), "  ▾ 仕事") })
	if r := row("2026年"); !strings.HasPrefix(r, "✓") {
		t.Errorf("child lost its mark: %q", r)
	}
	l.DispatchKey(leaftest.Key("S"))
	e.Until(l, "subscribed", func() bool { return strings.HasPrefix(row("仕事"), "✓ ▾ 仕事") })

	// 狭い窓でも印と未読の数が出る
	e.Screen.Clear()
	l.Resize(screen.Rect{Width: 10, Height: 12})
	l.Draw(context.Background())
	if r := row("IN"); !strings.HasPrefix(r, "✓   IN") || !strings.HasSuffix(strings.TrimRight(r, " "), "1") {
		t.Errorf("narrow row %q", r)
	}
}

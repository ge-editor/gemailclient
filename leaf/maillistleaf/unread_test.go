package maillistleaf

import (
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
)

// U で未読だけ（サーバーで絞る）にし、もう一度で戻す。作業領域にも残る。
func TestUnreadOnly(t *testing.T) {
	e, inbox, _ := setup(t)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return strings.Contains(e.Text(), "見積書") })
	l.DispatchKey(leaftest.Key("U"))
	e.Until(l, "unread only", func() bool {
		t := e.Text()
		return strings.Contains(t, "見積書") && !strings.Contains(t, "読み込み中")
	})
	text := e.Text()
	if !strings.Contains(text, "見積書") || strings.Contains(text, "下書き") || !strings.Contains(text, "[未読のみ]") {
		t.Errorf("unread only:\n%s", text)
	}
	b, _ := l.MarshalWorkspaceData()
	if !strings.Contains(string(b), `"unreadOnly":true`) {
		t.Errorf("workspace %s", b)
	}
	l.DispatchKey(leaftest.Key("U"))
	e.Until(l, "all", func() bool { return strings.Contains(e.Text(), "会議") })
	if strings.Contains(e.Text(), "[未読のみ]") {
		t.Errorf("tag left:\n%s", e.Text())
	}
}

package maillistleaf

import (
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
)

// 一覧の窓の C-c C-b：選んだメールの差出人をアドレス帳に登録する（本文の窓と同じ操作）。
func TestListAddContact(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	e, inbox, _ := setup(t)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return strings.Contains(e.Text(), "見積書") })
	l.DispatchKey(leaftest.Key("Down")) // 見積書（佐藤）
	e.Prompt.Answers = []string{"", "取引先"}
	l.DispatchKey(leaftest.Key("Ctrl+C"))
	l.DispatchKey(leaftest.Key("Ctrl+B"))
	if !strings.Contains(e.LastEcho(), "アドレス帳に登録しました: 佐藤 <x@example.jp>（タグ: 取引先）") {
		t.Errorf("echo %q asked %v", e.LastEcho(), e.Prompt.Asked)
	}
}

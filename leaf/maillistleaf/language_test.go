package maillistleaf

import (
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
)

// 英語のときは一覧の窓のモード行・日付・キー案内が英語になる。
func TestListEnglish(t *testing.T) {
	i18n.SetLang(i18n.English)
	t.Cleanup(func() { i18n.SetLang(i18n.Japanese) })
	e, inbox, _ := setup(t)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return strings.Contains(e.Text(), "見積書") })
	text := e.Text()
	for _, want := range []string{"[List] arrival", "Dec 12 09:00", "Filter: (f to type)"} {
		if !strings.Contains(text, want) {
			t.Errorf("screen lacks %q:\n%s", want, text)
		}
	}
	if s := ui.KeyListText("x", l.defs); !strings.Contains(s, "Keys of the x") || !strings.Contains(s, "[Cursor]") || strings.Contains(s, "カーソル") {
		t.Errorf("key list:\n%s", s)
	}
}

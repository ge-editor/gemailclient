package mailpreviewleaf

import (
	"context"
	"github.com/ge-editor/gecore/screen"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/mailcore"
)

func TestKeyDefsBound(t *testing.T) {
	e, _, _ := setup(t)
	l := newLeaf(t, e)
	if err := leaftest.CheckKeyDefs(l.defs, false); err != nil {
		t.Error(err)
	}
}

// 案内行は窓の下端（editorleaf のモード行の下）。editorleaf には 1 行低い領域を渡す。
func TestKeyHints(t *testing.T) {
	e, text, _ := setup(t)
	l := newLeaf(t, e)
	ui.SetKeyHints(true)
	l.Resize(screen.Rect{Width: 70, Height: 16}) // テストの画面（70x16）に合わせる
	handle(l, "show-message", mailcore.ShowMessageRequest{Message: text})
	e.Until(l, "message", func() bool { return strings.Contains(l.Text(), "見積書を添付します") })
	l.Draw(context.Background())
	if row := e.Row(15); !strings.HasPrefix(row, " M-r 返信  M-a 全員に返信  M-f 転送") {
		t.Errorf("hint row %q", row)
	}
	// 窓の幅（editorleaf の画面 100 桁）に合わせて省き、全キーは残す
	if got := ui.HintText(ui.FitHints(l.Pane.Hints(), leaftest.EditorW)); !strings.HasSuffix(got, "C-c ? 全キー") || ui.Width(got) > leaftest.EditorW {
		t.Errorf("fitted %q", got)
	}
	lines := strings.Split(leaftest.EditorText(), "\n")
	if !strings.Contains(lines[0], "From:    佐藤") || !strings.Contains(lines[14], "見積書の送付.eml") && !strings.Contains(strings.ReplaceAll(lines[14], " ", ""), "見積書の送付.eml") {
		t.Errorf("editor mode line not above the hint row:\n%s", strings.Join(lines[13:16], "\n"))
	}
	ui.SetKeyHints(false)
	l.Draw(context.Background())
	lines = strings.Split(leaftest.EditorText(), "\n")
	if !strings.Contains(strings.ReplaceAll(lines[15], " ", ""), "見積書の送付.eml") {
		t.Errorf("mode line not at the bottom when hidden:\n%s", strings.Join(lines[13:17], "\n"))
	}
}

// キーの変更（2026-12-21）：未読は C-c C-u（M-u は ge のマーク一覧に返す）、M-f 転送・M-n 新規・! フラグ・C-c C-d 削除。
func TestPreviewKeys(t *testing.T) {
	keys := map[string]string{}
	l := &Leaf{}
	for _, d := range l.keyDefs() {
		for _, k := range d.Keys {
			keys[k] = d.Label
		}
	}
	for k, want := range map[string]string{"Ctrl+C Ctrl+U": "preview.key.unread", "Alt+f": "key.forward", "Alt+n": "key.new",
		"!": "key.flag", "Ctrl+C Ctrl+D": "key.delete", "Alt+u": "key.ge.marklist", "Alt+p": "key.ge.quickopen"} {
		if keys[k] != want {
			t.Errorf("%s = %q, want %q", k, keys[k], want)
		}
	}
	for _, d := range l.keyDefs() {
		for _, k := range d.Keys {
			if (k == "Alt+u" || k == "Alt+p") && d.Fn != nil {
				t.Errorf("%s is bound by the preview (should be ge's)", k)
			}
		}
	}
}

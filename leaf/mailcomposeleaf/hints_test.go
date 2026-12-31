package mailcomposeleaf

import (
	"context"
	"github.com/ge-editor/gecore/screen"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
)

func TestKeyHints(t *testing.T) {
	e, _, _, l := setup(t)
	if err := leaftest.CheckKeyDefs(l.defs, false); err != nil {
		t.Error(err)
	}
	ui.SetKeyHints(true)
	l.Resize(screen.Rect{Width: 70, Height: 20}) // テストの画面（70x20）に合わせる
	l.Draw(context.Background())
	want := " C-c C-c 送信  C-x C-s 下書き保存  C-c C-k 破棄  C-c C-a 添付  C-c Tab 宛先の補完  C-c C-r グループ  C-c C-w 署名  C-c C-t 定型文  C-c ? 全キー"
	if got := ui.HintText(ui.FitHints(l.Pane.Hints(), 200)); got != want {
		t.Errorf("hints %q", got)
	}
	if row := e.Row(19); row != ui.HintText(ui.FitHints(l.Pane.Hints(), 70)) {
		t.Errorf("hint row %q", row)
	}
}

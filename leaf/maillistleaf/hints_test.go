package maillistleaf

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/gecore"
	"github.com/ge-editor/gecore/screen"

	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
)

func TestKeyDefsBound(t *testing.T) {
	e, _, _ := setup(t)
	l := newLeaf(t, e)
	if err := leaftest.CheckKeyDefs(l.defs, true); err != nil {
		t.Error(err)
	}
}

// キー案内行：窓の下端（モード行の下）。状況（通常・印・検索結果・絞り込みの入力中）で中身を変える。
func TestKeyHints(t *testing.T) {
	e, inbox, _ := setup(t) // 80x12
	ui.SetKeyHints(true)
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "list", func() bool { return len(l.items) == 3 })
	row := e.Row(11)
	if !strings.HasPrefix(row, " Enter 表示  Space 印  m 移動  d 削除  f 絞り込み") || !strings.HasSuffix(row, "? 全キー") {
		t.Errorf("hint row %q", row)
	}
	if e.Row(0) != " home: INBOX" || !strings.HasPrefix(e.Row(9), " 絞り込み:") || !strings.HasPrefix(e.Row(10), " [一覧]") || l.listHeight() != 8 {
		t.Errorf("header %q filter %q mode %q listHeight %d", e.Row(0), e.Row(9), e.Row(10), l.listHeight())
	}
	// 印があると m d u ! に通数
	l.DispatchKey(leaftest.Key(" "))
	l.DispatchKey(leaftest.Key(" "))
	l.Draw(context.Background())
	if row := e.Row(11); !strings.Contains(row, "m 移動(2通)  d 削除(2通)") {
		t.Errorf("marked %q", row)
	}
	// 検索結果では b が先頭
	e.Prompt.Answers = []string{"会議"}
	l.DispatchKey(leaftest.Key("s"))
	e.Until(l, "search", func() bool { return l.search != "" && len(l.items) == 1 })
	if row := e.Row(11); !strings.HasPrefix(row, " b 検索を解除  Enter 表示") {
		t.Errorf("search %q", row)
	}
	// 絞り込みの入力中は入力のキー
	l.DispatchKey(leaftest.Key("f"))
	l.Draw(context.Background())
	if row := e.Row(11); !strings.HasPrefix(row, " Enter/C-g 戻る") || !strings.HasSuffix(row, "C-u 消して解除") {
		t.Errorf("editing %q", row)
	}
	gecore.CancelManager().CancelAll()
	// 狭い窓：入らない分を省いて ? は残す
	l.Resize(screen.Rect{Width: 30, Height: 12})
	e.Screen.Clear()
	l.Draw(context.Background())
	if row := e.Row(11); row != " b 検索を解除  Enter 表示  ? 全キー" && !strings.HasSuffix(row, "? 全キー") {
		t.Errorf("narrow %q", row)
	} else if ui.Width(row) > 30 {
		t.Errorf("too wide %q", row)
	}
	// 低い窓（5 行未満）では出さず、一覧を残す
	l.Resize(screen.Rect{Width: 80, Height: 4})
	e.Screen.Clear()
	l.Draw(context.Background())
	if l.HintRows() != 0 || strings.Contains(e.Row(3), "全キー") || l.listHeight() != 1 || !l.hasFilterRow() {
		t.Errorf("low: rows %d row0 %q listHeight %d", l.HintRows(), e.Row(0), l.listHeight())
	}
	// 隠す設定
	l.Resize(screen.Rect{Width: 80, Height: 12})
	ui.SetKeyHints(false)
	e.Screen.Clear()
	l.Draw(context.Background())
	if strings.Contains(e.Text(), "全キー") || l.listHeight() != 9 {
		t.Errorf("hidden: listHeight %d\n%s", l.listHeight(), e.Text())
	}
}

// 全キーの一覧のテキスト（docs/keys.md に載せるもの）。
// 中身は利用者が決めた表（2026-12-20）と同じ。
func TestKeyList(t *testing.T) {
	e, _, _ := setup(t)
	l := newLeaf(t, e)
	want := `一覧の窓 のキー

【メールの操作】
  Enter                 表示
  Space / C-@           印
  m                     移動
  d                     削除
  f                     絞り込み
  s / C-s               検索

  M-r / ESC r           返信
  M-a / ESC a           全員に返信
  M-f / ESC f           転送
  M-n / ESC n           新規

  u                     既読・未読
  !                     フラグ
  c                     コピー
  o                     ソートの項目
  O                     昇順・降順
  U                     未読だけ
  R                     振り分けを実行（印のもの、無ければこのメールボックスの全部）
  J                     迷惑メールに指定・解除（迷惑メールの中では受信箱に戻す、J の印なら印を外す）
  z / C-_               メールの移動を元に戻す（移動・削除・迷惑メール・振り分け。C-/）
  S                     アカウント全体を検索
  b                     検索を解除
  M-e                   削除済みを消去（expunge）
  C-c C-b               アドレス帳に登録
  C-l                   取り直す

【カーソル】
  Down / C-n / j        下へ
  Up / C-p / k          上へ
  PgDn / C-v            次のページ
  PgUp / M-v            前のページ
  Home / ESC <          先頭
  End / ESC >           末尾

【絞り込みの入力中（f で入る）】
  Enter / C-g           入力を抜けて一覧に戻る（絞り込みはそのまま）
  Backspace / C-h       1 文字消す
  C-u                   全部消す（絞り込みの解除）

【その他】
  ?                     全キー
`
	if got := ui.KeyListText("一覧の窓", l.defs); got != want {
		t.Errorf("key list:\n%s", got)
	}
	// ? はミニバッファとポップアップの一覧（ge の lsp-document-symbols と同じ形）。ファイルは作らない
	l.DispatchKey(leaftest.Key("?"))
	if _, err := os.Stat(filepath.Join(e.StateDir, "keys")); err == nil {
		t.Errorf("keys/ was made")
	}
	r := e.Picker.Last()
	if r == nil || !strings.HasPrefix(r.Prompt, "一覧の窓のキー（") {
		t.Fatalf("no key picker: %+v", r)
	}
	if got := e.Picker.Labels("返信"); len(got) != 3 || got[0] != "【メールの操作】" || !strings.Contains(got[1], "M-r / ESC r") || !strings.Contains(got[2], "全員に返信") {
		t.Errorf("filtered: %q", got)
	}
	if got := e.Picker.Labels("c-n"); len(got) != 2 || got[0] != "【カーソル】" {
		t.Errorf("filtered by key: %q", got)
	}
	if err := e.Picker.Choose("", "【カーソル】"); err == nil {
		t.Errorf("heading was chosen")
	}
	if err := e.Picker.Choose("", "1 文字消す"); err != nil || !strings.Contains(e.LastEcho(), "Backspace / C-h で使います") {
		t.Errorf("label-only key: %v %q", err, e.LastEcho())
	}
	if err := e.Picker.Choose("ソート", "ソートの項目"); err != nil || !strings.Contains(e.LastEcho(), "並べ方: 日付順") {
		t.Errorf("run: %v %q", err, e.LastEcho())
	}
}

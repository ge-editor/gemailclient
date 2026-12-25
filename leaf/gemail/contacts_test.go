package gemail

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/editorleaf"
	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore/killbuffer"
	"github.com/ge-editor/gecore/tree"

	"github.com/ge-editor/gemailclient/addressbook"
	"github.com/ge-editor/gemailclient/leaf/contactsleaf"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
)

func contactsBook(t *testing.T) *addressbook.Book {
	t.Helper()
	d := t.TempDir()
	t.Setenv("XDG_DATA_HOME", d)
	b, err := addressbook.Open(filepath.Join(d, "gemail", "contacts"))
	if err != nil {
		t.Fatal(err)
	}
	b.Add("山田", "yamada@example.jp", "営業部/1課")
	b.Add("鈴木", "suzuki@example.jp", "取引先")
	return b
}

// mail-contacts はアドレス帳の窓を開き、mail-contact-edit は簡単な形式で開く。保存すると書き戻す。
func TestShowAndEditContacts(t *testing.T) {
	b := contactsBook(t)
	e, _, _ := setupTree(t)
	if err := tree.LeafTypes.Register(func() tree.LeafType { return editorleaf.NewLeafType(nil) }, 0, ui.EditorLeafName); err != nil {
		t.Fatal(err)
	}
	if err := OpenMail(); err != nil {
		t.Fatal(err)
	}
	ShowContacts("取引先")
	cl, ok := tree.GetActiveTree().GetLeaf().(*contactsleaf.Leaf)
	if !ok {
		t.Fatalf("active %T", tree.GetActiveTree().GetLeaf())
	}
	cl.Draw(context.Background())
	if txt := e.Text(); !strings.Contains(txt, "鈴木") || strings.Contains(txt, "山田") || !strings.Contains(txt, "絞り込み: 取引先") {
		t.Errorf("contacts window:\n%s", txt)
	}

	e.Prompt.Answers = []string{"山田 <yamada@example.jp>"}
	EditContact()
	ed, ok := tree.GetActiveTree().GetLeaf().(*editorleaf.Editorleaf)
	if !ok {
		t.Fatalf("edit window %T", tree.GetActiveTree().GetLeaf())
	}
	path := ed.EditBuffer().GetPath()
	if filepath.Dir(path) != filepath.Join(e.StateDir, "contact-edit") || !strings.Contains(bufText(ed), "名前: 山田\nメール: yamada@example.jp\n") {
		t.Fatalf("form %s:\n%s", path, bufText(ed))
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("form file %v %v", st, err)
	}
	text := strings.Replace(bufText(ed), "組織:", "組織: 例社", 1)
	text = strings.Replace(text, "メール: yamada@example.jp", "メール: yamada@example.jp, t.yamada@example.com", 1)
	if err := ed.ReplaceAllBytes([]byte(text)); err != nil {
		t.Fatal(err)
	}
	ed.SaveFile()
	b.Reload()
	y, _ := b.Find("t.yamada@example.com")
	if y.Org != "例社" || y.Primary() != "yamada@example.jp" || !y.HasTag("営業部/1課") {
		t.Errorf("saved %+v (echo %q)", y, e.LastEcho())
	}
	if !strings.Contains(e.LastEcho(), "アドレス帳に保存しました: 山田 <yamada@example.jp>") {
		t.Errorf("echo %q", e.LastEcho())
	}
	if left, _ := filepath.Glob(path + ".~*"); len(left) > 0 {
		t.Errorf("ge's backups left: %v", left)
	}
	// 形の崩れたものは書き戻さず、行を知らせる
	if err := ed.ReplaceAllBytes([]byte(strings.Replace(text, "メール: yamada@example.jp, t.yamada@example.com", "メール: yamada", 1))); err != nil {
		t.Fatal(err)
	}
	ed.SaveFile()
	b.Reload()
	if _, ok := b.Find("t.yamada@example.com"); !ok || !strings.Contains(e.LastEcho(), "メールアドレスの形ではありません: yamada") {
		t.Errorf("bad form was saved (echo %q)", e.LastEcho())
	}

	// 無い連絡先は作ってから開く
	e.Prompt.Yes = true
	e.Prompt.Answers = []string{"新井 <arai@example.jp>", "取引先"}
	EditContact()
	b.Reload()
	n, ok := b.Find("arai@example.jp")
	if !ok || n.Name != "新井" || !n.HasTag("取引先") {
		t.Fatalf("new contact %+v %v", n, ok)
	}
	if ed3, ok := tree.GetActiveTree().GetLeaf().(*editorleaf.Editorleaf); !ok || !strings.Contains(bufText(ed3), "名前: 新井") {
		t.Errorf("new contact not opened")
	}
}

// 一覧（全キー・権限・アドレス帳）はファイルを作らず、メモリ上の読み取り専用のバッファで見せる。
// 出し直すと同じ窓の中身を替え、窓を閉じたらバッファは ge の一覧から外れる。
func TestTextViewInMemory(t *testing.T) {
	e, _, _ := setupTree(t)
	if err := tree.LeafTypes.Register(func() tree.LeafType { return editorleaf.NewLeafType(nil) }, 0, ui.EditorLeafName); err != nil {
		t.Fatal(err)
	}
	if err := OpenMail(); err != nil {
		t.Fatal(err)
	}
	mailTree := tree.GetActiveTree()
	count := func(name string) (n int) {
		for _, bs := range *editorleaf.BufferSets {
			if bs.GetPath() == name {
				n++
			}
		}
		return
	}
	if err := ui.ShowTextBeside("キー一覧: 一覧の窓", "【操作】\n  ?   全キー\n"); err != nil {
		t.Fatal(err)
	}
	ed := tree.GetActiveTree().GetLeaf().(*editorleaf.Editorleaf)
	eb := ed.EditBuffer()
	if eb.GetPath() != "*キー一覧: 一覧の窓*" || !eb.IsReadonly() || eb.IsDirtyFlag() || bufText(ed) != "【操作】\n  ?   全キー\n" {
		t.Fatalf("buffer %q readonly %v dirty %v text %q", eb.GetPath(), eb.IsReadonly(), eb.IsDirtyFlag(), bufText(ed))
	}
	// 読み取り専用：書き換えられない
	if err := ed.ReplaceAllBytes([]byte("x")); err == nil {
		t.Error("edited a read-only list")
	}
	// コピー（C-Space と M-w と同じ）
	ed.SetMarkAtCursor()
	ed.SetRowsPos(editbuffer.RowsPos{RowIndex: 0, ColIndex: len("【操作】")})
	ed.CopyRegion()
	if got := killbuffer.KillBuffer.GetLast(); len(got) != 1 || string(got[0]) != "【操作】" {
		t.Errorf("copied %q", got)
	}
	// 作業領域にはファイルとして残さない（空の名前）
	raw, err := ed.MarshalWorkspaceData()
	var st struct{ Path string }
	if err != nil || json.Unmarshal(raw, &st) != nil || st.Path != "" {
		t.Errorf("workspace data %s %v", raw, err)
	}
	// 出し直すと同じ窓の中身を替える（窓もバッファも増えない）
	tree.SetActiveTree(mailTree)
	if err := ui.ShowTextBeside("キー一覧: 一覧の窓", "新しい一覧\n"); err != nil {
		t.Fatal(err)
	}
	ed2 := tree.GetActiveTree().GetLeaf().(*editorleaf.Editorleaf)
	if ed2 != ed || bufText(ed) != "新しい一覧\n" || count("*キー一覧: 一覧の窓*") != 1 {
		t.Errorf("reuse: same window %v text %q buffers %d", ed2 == ed, bufText(ed), count("*キー一覧: 一覧の窓*"))
	}
	// 終了のときに保存を聞かない（手を入れていない）
	for _, bs := range *editorleaf.BufferSets {
		if strings.HasPrefix(bs.GetPath(), "*") && bs.IsDirtyFlag() {
			t.Errorf("%s is dirty", bs.GetPath())
		}
	}
	// 窓を閉じると、次にメールの窓を描くときにバッファが外れる
	tree.GetActiveTree().DeleteWindow()
	ui.SweepTextViews()
	if n := count("*キー一覧: 一覧の窓*"); n != 0 {
		t.Errorf("buffer left after close: %d", n)
	}
	// どの一覧もファイルを作らない
	for _, sub := range []string{"keys", "reports", "contacts-list"} {
		if _, err := os.Stat(filepath.Join(e.StateDir, sub)); err == nil {
			t.Errorf("%s/ was made", sub)
		}
	}
}

// 前の版が書いた一覧のディレクトリは消す（ほかは消さない）。
func TestRemoveOldLists(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"keys", "reports", "contacts-list", "compose", "preview"} {
		os.MkdirAll(filepath.Join(dir, sub), 0o700)
		os.WriteFile(filepath.Join(dir, sub, "a.txt"), nil, 0o600)
	}
	removeOldLists(dir)
	for sub, keep := range map[string]bool{"keys": false, "reports": false, "contacts-list": false, "compose": true, "preview": true} {
		if _, err := os.Stat(filepath.Join(dir, sub, "a.txt")); (err == nil) != keep {
			t.Errorf("%s: kept %v", sub, err == nil)
		}
	}
}

func bufText(e *editorleaf.Editorleaf) string {
	b, _, _ := e.GetBytes()
	return string(b)
}

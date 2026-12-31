package mailpreviewleaf

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v3"
	"github.com/ge-editor/gecore/screen"

	"github.com/ge-editor/keychord"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/leaf/internal/addrhist"
	"github.com/ge-editor/gemailclient/leaf/internal/fakecore"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/mailcore"
)

func newLeaf(t *testing.T, e *leaftest.Env) *Leaf {
	l := New(NewLeafType(nil), DefaultKeys)
	l.Resize(screen.Rect{Width: leaftest.EditorW, Height: leaftest.EditorH})
	l.Active(true)
	t.Cleanup(func() { l.WillClose(); l.Run.Wait() }) // 残った処理が終わってから ui の差し替えを戻す
	return l
}

func setup(t *testing.T) (*leaftest.Env, mailcore.MessageID, mailcore.MessageID) {
	e := leaftest.Setup(t, 70, 16)
	e.Core.AddAccount("home", "自宅", "me@example.jp")
	inbox := e.Core.AddMailbox("home", "INBOX", mailcore.UseInbox)
	text := e.Core.AddMail(inbox, &fakecore.Mail{
		Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "見積書の送付",
			From: []mailcore.Address{{Name: "佐藤", Address: "sato@example.jp"}},
			To:   []mailcore.Address{{Address: "me@example.jp"}},
			Date: time.Date(2026, 12, 17, 22, 0, 0, 0, time.Local)}},
		Headers:     []mailcore.Header{{Name: "X-Mailer", Value: "テスト"}, {Name: "Subject", Value: "見積書の送付"}},
		Text:        "お世話になっております。\n> 前のメール\n見積書を添付します。",
		Parts:       []mailcore.Part{{ID: "2", ContentType: "application/pdf", Filename: "見積書.pdf", Size: 400}},
		Attachments: map[mailcore.PartID][]byte{"2": []byte("%PDF-1.4 dummy")},
	})
	html := e.Core.AddMail(inbox, &fakecore.Mail{
		Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "HTML のお知らせ"}, Flags: []mailcore.Flag{mailcore.FlagSeen}},
		HTML:    `<html><body><script>alert(1)</script><p>こんにちは<img src="http://example.invalid/track.png"></p><a href="https://example.invalid/x">詳しく</a></body></html>`,
	})
	return e, text, html
}

func TestShowMessage(t *testing.T) {
	e, text, html := setup(t)
	l := newLeaf(t, e)
	handled, focus := handle(l, "show-message", mailcore.ShowMessageRequest{Message: text})
	if !handled || !focus { // 開いたら本文の窓に移る
		t.Errorf("handle %v %v", handled, focus)
	}
	e.Until(l, "message", func() bool { return strings.Contains(l.Text(), "見積書を添付します") })
	scr := l.Text()
	for _, want := range []string{"From:    佐藤 <sato@example.jp>", "Subject: 見積書の送付", "2026/12/17", "[1] 見積書.pdf", "> 前のメール"} {
		if !strings.Contains(scr, want) {
			t.Errorf("buffer lacks %q:\n%s", want, scr)
		}
	}
	// editorleaf として描く（モード行にファイル名＝件名）
	l.Draw(context.Background())
	if es := leaftest.EditorText(); !strings.Contains(es, "見積書を添付します") || !strings.Contains(strings.ReplaceAll(es, " ", ""), "見積書の送付.eml") {
		t.Errorf("editor screen:\n%s", es)
	}
	// 読み取り専用：状態ディレクトリの preview/ の下の 0444 のファイル
	path := l.EditBuffer().GetPath()
	if !l.EditBuffer().IsReadonly() || !strings.HasPrefix(path, filepath.Join(e.StateDir, "preview")+"/") {
		t.Errorf("readonly %v path %s", l.EditBuffer().IsReadonly(), path)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o444 {
		t.Errorf("file %v %v", st, err)
	}
	// 表示したら既読にする
	e.Until(l, "seen", func() bool {
		for _, c := range e.Core.Calls() {
			if strings.HasPrefix(c, "SetFlags ["+string(text)+"] +[\\Seen]") {
				return true
			}
		}
		return false
	})
	// 初めて読んだメールの差出人は送受信の履歴に（宛先の補完の候補）
	e.Until(l, "history", func() bool {
		h := addrhist.Entries()
		return len(h) == 1 && h[0].Address == "sato@example.jp" && h[0].Received == 1
	})
	// すべてのヘッダ
	l.DispatchKey(leaftest.Key("Alt+h"))
	if !strings.Contains(l.Text(), "X-Mailer: テスト") {
		t.Errorf("all headers:\n%s", l.Text())
	}
	// 前のファイルは片付ける
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("old file left: %v", err)
	}
	// HTML はテキストにして表示し、スクリプト・画像の URL は出さない
	l.Show(html)
	e.Until(l, "html", func() bool { return strings.Contains(l.Text(), "こんにちは") })
	scr = l.Text()
	if strings.Contains(scr, "alert") || strings.Contains(scr, "track.png") || !strings.Contains(scr, "[画像]") ||
		!strings.Contains(scr, "詳しく <https://example.invalid/x>") || !strings.Contains(scr, "HTML をテキストにして表示") {
		t.Errorf("html:\n%s", scr)
	}
	// 返信は識別子だけを送る（ge のキーに足したメール用のキー）
	l.DispatchKey(leaftest.Key("Alt+a"))
	r := e.Requests()
	if len(r) != 1 || r[0].Dest != "mailcomposeleaf" || !reflect.DeepEqual(r[0].Data, mailcore.ComposeRequest{Kind: mailcore.DraftReplyAll, Source: html}) {
		t.Errorf("requests %+v", r)
	}
}

func TestSaveAttachmentAndEvents(t *testing.T) {
	e, text, _ := setup(t)
	dir := t.TempDir()
	SaveDir = dir
	t.Cleanup(func() { SaveDir = "" })
	l := newLeaf(t, e)
	l.Show(text)
	e.Until(l, "message", func() bool { return l.msg != nil })
	// 添付の行にカーソルを置いて C-c C-s
	row := -1
	for i, s := range l.Lines() {
		if strings.HasPrefix(s, "[1] 見積書.pdf") {
			row = i
		}
	}
	l.GotoLine(row, 0)
	e.Prompt.Answers = []string{filepath.Join(dir, "見積書.pdf")}
	l.DispatchKey(leaftest.Key("Ctrl+C"))
	l.DispatchKey(leaftest.Key("Ctrl+S"))
	path := filepath.Join(dir, "見積書.pdf")
	e.Until(l, "saved", func() bool { b, _ := os.ReadFile(path); return string(b) == "%PDF-1.4 dummy" })
	// 既にあれば確かめる（いいえなら書かない）
	os.WriteFile(path, []byte("old"), 0600)
	e.Prompt.Answers = []string{path}
	e.Prompt.Yes = false
	l.SaveAttachment()
	l.Draw(context.Background())
	if b, _ := os.ReadFile(path); string(b) != "old" {
		t.Error("overwritten without confirmation")
	}
	if a := e.Prompt.Asked; !strings.Contains(a[len(a)-1], "上書きしますか") {
		t.Errorf("asked %v", a)
	}
	// ディレクトリを指定したらその中に元の名前で
	e.Prompt.Answers = []string{dir + "/sub"}
	os.Mkdir(dir+"/sub", 0700)
	l.SaveAttachment()
	e.Until(l, "saved in dir", func() bool { _, err := os.Stat(dir + "/sub/見積書.pdf"); return err == nil })

	// 削除の通知
	e.Core.Emit(mailcore.Event{Kind: mailcore.EventMessagesRemoved, Messages: []mailcore.MessageID{text}})
	e.Until(l, "removed notice", func() bool { return strings.Contains(l.Text(), "削除・移動されました") })
	// 古い ID
	e.Core.Gate = nil
	l.Show("home:INBOX#999")
	e.Until(l, "not found", func() bool { return strings.Contains(l.Text(), "見つかりません") })
	// 閉じたら窓のディレクトリを消す
	d := l.Dir()
	l.WillClose()
	if _, err := os.Stat(d); !os.IsNotExist(err) {
		t.Errorf("pane dir left: %v", err)
	}
}

func TestNotBlockingAndWorkspace(t *testing.T) {
	e, text, _ := setup(t)
	e.Core.Gate = make(chan struct{})
	l := newLeaf(t, e)
	done := make(chan struct{})
	go func() {
		l.Show(text)
		l.Draw(context.Background())
		l.DispatchKey(leaftest.Key("Down"))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("UI goroutine was blocked by Core")
	}
	close(e.Core.Gate)
	e.Until(l, "message", func() bool { return l.msg != nil })
	l.ToggleHeaders()
	b, _ := l.MarshalWorkspaceData()
	var d map[string]any
	json.Unmarshal(b, &d)
	if d["message"] != string(text) || d["allHeaders"] != true || len(d) != 2 {
		t.Errorf("saved %s", b)
	}
	l2 := newLeaf(t, e)
	l2.UnmarshalWorkspaceData(b)
	// ge は選ばれていない Leaf の Resume を呼ばないことがある：最初の描画で読み込みを始める
	e.Until(l2, "restored", func() bool { return l2.msg != nil && l2.Message() == text && strings.Contains(l2.Text(), "X-Mailer") })
}

func TestDefaultKeysValid(t *testing.T) {
	ui.KeyErrors = nil
	New(NewLeafType(nil), DefaultKeys)
	if len(ui.KeyErrors) > 0 {
		t.Errorf("invalid keys: %v", ui.KeyErrors)
	}
}

// C-c C-o：添付の行なら状態ディレクトリの open/ に取り出して（0600）開く。実行できるファイル
// かもしれなければ確かめる。xdg-open が無ければ理由を出す。
func TestOpenAttachment(t *testing.T) {
	e, text, _ := setup(t)
	inbox := e.Core.Boxes["home"][0].ID
	sh := e.Core.AddMail(inbox, &fakecore.Mail{
		Summary:     mailcore.Summary{Envelope: mailcore.Envelope{Subject: "スクリプト"}},
		Text:        "どうぞ",
		Parts:       []mailcore.Part{{ID: "2", ContentType: "application/octet-stream", Filename: "run.txt", Size: 20}},
		Attachments: map[mailcore.PartID][]byte{"2": []byte("#!/bin/sh\necho hi\n")},
	})
	var opened []string
	old := Opener
	Opener = func(p string) error { opened = append(opened, p); return nil }
	t.Cleanup(func() { Opener = old })
	l := newLeaf(t, e)
	open := func(id mailcore.MessageID) {
		t.Helper()
		l.Show(id)
		e.Until(l, "message", func() bool {
			return l.msg != nil && l.id == id && l.msg.Summary.Envelope.Subject != "" && len(l.attRows) > 0 && !l.loading
		})
		for row := range l.attRows {
			l.GotoLine(row, 0)
		}
		l.DispatchKey(leaftest.Key("Ctrl+C"))
		l.DispatchKey(leaftest.Key("Ctrl+O"))
	}
	open(text)
	e.Until(l, "opened", func() bool { return len(opened) == 1 })
	p := opened[0]
	if !strings.HasPrefix(p, filepath.Join(e.StateDir, "open")+string(filepath.Separator)) || filepath.Base(p) != "見積書.pdf" {
		t.Errorf("path %s", p)
	}
	if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v %v", st, err)
	}
	if b, _ := os.ReadFile(p); string(b) != "%PDF-1.4 dummy" {
		t.Errorf("content %q", b)
	}
	// 中身が "#!" で始まる：確かめて、いいえなら開かない
	e.Prompt.Yes = false
	open(sh)
	e.Until(l, "asked", func() bool {
		a := e.Prompt.Asked
		return len(a) > 0 && strings.Contains(a[len(a)-1], "実行できるファイル")
	})
	if len(opened) != 1 {
		t.Errorf("opened without confirmation: %v", opened)
	}
	// xdg-open が無い
	Opener = func(string) error {
		return errors.New("xdg-open がありません（添付は C-c C-s で保存できます）")
	}
	open(text)
	e.Until(l, "error", func() bool { return strings.Contains(e.LastEcho(), "xdg-open がありません") })
	if !risky("a.EXE", nil) || risky("a.pdf", []byte("%PDF")) || !risky("a", []byte{0x7f, 'E', 'L', 'F'}) {
		t.Error("risky")
	}
}

// 本文の窓の削除も C-/（端末からは C-_）で元に戻せる。
func TestUndoDelete(t *testing.T) {
	e, text, _ := setup(t)
	trash := e.Core.AddMailbox("home", "Trash", mailcore.UseTrash)
	l := newLeaf(t, e)
	l.Show(text)
	e.Until(l, "message", func() bool { return l.msg != nil })
	l.Delete()
	e.Until(l, "deleted", func() bool { return strings.Contains(e.LastEcho(), "削除しました") })
	if len(e.Core.Mails[trash]) != 1 {
		t.Fatal("not in Trash")
	}
	k, err := keychord.Decode("Ctrl+_")
	if err != nil {
		t.Fatal(err)
	}
	l.DispatchKey(*tcell.NewEventKey(k.Key, k.Str, k.Mod))
	e.Until(l, "undone", func() bool {
		return strings.Contains(e.LastEcho(), "元に戻しました（削除）: 1 通を INBOX へ")
	})
	if len(e.Core.Mails[trash]) != 0 || len(e.Core.Mails["home:INBOX"]) != 2 {
		t.Errorf("mails %v", e.Core.Mails)
	}
}

// 送信済みのメールの Cc・Bcc を本文の窓に出す。無ければ行ごと出さない。
func TestShowCcBcc(t *testing.T) {
	e, text, _ := setup(t)
	sentBox := e.Core.AddMailbox("home", "Sent", mailcore.UseSent)
	id := e.Core.AddMail(sentBox, &fakecore.Mail{
		Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "お知らせ",
			From: []mailcore.Address{{Address: "me@example.jp"}},
			To:   []mailcore.Address{{Address: "sato@example.jp"}},
			Cc:   []mailcore.Address{{Name: "鈴木", Address: "suzuki@example.jp"}},
			Bcc:  []mailcore.Address{{Name: "秘密", Address: "hidden@example.org"}, {Address: "log@example.jp"}}},
			Flags: []mailcore.Flag{mailcore.FlagSeen}},
		Text: "送った本文",
	})
	l := newLeaf(t, e)
	l.Show(id)
	e.Until(l, "sent message", func() bool { return strings.Contains(l.Text(), "送った本文") })
	if s := l.Text(); !strings.Contains(s, "Cc:      鈴木 <suzuki@example.jp>\nBcc:     秘密 <hidden@example.org>, log@example.jp\n") {
		t.Errorf("sent message:\n%s", s)
	}
	l.Show(text)
	e.Until(l, "message", func() bool { return strings.Contains(l.Text(), "見積書を添付します") })
	if strings.Contains(l.Text(), "Bcc:") {
		t.Errorf("Bcc line without Bcc:\n%s", l.Text())
	}
}

// 前回の画面の記録のアカウントが設定に無い（id を変えた）ときは、エラーでなく選ぶよう促し、記録からも消す。
func TestRestoreMissingAccount(t *testing.T) {
	e, text, _ := setup(t)
	l := newLeaf(t, e)
	if err := l.UnmarshalWorkspaceData(json.RawMessage(`{"message":"gone:INBOX#1.12"}`)); err != nil {
		t.Fatal(err)
	}
	e.Until(l, "forgotten", func() bool { return l.id == "" && !l.loading })
	if l.loadErr != nil || !strings.Contains(l.Text(), i18n.T("list.choose.message")) {
		t.Errorf("err %v text %q", l.loadErr, l.Text())
	}
	if b, _ := l.MarshalWorkspaceData(); strings.Contains(string(b), "gone") {
		t.Errorf("saved %s", b)
	}
	l.Show(text)
	e.Until(l, "message", func() bool { return l.msg != nil })

	// アカウントはあってメールだけ無いときは、今までどおりエラー
	l2 := newLeaf(t, e)
	l2.UnmarshalWorkspaceData(json.RawMessage(`{"message":"home:INBOX#1.999"}`))
	e.Until(l2, "error", func() bool { return l2.loadErr != nil })
}

// Reply-To は From と違うときだけ出す。
func TestShowReplyTo(t *testing.T) {
	e, _, _ := setup(t)
	box := e.Core.AddMailbox("home", "Archive/返信先", "")
	add := func(text, replyTo string) mailcore.MessageID {
		return e.Core.AddMail(box, &fakecore.Mail{Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "件",
			From: []mailcore.Address{{Name: "店", Address: "shop@example.jp"}}, ReplyTo: []mailcore.Address{{Address: replyTo}}}}, Text: text})
	}
	other, same := add("違う返信先", "guest@example.org"), add("同じ返信先", "Shop@example.jp")
	l := newLeaf(t, e)
	l.Show(other)
	e.Until(l, "other", func() bool { return strings.Contains(l.Text(), "違う返信先") })
	if s := l.Text(); !strings.Contains(s, "From:    店 <shop@example.jp>\nReply-To: guest@example.org\n") {
		t.Errorf("message:\n%s", s)
	}
	l.Show(same)
	e.Until(l, "same", func() bool { return strings.Contains(l.Text(), "同じ返信先") })
	if strings.Contains(l.Text(), "Reply-To") {
		t.Errorf("message:\n%s", l.Text())
	}
}

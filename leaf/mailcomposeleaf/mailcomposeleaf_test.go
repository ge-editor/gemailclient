package mailcomposeleaf

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ge-editor/gecore/screen"

	"github.com/ge-editor/gemailclient/leaf/internal/addrhist"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// fakeCompose は Composer と DraftStore の偽物。
type fakeCompose struct {
	fwd   string // 転送の添付のパス
	mu    sync.Mutex
	saved map[mailcore.MessageID]mailcore.Draft
	n     int
	calls []string
	gate  chan struct{}
}

func (f *fakeCompose) wait(ctx context.Context) error {
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

func (f *fakeCompose) call(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *fakeCompose) NewDraft(ctx context.Context, a mailcore.AccountID) (mailcore.Draft, error) {
	f.call("NewDraft " + string(a))
	return mailcore.Draft{Account: a, From: mailcore.Address{Name: "私", Address: "me@example.jp"}}, f.wait(ctx)
}

func (f *fakeCompose) ReplyDraft(ctx context.Context, to mailcore.MessageID, all bool) (mailcore.Draft, error) {
	f.call("ReplyDraft " + string(to))
	if err := f.wait(ctx); err != nil {
		return mailcore.Draft{}, err
	}
	k := mailcore.DraftReply
	if all {
		k = mailcore.DraftReplyAll
	}
	return mailcore.Draft{Account: "home", From: mailcore.Address{Address: "me@example.jp"}, Kind: k, InReplyTo: to,
		To: []mailcore.Address{{Name: "山田", Address: "yamada@example.jp"}}, Subject: "Re: 打ち合わせ",
		Body: "\n\n山田 さんは書きました:\n> 明日の件", InReplyToHeader: "orig@example.jp", References: []string{"orig@example.jp"}}, nil
}

func (f *fakeCompose) ForwardDraft(ctx context.Context, msg mailcore.MessageID) (mailcore.Draft, error) {
	f.call("ForwardDraft " + string(msg))
	return mailcore.Draft{Account: "home", Kind: mailcore.DraftForward, InReplyTo: msg, Subject: "Fwd: x",
		Attachments: []mailcore.DraftAttachment{{Path: f.fwd, Name: "元の名前.pdf", ContentType: "application/pdf"}}}, nil
}

func (f *fakeCompose) Save(ctx context.Context, d mailcore.Draft, replace mailcore.MessageID) (mailcore.MessageID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	id := mailcore.MessageID("home:Drafts#" + string(rune('0'+f.n)))
	f.calls = append(f.calls, "Save replace="+string(replace)+" -> "+string(id))
	if f.saved == nil {
		f.saved = map[mailcore.MessageID]mailcore.Draft{}
	}
	delete(f.saved, replace)
	f.saved[id] = d
	return id, nil
}

func (f *fakeCompose) Load(ctx context.Context, id mailcore.MessageID) (mailcore.Draft, error) {
	f.call("Load " + string(id))
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.saved[id]
	if !ok {
		return mailcore.Draft{}, &mailcore.Error{Kind: mailcore.KindNotFound}
	}
	return d, nil
}

func (f *fakeCompose) Discard(ctx context.Context, id mailcore.MessageID) error {
	f.call("Discard " + string(id))
	return nil
}

func (f *fakeCompose) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// fakeSender は Sender の偽物。
type fakeSender struct {
	mu        sync.Mutex
	submitted []mailcore.Draft
	drafts    []mailcore.MessageID
	watchers  []chan mailcore.SendJob
	retries   []string
}

func (s *fakeSender) Submit(ctx context.Context, d mailcore.Draft, draft mailcore.MessageID) (mailcore.SendJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.submitted = append(s.submitted, d)
	s.drafts = append(s.drafts, draft)
	return mailcore.SendJob{ID: "job1", Account: d.Account, State: mailcore.SendQueued, Subject: d.Subject}, nil
}
func (s *fakeSender) Job(context.Context, mailcore.SendJobID) (mailcore.SendJob, error) {
	return mailcore.SendJob{}, nil
}
func (s *fakeSender) Jobs(context.Context) ([]mailcore.SendJob, error) { return nil, nil }
func (s *fakeSender) Retry(_ context.Context, id mailcore.SendJobID, force bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.retries = append(s.retries, string(id))
	return nil
}
func (s *fakeSender) Cancel(context.Context, mailcore.SendJobID) error { return nil }
func (s *fakeSender) Watch() (<-chan mailcore.SendJob, func()) {
	ch := make(chan mailcore.SendJob, 16)
	s.mu.Lock()
	s.watchers = append(s.watchers, ch)
	s.mu.Unlock()
	return ch, func() {}
}
func (s *fakeSender) push(j mailcore.SendJob) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.watchers {
		w <- j
	}
}

func setup(t *testing.T) (*leaftest.Env, *fakeCompose, *fakeSender, *Leaf) {
	e := leaftest.Setup(t, 70, 20)
	e.Core.AddAccount("home", "自宅", "me@example.jp")
	e.Core.AddAccount("work", "会社", "taro@company.example")
	fc, fs := &fakeCompose{}, &fakeSender{}
	fc.fwd = filepath.Join(t.TempDir(), "a.pdf")
	os.WriteFile(fc.fwd, []byte("%PDF"), 0o600)
	e.Env.Composer, e.Env.Drafts = fc, fc
	e.Env.Senders["home"] = fs
	e.Env.Senders["work"] = fs
	l := newLeaf(t)
	return e, fc, fs, l
}

func newLeaf(t *testing.T) *Leaf {
	l := New(NewLeafType(nil), DefaultKeys)
	l.Resize(screen.Rect{Width: leaftest.EditorW, Height: leaftest.EditorH})
	l.Active(true)
	t.Cleanup(func() { l.WillClose(); l.Run.Wait() }) // 残った処理が終わってから ui の差し替えを戻す
	return l
}

func keys(l *Leaf, names ...string) {
	for _, n := range names {
		l.DispatchKey(leaftest.Key(n))
	}
}

// edit はバッファの old を new にする（ge のキーが無いテストでの編集）。
func edit(t *testing.T, l *Leaf, old, new string) {
	t.Helper()
	text := l.Text()
	if !strings.Contains(text, old) {
		t.Fatalf("%q not in\n%s", old, text)
	}
	if err := l.ReplaceAllBytes([]byte(strings.Replace(text, old, new, 1))); err != nil {
		t.Fatal(err)
	}
}

func row(l *Leaf, prefix string) int {
	for i, s := range l.Lines() {
		if strings.HasPrefix(s, prefix) {
			return i
		}
	}
	return -1
}

func TestReplyEditSaveAndSend(t *testing.T) {
	e, fc, fs, l := setup(t)
	handled, focus := handle(NewLeafType(nil).(*ui.LeafType), l, "compose", mailcore.ComposeRequest{Kind: mailcore.DraftReply, Source: "home:INBOX#1"})
	if !handled || !focus {
		t.Fatalf("handle %v %v", handled, focus)
	}
	e.Until(l, "reply draft", func() bool { return l.ready })
	text := l.Text()
	for _, want := range []string{"From: me@example.jp\n", "To: 山田 <yamada@example.jp>\n", "Cc: \n", "Subject: Re: 打ち合わせ\n\n", "> 明日の件"} {
		if !strings.Contains(text, want) {
			t.Errorf("draft lacks %q:\n%s", want, text)
		}
	}
	// 状態ディレクトリの compose/ の下の 0600 のファイルと、返信元を持つ .json
	path := l.Path()
	if filepath.Dir(path) != filepath.Join(e.StateDir, "compose") || !IsDraftFile(path) || l.EditBuffer().GetPath() != path {
		t.Errorf("path %s", path)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("file %v %v", st, err)
	}
	if m, err := readMeta(path); err != nil || m.InReplyTo != "home:INBOX#1" || m.InReplyToHeader != "orig@example.jp" || m.Kind != mailcore.DraftReply {
		t.Errorf("meta %+v %v", m, err)
	}
	// 宛先があるので本文の先頭にカーソル
	if got := l.CursorRowIndex(); got != row(l, "Subject:")+2 {
		t.Errorf("cursor row %d", got)
	}
	// editorleaf として描く（モード行にファイル名）
	l.Draw(context.Background())
	if es := strings.ReplaceAll(leaftest.EditorText(), " ", ""); !strings.Contains(es, filepath.Base(path)) || !strings.Contains(es, "Re:打ち合わせ") {
		t.Errorf("editor screen:\n%s", leaftest.EditorText())
	}
	edit(t, l, "Subject: Re: 打ち合わせ\n\n", "Subject: Re: 打ち合わせ\n\n了解しました。")
	edit(t, l, "Cc: \n", "Cc: 佐藤 <sato@example.jp>\n")
	// C-x C-s：ファイルに保存し、Drafts にも保存（2 回目は前の版を置き換える）
	keys(l, "Ctrl+X", "Ctrl+S")
	e.Until(l, "saved", func() bool { return l.meta.Draft != "" && !l.saving })
	if b, _ := os.ReadFile(path); !strings.Contains(string(b), "了解しました。") {
		t.Errorf("file not saved: %s", b)
	}
	// ge が保存の前に作るバックアップは残さない
	if m, _ := filepath.Glob(path + ".~*"); len(m) != 0 {
		t.Errorf("backups left: %v", m)
	}
	edit(t, l, "了解しました。", "了解しました。よろしくお願いします。")
	keys(l, "Ctrl+X", "Ctrl+S")
	e.Until(l, "saved again", func() bool { return l.meta.Draft == "home:Drafts#2" && !l.saving })
	if c := fc.Calls(); c[len(c)-1] != "Save replace=home:Drafts#1 -> home:Drafts#2" {
		t.Errorf("calls %v", c)
	}
	if m, _ := readMeta(path); m.Draft != "home:Drafts#2" {
		t.Errorf("meta draft %s", m.Draft)
	}
	if !strings.Contains(e.LastEcho(), "下書きを保存しました") {
		t.Errorf("echo %q", e.LastEcho())
	}
	// C-c C-c：確かめる → Submit に下書き ID を渡す
	e.Prompt.Yes = true
	keys(l, "Ctrl+C", "Ctrl+C")
	e.Until(l, "submitted", func() bool { return l.job != nil })
	if h := addrhist.Entries(); len(h) == 0 || h[0].Sent != 1 {
		t.Errorf("history %+v", h)
	}
	fs.mu.Lock()
	d, draft := fs.submitted[0], fs.drafts[0]
	fs.mu.Unlock()
	if draft != "home:Drafts#2" || len(d.Cc) != 1 || d.Cc[0].Name != "佐藤" || d.InReplyToHeader != "orig@example.jp" ||
		d.Kind != mailcore.DraftReply || !strings.HasPrefix(d.Body, "了解しました。よろしく") || d.Account != "home" {
		t.Errorf("submitted %+v draft %s", d, draft)
	}
	// ジョブの状態を知らせ、送信できたら返信元に \Answered
	fs.push(mailcore.SendJob{ID: "job1", Account: "home", State: mailcore.SendSending})
	e.Until(l, "sending", func() bool { return strings.Contains(e.LastEcho(), "送信中") })
	fs.push(mailcore.SendJob{ID: "job1", Account: "home", State: mailcore.SendSaved})
	e.Until(l, "sent", func() bool { return l.Sent() && e.LastEcho() == "送信しました" })
	e.Until(l, "answered", func() bool {
		for _, c := range e.Core.Calls() {
			if c == "SetFlags [home:INBOX#1] +[\\Answered] -[]" {
				return true
			}
		}
		return false
	})
	// 送信後：ファイルを消し、バッファは読み取り専用
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("draft file left: %v", err)
	}
	if _, err := os.Stat(metaPath(path)); !os.IsNotExist(err) {
		t.Errorf("meta file left: %v", err)
	}
	if !l.EditBuffer().IsReadonly() {
		t.Error("editable after sending")
	}
	// 送信後の Workspace には下書きを残さない
	b, _ := l.MarshalWorkspaceData()
	if string(b) != "{}" {
		t.Errorf("workspace after send %s", b)
	}
}

func TestValidationMovesCursor(t *testing.T) {
	e, fc, fs, l := setup(t)
	l.Start(mailcore.ComposeRequest{Kind: mailcore.DraftNew})
	e.Until(l, "new draft", func() bool { return l.ready })
	// 宛先が無いので To の行にカーソル
	to := row(l, "To:")
	if c := fc.Calls(); c[0] != "NewDraft home" || l.CursorRowIndex() != to || l.GetRowsPos().ColIndex != len("To: ") {
		t.Errorf("calls %v cursor %+v", c, l.GetRowsPos())
	}
	// 宛先なし
	l.GotoLine(0, 0)
	keys(l, "Ctrl+C", "Ctrl+C")
	if e.LastEcho() != "宛先がありません" || l.CursorRowIndex() != to {
		t.Errorf("echo %q row %d", e.LastEcho(), l.CursorRowIndex())
	}
	// 形の崩れたアドレス：その行にカーソル
	edit(t, l, "Cc: \n", "Cc: bad address\n")
	edit(t, l, "To: \n", "To: a@example.com\n")
	l.GotoLine(0, 0)
	l.Send()
	if !strings.Contains(e.LastEcho(), "Cc のアドレスが正しくありません") || l.CursorRowIndex() != row(l, "Cc:") {
		t.Errorf("echo %q row %d", e.LastEcho(), l.CursorRowIndex())
	}
	edit(t, l, "Cc: bad address\n", "Cc:\n")
	// 知らないヘッダ
	edit(t, l, "Subject: \n", "Subject: 件名\nX-Foo: 1\n")
	l.GotoLine(0, 0)
	l.Send()
	if !strings.Contains(e.LastEcho(), "知らないヘッダです: x-foo") || l.CursorRowIndex() != row(l, "X-Foo:") {
		t.Errorf("echo %q row %d", e.LastEcho(), l.CursorRowIndex())
	}
	edit(t, l, "X-Foo: 1\n", "")
	// 添付（C-c C-a）：ヘッダの最後に Attach: の行を足す。ディレクトリは添付しない
	dir := t.TempDir()
	p := filepath.Join(dir, "資料.txt")
	os.WriteFile(p, []byte("hello"), 0o600)
	e.Prompt.Answers = []string{p, dir}
	keys(l, "Ctrl+C", "Ctrl+A")
	keys(l, "Ctrl+C", "Ctrl+A")
	if !strings.Contains(l.Text(), "Subject: 件名\nAttach: "+p+"\n\n") || !strings.Contains(e.LastEcho(), "ディレクトリ") {
		t.Errorf("attach %q\n%s", e.LastEcho(), l.Text())
	}
	// 無いファイルの Attach: の行
	edit(t, l, "Attach: "+p+"\n", "Attach: "+p+"\nAttach: "+dir+"/none.txt\n")
	l.GotoLine(0, 0)
	l.Send()
	if !strings.Contains(e.LastEcho(), "添付するファイルがありません") || l.CursorRowIndex() != row(l, "Attach: "+dir+"/none") {
		t.Errorf("echo %q row %d", e.LastEcho(), l.CursorRowIndex())
	}
	edit(t, l, "Attach: "+dir+"/none.txt\n", "")
	// 差出人を別のアカウントのアドレスにすると、そのアカウントで送る
	edit(t, l, "From: 私 <me@example.jp>", "From: 太郎 <taro@company.example>")
	e.Prompt.Yes = true
	l.Send()
	e.Until(l, "submitted", func() bool { fs.mu.Lock(); defer fs.mu.Unlock(); return len(fs.submitted) == 1 })
	fs.mu.Lock()
	d := fs.submitted[0]
	fs.mu.Unlock()
	if d.Account != "work" || d.From.Name != "太郎" || len(d.Attachments) != 1 || d.Attachments[0].Name != "資料.txt" || d.Subject != "件名" {
		t.Errorf("submitted %+v", d)
	}
}

func TestNoSender(t *testing.T) {
	e, _, fs, l := setup(t)
	delete(e.Env.Senders, "home")
	l.Start(mailcore.ComposeRequest{Kind: mailcore.DraftNew})
	e.Until(l, "new draft", func() bool { return l.ready })
	edit(t, l, "To: \n", "To: a@example.com\n")
	e.Prompt.Yes = true
	l.Send()
	e.Until(l, "no smtp", func() bool { return strings.Contains(e.LastEcho(), "アカウント 自宅 に送信（SMTP）") })
	if l.sending || len(fs.submitted) != 0 {
		t.Error("submitted without a sender")
	}
}

func TestBusyAndDiscard(t *testing.T) {
	e, fc, _, l := setup(t)
	l.Start(mailcore.ComposeRequest{Kind: mailcore.DraftForward, Source: "home:INBOX#3"})
	e.Until(l, "forward", func() bool { return l.ready })
	if !strings.Contains(l.Text(), "Attach: "+fc.fwd+"\n") || !strings.Contains(filepath.Base(l.Path()), "forward-") {
		t.Errorf("forward:\n%s", l.Text())
	}
	if l.busy() {
		t.Error("busy before editing")
	}
	edit(t, l, "Subject: Fwd: x", "Subject: Fwd: x（確認）")
	if !l.busy() {
		t.Fatal("not busy after editing")
	}
	// 添付の元の名前は .json から引く
	if d, herr := parseDraft(l.Text(), l.meta, nil, false); herr != nil || len(d.Attachments) != 1 || d.Attachments[0].Name != "元の名前.pdf" || d.Attachments[0].ContentType != "application/pdf" {
		t.Errorf("attachments %+v %v", d.Attachments, herr)
	}
	// 保存して、やめる（保存した下書きとファイルも消す）
	l.SaveDraft()
	e.Until(l, "saved", func() bool { return l.meta.Draft != "" && !l.saving })
	id, path := l.meta.Draft, l.Path()
	e.Prompt.Yes = true
	keys(l, "Ctrl+C", "Ctrl+K")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		found := false
		for _, c := range fc.Calls() {
			if c == "Discard "+string(id) {
				found = true
			}
		}
		if found {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("draft file left: %v", err)
	}
	if l.ready || l.EditBuffer().GetPath() == path {
		t.Errorf("not discarded: ready %v path %s", l.ready, l.EditBuffer().GetPath())
	}
}

func TestNotBlockingAndRestore(t *testing.T) {
	e, fc, _, l := setup(t)
	fc.gate = make(chan struct{})
	done := make(chan struct{})
	go func() {
		l.Start(mailcore.ComposeRequest{Kind: mailcore.DraftReply, Source: "home:INBOX#1"})
		l.Draw(context.Background())
		l.DispatchKey(leaftest.Key("a"))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("UI goroutine was blocked")
	}
	if !strings.Contains(l.Text(), "準備中") {
		t.Errorf("text:\n%s", l.Text())
	}
	close(fc.gate)
	e.Until(l, "ready", func() bool { return l.ready })
	edit(t, l, "> 明日の件", "途中まで\n> 明日の件")
	keys(l, "Ctrl+X", "Ctrl+S")
	e.Until(l, "saved", func() bool { return l.meta.Draft != "" && !l.saving })
	b, _ := l.MarshalWorkspaceData()
	var d map[string]string
	json.Unmarshal(b, &d)
	if d["file"] != l.Path() || len(d) != 1 {
		t.Errorf("saved %s", b)
	}
	l2 := newLeaf(t)
	l2.UnmarshalWorkspaceData(b)
	// ge は選ばれていない Leaf の Resume を呼ばないことがある：最初の描画で開く
	e.Until(l2, "restored", func() bool { return l2.ready })
	if l2.Text() != l.Text() || l2.meta.Draft != l.meta.Draft || !strings.Contains(l2.Text(), "途中まで") {
		t.Errorf("restored %q", l2.Text())
	}
	// 無くなったファイル
	l3 := newLeaf(t)
	l3.UnmarshalWorkspaceData(json.RawMessage(`{"file":"` + filepath.Join(e.StateDir, "compose", "none.eml") + `"}`))
	l3.Draw(context.Background())
	if l3.ready || !strings.Contains(l3.Text(), "前の下書きを開けません") {
		t.Errorf("missing file: %q", l3.Text())
	}
}

func TestAutoSaveOnClose(t *testing.T) {
	e, fc, _, l := setup(t)
	l.Start(mailcore.ComposeRequest{Kind: mailcore.DraftNew})
	e.Until(l, "ready", func() bool { return l.ready })
	edit(t, l, "To: \n", "To: a@example.com\n")
	l.WillClose()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		for _, c := range fc.Calls() {
			if strings.HasPrefix(c, "Save replace=") {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("not saved on close: %v", fc.Calls())
}

func TestParseDraft(t *testing.T) {
	text := "From: me@example.jp\nTo: a@example.com,\n  b@example.com\nSubject: 件名\n\n本文\n\n"
	d, herr := parseDraft(text, meta{Account: "home"}, nil, true)
	if herr != nil || len(d.To) != 2 || d.Body != "本文" || d.Subject != "件名" || d.Account != "home" {
		t.Errorf("%+v %v", d, herr)
	}
	for _, c := range []struct {
		text string
		line int
		msg  string
	}{
		{"From: me@example.jp\nSubject: a\nSubject: b\n\n", 2, "Subject が 2 つ"},
		{"From: me@example.jp\n本文だけ\n", 1, "ヘッダの形"},
		{"From: \nTo: a@example.com\n\n", 0, "差出人"},
		{"From: me@example.jp\nTo: a@example.com <b>\n\n", 1, "To のアドレス"},
	} {
		_, herr := parseDraft(c.text, meta{}, nil, true)
		if herr == nil || herr.Line != c.line || !strings.Contains(herr.Msg, c.msg) {
			t.Errorf("%q: %+v", c.text, herr)
		}
	}
	if IsDraftFile("/etc/passwd") {
		t.Error("IsDraftFile")
	}
	_ = mailenv.StateDir
}

func TestDefaultKeysValid(t *testing.T) {
	leaftest.Setup(t, 10, 10)
	ui.KeyErrors = nil
	New(NewLeafType(nil), DefaultKeys)
	if len(ui.KeyErrors) > 0 {
		t.Errorf("invalid keys: %v", ui.KeyErrors)
	}
	_ = errors.New
}

// 一覧で Drafts の下書きを続けて選んでも、変えていない窓を使い回す（窓を増やさない）。
func TestOpenDraftsReusesPane(t *testing.T) {
	e, fc, _, l := setup(t)
	typ := l.Type.(*ui.LeafType)
	fc.saved = map[mailcore.MessageID]mailcore.Draft{
		"home:Drafts#1": {Account: "home", From: mailcore.Address{Address: "me@example.jp"}, Subject: "一つ目", Body: "a\n"},
		"home:Drafts#2": {Account: "home", From: mailcore.Address{Address: "me@example.jp"}, Subject: "二つ目", Body: "b\n"},
	}
	open := func(id mailcore.MessageID, subject string) {
		t.Helper()
		// 窓を開けない（テストに RootTree が無い）ので、新しい窓が要れば false になる
		if done, _ := handle(typ, l, "compose", mailcore.ComposeRequest{Kind: mailcore.DraftNew, Draft: id}); !done {
			t.Fatalf("%s: needed a new pane", id)
		}
		e.Until(l, string(id), func() bool { return l.ready && strings.Contains(l.Text(), "Subject: "+subject) })
	}
	open("home:Drafts#1", "一つ目")
	first := l.Path()
	if l.busy() {
		t.Error("busy right after opening a saved draft")
	}
	open("home:Drafts#2", "二つ目")
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Errorf("first draft file left: %v", err)
	}
	open("home:Drafts#1", "一つ目")
	// 変えた窓は使い回さない
	edit(t, l, "a\n", "a（変更）\n")
	if done, _ := handle(typ, l, "compose", mailcore.ComposeRequest{Kind: mailcore.DraftNew, Draft: "home:Drafts#2"}); done {
		t.Error("edited pane was replaced")
	}
	if !strings.Contains(l.Text(), "a（変更）") {
		t.Errorf("edited text lost:\n%s", l.Text())
	}
}

// 送信前の確認：宛先の一覧、重複を除く、外部のドメイン、添付の書き忘れ、件名なし。
func TestSendCheck(t *testing.T) {
	e, _, fs, l := setup(t)
	l.Start(mailcore.ComposeRequest{Kind: mailcore.DraftNew})
	e.Until(l, "new draft", func() bool { return l.ready })
	edit(t, l, "To: \n", "To: a@example.jp, B@Example.jp, x@other.example\n")
	edit(t, l, "Cc: \n", "Cc: b@example.jp, c@sub.example.jp\n")
	edit(t, l, "Bcc: \n", "Bcc: a@example.jp\n")
	text := l.Text()
	if err := l.ReplaceAllBytes([]byte(text + "資料を添付します。\n> 前の添付は不要\n")); err != nil {
		t.Fatal(err)
	}
	e.Prompt.Yes = false
	l.Send()
	a := e.Prompt.Asked
	if len(a) == 0 {
		t.Fatal("not asked")
	}
	q := a[len(a)-1]
	for _, want := range []string{
		"4 件の宛先に送信しますか?（To: a@example.jp, B@Example.jp, x@other.example / Cc: c@sub.example.jp）",
		// 差出人（fakecore のアカウントの address）が見本のドメインなので、それも注意に出す
		"【注意】差出人が見本のアドレス（me@example.jp。accounts.toml の address）／件名なし／本文に「添付」とあるが添付ファイルなし／外部ドメイン 1 件: x@other.example／重複を除く: b@example.jp（Cc）, a@example.jp（Bcc）",
	} {
		if !strings.Contains(q, want) {
			t.Errorf("prompt lacks %q:\n%s", want, q)
		}
	}
	// はい：重複を除いて送る
	e.Prompt.Yes = true
	edit(t, l, "Subject: \n", "Subject: 資料\n")
	l.Send()
	e.Until(l, "submitted", func() bool { fs.mu.Lock(); defer fs.mu.Unlock(); return len(fs.submitted) == 1 })
	fs.mu.Lock()
	d := fs.submitted[0]
	fs.mu.Unlock()
	if len(d.To) != 3 || len(d.Cc) != 1 || len(d.Bcc) != 0 {
		t.Errorf("submitted to %v cc %v bcc %v", d.To, d.Cc, d.Bcc)
	}
	q = e.Prompt.Asked[len(e.Prompt.Asked)-1]
	if strings.Contains(q, "件名なし") || !strings.Contains(q, "【注意】") || !strings.HasPrefix(q, "4 件の宛先に送信しますか?") {
		t.Errorf("second prompt %s", q)
	}
	// 注意が無ければ宛先と問いだけ。引用・署名の中の「添付」は見ない
	d2 := mailcore.Draft{From: mailcore.Address{Address: "me@home.arpa"}, To: []mailcore.Address{{Address: "a@home.arpa"}},
		Subject: "x", Body: "> 添付します\nよろしく\n-- \n添付ファイルは…\n"}
	if p := confirmPrompt(d2, check(&d2)); p != "1 件の宛先に送信しますか?（To: a@home.arpa） " {
		t.Errorf("plain prompt %q", p)
	}
	// 差出人だけが見本のドメイン
	d2.From.Address, d2.To[0].Address = "me@example.jp", "a@example.jp"
	if p := confirmPrompt(d2, check(&d2)); p != "1 件の宛先に送信しますか?（To: a@example.jp） 【注意】差出人が見本のアドレス（me@example.jp。accounts.toml の address） " {
		t.Errorf("example from %q", p)
	}
	// 狭い窓（幅 40）では長すぎるので、問いは件数と注意の数だけ。注意と宛先は全部ポップアップの内訳に
	c := sendConfirmation(d2, check(&d2), func() {})
	if ui.ConfirmFits(c.Full, 40) || !ui.ConfirmFits(c.Short, 40) || c.Short != "1 件に送りますか?（注意 1） " {
		t.Errorf("short %q (full %q)", c.Short, c.Full)
	}
	if len(c.Details) != 2 || !strings.Contains(c.Details[0], "差出人が見本のアドレス") || c.Details[1] != "To: a@example.jp" {
		t.Errorf("details %q", c.Details)
	}
}

func TestRetryPrompt(t *testing.T) {
	j := mailcore.SendJob{Server: "smtp.real.jp:465", From: "me@example.jp"}
	if got := retryPrompt(j, false); got != "送り直しますか?（今の設定の SMTP smtp.real.jp:465 で送ります。差出人は作ったときの me@example.jp のままです。【注意】差出人が見本のアドレスです。新しく作って送ってください） " {
		t.Errorf("retry %q", got)
	}
	j.From = "ge@home.arpa"
	if got := retryPrompt(j, true); got != "二重に届くかもしれません。送り直しますか?（今の設定の SMTP smtp.real.jp:465 で送ります。差出人は作ったときの ge@home.arpa のままです） " {
		t.Errorf("force %q", got)
	}
}

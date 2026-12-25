package gemail

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ge-editor/editorleaf/editbuffer"
	"github.com/ge-editor/gecore/screen"
	"github.com/ge-editor/gecore/tree"

	"github.com/ge-editor/gemailclient/leaf/internal/fakecore"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailcomposeleaf"
	"github.com/ge-editor/gemailclient/leaf/maildirleaf"
	"github.com/ge-editor/gemailclient/leaf/maillistleaf"
	"github.com/ge-editor/gemailclient/leaf/mailmode"
	"github.com/ge-editor/gemailclient/leaf/mailpreviewleaf"
	"github.com/ge-editor/gemailclient/mailcore"
)

// fakeDrafts は Composer と DraftStore の偽物。
type fakeDrafts struct {
	mu    sync.Mutex
	saved map[mailcore.MessageID]mailcore.Draft
	n     int
}

func (f *fakeDrafts) NewDraft(_ context.Context, a mailcore.AccountID) (mailcore.Draft, error) {
	return mailcore.Draft{Account: a, From: mailcore.Address{Address: "me@example.jp"}}, nil
}
func (f *fakeDrafts) ReplyDraft(_ context.Context, to mailcore.MessageID, _ bool) (mailcore.Draft, error) {
	return mailcore.Draft{Account: "home", From: mailcore.Address{Address: "me@example.jp"},
		To: []mailcore.Address{{Address: "sato@example.jp"}}, Subject: "Re: x", InReplyTo: to}, nil
}
func (f *fakeDrafts) ForwardDraft(_ context.Context, _ mailcore.MessageID) (mailcore.Draft, error) {
	return mailcore.Draft{Account: "home", Subject: "Fwd: x"}, nil
}
func (f *fakeDrafts) Save(_ context.Context, d mailcore.Draft, _ mailcore.MessageID) (mailcore.MessageID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	id := mailcore.MessageID(fmt.Sprintf("home:Drafts#%d", 100+f.n))
	f.saved[id] = d
	return id, nil
}
func (f *fakeDrafts) Load(_ context.Context, id mailcore.MessageID) (mailcore.Draft, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.saved[id]
	if !ok {
		return mailcore.Draft{}, &mailcore.Error{Kind: mailcore.KindNotFound}
	}
	return d, nil
}
func (f *fakeDrafts) Discard(context.Context, mailcore.MessageID) error { return nil }

// fakeSender は送るとすぐ Sent・Saved を知らせる。
type fakeSender struct {
	mu sync.Mutex
	ch []chan mailcore.SendJob
}

func (s *fakeSender) Submit(_ context.Context, d mailcore.Draft, _ mailcore.MessageID) (mailcore.SendJob, error) {
	j := mailcore.SendJob{ID: "job1", Account: d.Account, State: mailcore.SendQueued}
	go func() {
		time.Sleep(10 * time.Millisecond)
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, c := range s.ch {
			for _, st := range []mailcore.SendState{mailcore.SendSent, mailcore.SendSaved} {
				j.State = st
				c <- j
			}
		}
	}()
	return j, nil
}
func (s *fakeSender) Job(context.Context, mailcore.SendJobID) (mailcore.SendJob, error) {
	return mailcore.SendJob{}, nil
}
func (s *fakeSender) Jobs(context.Context) ([]mailcore.SendJob, error)      { return nil, nil }
func (s *fakeSender) Retry(context.Context, mailcore.SendJobID, bool) error { return nil }
func (s *fakeSender) Cancel(context.Context, mailcore.SendJobID) error      { return nil }
func (s *fakeSender) Watch() (<-chan mailcore.SendJob, func()) {
	c := make(chan mailcore.SendJob, 16)
	s.mu.Lock()
	s.ch = append(s.ch, c)
	s.mu.Unlock()
	return c, func() {}
}

// rootDrawer は表示中の RootTree の窓をすべて描く（leaftest.Until 用）。
type rootDrawer struct{}

func (rootDrawer) Draw(ctx context.Context) bool {
	tree.GetRootTree().ForEachLeaf(func(l tree.Leaf) bool { l.Draw(ctx); return true })
	return true
}
func (rootDrawer) Resize(screen.Rect) {}

func modeOf(eb *editbuffer.EditBuffer) string {
	if eb == nil || eb.GetLangMode() == nil {
		return ""
	}
	return (*eb.GetLangMode()).Name()
}

func dispatch(dest, behavior string, data any) {
	ui.Dispatch(dest, behavior, tree.ActiveOrFirstLeaf, data, func(bool, error) {})
}

func layout() string { return fmt.Sprint(leafNames(findCurrent())) }

func findCurrent() *tree.RootTreeStruct { return tree.CurrentRootTree() }

func current[T any](name string) T {
	var zero T
	l, ok := ui.FindByName(name, nil).(T)
	if !ok {
		return zero
	}
	return l
}

func setupSwap(t *testing.T) (*leaftest.Env, *fakeDrafts, mailcore.MessageID, mailcore.MessageID) {
	e, _, _ := setupTree(t)
	fd := &fakeDrafts{saved: map[mailcore.MessageID]mailcore.Draft{
		"home:Drafts#1": {Account: "home", From: mailcore.Address{Address: "me@example.jp"},
			To: []mailcore.Address{{Address: "sato@example.jp"}}, Subject: "下書き", Body: "書きかけ\n"},
	}}
	e.Env.Composer, e.Env.Drafts = fd, fd
	e.Env.Senders["home"] = &fakeSender{}
	inbox := e.Core.AddMailbox("home", "INBOX", mailcore.UseInbox)
	m1 := e.Core.AddMail(inbox, &fakecore.Mail{Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "一通目"}}, Text: "本文 1"})
	m2 := e.Core.AddMail(inbox, &fakecore.Mail{Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "二通目"}}, Text: "本文 2"})
	if err := OpenMail(); err != nil {
		t.Fatal(err)
	}
	dispatch(mailpreviewleaf.Name, "show-message", mailcore.ShowMessageRequest{Message: m1})
	e.Until(rootDrawer{}, "m1", func() bool {
		return strings.Contains(leaftest.EditorText()+e.Text(), "本文 1") || previewShows(e, m1)
	})
	return e, fd, m1, m2
}

// previewShows は本文の窓に id のメールの本文が出ているか。読み込み中はしばらく前のメールの本文が
// 残る（ちらつかないように）ので、ID だけでなく本文もそのメールのものかを見る。
func previewShows(e *leaftest.Env, id mailcore.MessageID) bool {
	p := current[*mailpreviewleaf.Leaf](mailpreviewleaf.Name)
	return p != nil && p.Message() == id && strings.Contains(p.Text(), e.Core.Mail(id).Text)
}

var (
	withPreview = fmt.Sprint([]string{maildirleaf.Name, maillistleaf.Name, mailpreviewleaf.Name})
	withCompose = fmt.Sprint([]string{maildirleaf.Name, maillistleaf.Name, mailcomposeleaf.Name})
)

// 一覧で下書きを選ぶと、本文の窓が作成に入れ替わる（分割しない）。変えていなければ、
// 別のメールを選ぶと本文に戻る。書きかけなら戻さずに知らせる。やめると本文に戻る。
func TestDraftReplacesPreview(t *testing.T) {
	e, _, m1, m2 := setupSwap(t)
	if m := modeOf(current[*mailpreviewleaf.Leaf](mailpreviewleaf.Name).EditBuffer()); m != mailmode.Name {
		t.Errorf("preview mode %s", m)
	}
	dispatch(mailcomposeleaf.Name, "compose", mailcore.ComposeRequest{Kind: mailcore.DraftNew, Draft: "home:Drafts#1"})
	if got := layout(); got != withCompose {
		t.Fatalf("after selecting a draft: %s", got)
	}
	c := current[*mailcomposeleaf.Leaf](mailcomposeleaf.Name)
	e.Until(rootDrawer{}, "draft", func() bool { return strings.Contains(c.Text(), "Subject: 下書き") })
	if m := modeOf(c.EditBuffer()); m != mailmode.Name {
		t.Errorf("compose mode %s", m)
	}

	// 変えていない：別のメールを選ぶと本文の窓に戻る
	dispatch(mailpreviewleaf.Name, "show-message", mailcore.ShowMessageRequest{Message: m2})
	if got := layout(); got != withPreview {
		t.Fatalf("after selecting a mail: %s", got)
	}
	e.Until(rootDrawer{}, "m2", func() bool { return previewShows(e, m2) })
	if m, _ := filepath.Glob(filepath.Join(e.StateDir, "compose", "*.eml")); len(m) != 0 {
		t.Errorf("draft files left: %v", m)
	}

	// 書きかけ：本文の窓は入れ替えない
	dispatch(mailcomposeleaf.Name, "compose", mailcore.ComposeRequest{Kind: mailcore.DraftNew, Draft: "home:Drafts#1"})
	c = current[*mailcomposeleaf.Leaf](mailcomposeleaf.Name)
	e.Until(rootDrawer{}, "draft again", func() bool { return strings.Contains(c.Text(), "Subject: 下書き") })
	if err := c.ReplaceAllBytes([]byte(strings.Replace(c.Text(), "書きかけ", "書きかけ（続き）", 1))); err != nil {
		t.Fatal(err)
	}
	dispatch(mailpreviewleaf.Name, "show-message", mailcore.ShowMessageRequest{Message: m1})
	if got := layout(); got != withCompose {
		t.Fatalf("edited draft was replaced: %s", got)
	}
	if !strings.Contains(e.LastEcho(), "書きかけ") {
		t.Errorf("echo %q", e.LastEcho())
	}
	// やめると本文の窓に戻り、入れ替える前のメール（m2）を表示する
	e.Prompt.Yes = true
	c.Discard()
	if got := layout(); got != withPreview {
		t.Fatalf("after discard: %s", got)
	}
	e.Until(rootDrawer{}, "back to m2", func() bool { return previewShows(e, m2) })
}

// 本文の窓で返信すると、その窓が作成になり、送って Sent に保存したら本文に戻る。
func TestReplyInPreviewAndSend(t *testing.T) {
	e, _, m1, _ := setupSwap(t)
	dispatch(mailcomposeleaf.Name, "compose", mailcore.ComposeRequest{Kind: mailcore.DraftReply, Source: m1})
	if got := layout(); got != withCompose {
		t.Fatalf("reply: %s", got)
	}
	c := current[*mailcomposeleaf.Leaf](mailcomposeleaf.Name)
	e.Until(rootDrawer{}, "reply", func() bool { return strings.Contains(c.Text(), "Subject: Re: x") })
	e.Prompt.Yes = true
	c.Send()
	e.Until(rootDrawer{}, "sent and back", func() bool { return layout() == withPreview && previewShows(e, m1) })

	// 作業領域：入れ替えた窓であることも保存する
	dispatch(mailcomposeleaf.Name, "compose", mailcore.ComposeRequest{Kind: mailcore.DraftNew})
	c = current[*mailcomposeleaf.Leaf](mailcomposeleaf.Name)
	e.Until(rootDrawer{}, "new", func() bool { return strings.Contains(c.Text(), "Subject:") })
	b, err := c.MarshalWorkspaceData()
	if err != nil || !strings.Contains(string(b), `"inPreview":true`) || !strings.Contains(string(b), string(m1)) {
		t.Errorf("workspace data %s %v", b, err)
	}
}

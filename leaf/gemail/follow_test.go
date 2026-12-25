package gemail

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ge-editor/gecore/tree"

	"github.com/ge-editor/gemailclient/leaf/internal/fakecore"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/leaf/mailcomposeleaf"
	"github.com/ge-editor/gemailclient/leaf/maildirleaf"
	"github.com/ge-editor/gemailclient/leaf/maillistleaf"
	"github.com/ge-editor/gemailclient/leaf/mailpreviewleaf"
	"github.com/ge-editor/gemailclient/mailcore"
)

func activeName() string { return tree.GetActiveTree().GetLeaf().LeafType().Name() }

func activate(name string) { tree.SetActiveTree(tree.TreeOfLeaf(ui.FindByName(name, nil))) }

func count(e *leaftest.Env, prefix string) int {
	n := 0
	for _, c := range e.Core.Calls() {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

// カーソルが当たると隣の窓に表示し（窓は移らず、既読にしない）、Enter でその窓に移って既読にする。
// 押し続けて通り過ぎた行は読まない。
func TestFollowCursorAndEnter(t *testing.T) {
	e, _, _ := setupTree(t)
	inbox := e.Core.AddMailbox("home", "INBOX", mailcore.UseInbox)
	var ids []mailcore.MessageID
	for i := 0; i < 30; i++ {
		ids = append(ids, e.Core.AddMail(inbox, &fakecore.Mail{Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: fmt.Sprintf("件名%02d", i)}}, Text: fmt.Sprintf("本文 %02d", i)}))
	}
	for i := 0; i < 20; i++ {
		e.Core.AddMailbox("home", fmt.Sprintf("box%02d", i), "")
	}
	last := e.Core.AddMailbox("home", "zzz", "")
	z := e.Core.AddMail(last, &fakecore.Mail{Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "最後の箱"}}, Text: "本文 z"})
	if err := OpenMail(); err != nil {
		t.Fatal(err)
	}
	ui.FollowDelay = 50 * time.Millisecond // 元に戻すのは leaftest.Setup
	activate(maildirleaf.Name)
	dir := current[*maildirleaf.Leaf](maildirleaf.Name)
	list := current[*maillistleaf.Leaf](maillistleaf.Name)
	e.Until(rootDrawer{}, "mailboxes", func() bool { return strings.Contains(e.Text(), "box19") })
	press := func(l tree.Leaf, key string) {
		l.DispatchKey(leaftest.Key(key))
		l.Draw(context.Background())
	}

	// メールボックスの窓：INBOX に止まると一覧に出る。窓は移らず、本文もまだ出さない
	press(dir, "Down")
	e.Until(rootDrawer{}, "inbox", func() bool { return list.Current() == ids[29] })
	if activeName() != maildirleaf.Name || count(e, "Message ") != 0 {
		t.Fatalf("active %s calls %v", activeName(), e.Core.Calls())
	}
	// 端まで通り過ぎる：読むのは最後の 1 つだけ
	before := count(e, "List ")
	for i := 0; i < 25; i++ {
		press(dir, "Down")
	}
	e.Until(rootDrawer{}, "last box", func() bool { return list.Current() == z })
	if n := count(e, "List ") - before; n != 1 {
		t.Errorf("%d lists while passing", n)
	}
	press(dir, "Home")
	press(dir, "Down")
	press(dir, "Enter") // 止まるのを待たずに Enter
	if activeName() != maillistleaf.Name {
		t.Fatalf("after Enter: %s", activeName())
	}

	// 一覧の窓：カーソルのメールが本文に出る。既読にはしない
	e.Until(rootDrawer{}, "first mail", func() bool { return previewShows(e, ids[29]) })
	before = count(e, "Message ")
	for i := 0; i < 20; i++ {
		press(list, "Down")
	}
	e.Until(rootDrawer{}, "mail 09", func() bool { return previewShows(e, ids[9]) })
	if n := count(e, "Message ") - before; n != 1 {
		t.Errorf("%d messages while passing", n)
	}
	if activeName() != maillistleaf.Name || count(e, "SetFlags ") != 0 {
		t.Errorf("active %s calls %v", activeName(), e.Core.Calls())
	}

	// Enter：本文の窓に移り、読み直さずに既読にする
	before = count(e, "Message ")
	press(list, "Enter")
	if activeName() != mailpreviewleaf.Name {
		t.Fatalf("after Enter: %s", activeName())
	}
	e.Until(rootDrawer{}, "seen", func() bool { return e.Core.Mail(ids[9]).Summary.Has(mailcore.FlagSeen) })
	if n := count(e, "Message ") - before; n != 0 || count(e, "SetFlags ") != 1 {
		t.Errorf("%d reloads, calls %v", n, e.Core.Calls())
	}
}

// 本文の窓が作成に入れ替わっているときは、カーソルを動かしても入れ替えず、窓も増やさない。
func TestFollowKeepsCompose(t *testing.T) {
	e, _, m1, _ := setupSwap(t)
	dispatch(mailcomposeleaf.Name, "compose", mailcore.ComposeRequest{Kind: mailcore.DraftNew})
	c := current[*mailcomposeleaf.Leaf](mailcomposeleaf.Name)
	e.Until(rootDrawer{}, "new", func() bool { return strings.Contains(c.Text(), "Subject:") })
	dispatch(mailpreviewleaf.Name, "show-message", mailcore.ShowMessageRequest{Message: m1, Follow: true})
	if got := layout(); got != withCompose {
		t.Errorf("layout %s", got)
	}
}

// 遅い読み込みの途中で別のメールに移ったら、古い結果で上書きせず、通り過ぎた分も読まない。
func TestFollowSlowLoad(t *testing.T) {
	e, _, m1, m2 := setupSwap(t)
	inbox := e.Core.Mail(m1).Summary.Mailbox
	m3 := e.Core.AddMail(inbox, &fakecore.Mail{Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "三通目"}}, Text: "本文 3"})
	ui.WaitAll()
	follow := func(id mailcore.MessageID) {
		dispatch(mailpreviewleaf.Name, "show-message", mailcore.ShowMessageRequest{Message: id, Follow: true})
	}
	n2, n3 := count(e, "Message "+string(m2)), count(e, "Message "+string(m3))
	e.Core.Gate = make(chan struct{})
	follow(m2)
	for i := 0; i < 10; i++ {
		follow(m3)
		follow(m1)
	}
	follow(m3)
	close(e.Core.Gate)
	e.Until(rootDrawer{}, "m3", func() bool { return previewShows(e, m3) })
	if a, b := count(e, "Message "+string(m2))-n2, count(e, "Message "+string(m3))-n3; a != 1 || b != 1 {
		t.Errorf("loads m2 %d m3 %d", a, b)
	}
	// 残りの処理が全部終わっても、古い結果に戻らない
	ui.WaitAll()
	rootDrawer{}.Draw(context.Background())
	if !previewShows(e, m3) {
		t.Error("an old result replaced m3")
	}
	if e.Core.Mail(m3).Summary.Has(mailcore.FlagSeen) || e.Core.Mail(m2).Summary.Has(mailcore.FlagSeen) {
		t.Error("followed mail was marked seen")
	}
}

package maillistleaf

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/ge-editor/gemailclient/leaf/internal/fakecore"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/leaf/internal/ui"
	"github.com/ge-editor/gemailclient/mailcore"
)

func ad(name, addr string) mailcore.Address { return mailcore.Address{Name: name, Address: addr} }

func TestParty(t *testing.T) {
	type as = []mailcore.Address
	info := boxInfo{
		accounts: []mailcore.Account{{ID: "home", Address: ad("自分", "me@example.jp")}, {ID: "work", Address: ad("", "me@work.example")}},
		uses: map[mailcore.MailboxID]mailcore.SpecialUse{"in": mailcore.UseInbox, "dr": mailcore.UseDrafts,
			"se": mailcore.UseSent, "tr": mailcore.UseTrash},
	}
	me, yamada, sato := ad("自分", "ME@example.jp"), ad("山田", "yamada@example.org"), ad("", "sato@example.org")
	for _, c := range []struct {
		name string
		box  mailcore.MailboxID
		env  mailcore.Envelope
		want string
	}{
		{"inbox from", "in", mailcore.Envelope{From: as{yamada}, ReplyTo: as{yamada}, To: as{me}}, "山田"},
		{"no reply-to", "in", mailcore.Envelope{From: as{sato}, To: as{me}}, "sato@example.org"},
		{"reply-to", "in", mailcore.Envelope{From: as{yamada}, ReplyTo: as{ad("佐藤", "sato@example.net")}, To: as{me}}, "佐藤"},
		{"inbox own mail", "in", mailcore.Envelope{From: as{me}, To: as{yamada}}, "自分"},
		{"mailing list", "in", mailcore.Envelope{From: as{yamada}, ReplyTo: as{ad("会", "List@example.net")}, To: as{ad("", "list@example.net")}}, "山田"},
		{"newsletter", "in", mailcore.Envelope{From: as{ad("店", "news@mail.shop.example")}, ReplyTo: as{ad("", "r-123@shop.example")}}, "店"},
		{"web form", "in", mailcore.Envelope{From: as{ad("問い合わせ", "form@example.jp")}, ReplyTo: as{ad("", "guest@example.org")}, To: as{me}}, "guest@example.org"},
		{"draft", "dr", mailcore.Envelope{From: as{me}, To: as{yamada, sato, me}}, "山田 他2"},
		{"draft cc", "dr", mailcore.Envelope{From: as{me}, Cc: as{sato}}, "sato@example.org"},
		{"draft bcc", "dr", mailcore.Envelope{From: as{me}, Bcc: as{yamada}}, "山田"},
		{"draft empty", "dr", mailcore.Envelope{From: as{me}}, "（宛先なし）"},
		{"sent as another address", "se", mailcore.Envelope{From: as{ad("", "alias@example.jp")}, To: as{yamada}}, "山田"},
		{"trash own", "tr", mailcore.Envelope{From: as{ad("", "me@work.example")}, To: as{yamada}}, "山田"},
		{"trash received", "tr", mailcore.Envelope{From: as{yamada}, To: as{me}}, "山田"},
		{"nothing", "in", mailcore.Envelope{}, ""},
	} {
		if got := info.partyText(mailcore.Summary{Mailbox: c.box, Envelope: c.env}); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	long := mailcore.Summary{Mailbox: "se", Envelope: mailcore.Envelope{To: as{ad("とても長い名前の人", "a@b"), sato}}}
	if got := info.partyCell(long, 12); ui.Width(got) != 12 || !strings.HasSuffix(strings.TrimRight(got, " "), "… 他1") {
		t.Errorf("narrow cell %q", got)
	}
}

func sent(subject, to string, day int, flags ...mailcore.Flag) *fakecore.Mail {
	m := mail(subject, "自分", day, append(flags, mailcore.FlagSeen)...)
	m.Summary.Envelope.From[0].Address = "me@example.jp"
	m.Summary.Envelope.To = []mailcore.Address{ad(to, "to@example.org")}
	m.Summary.InternalDate = time.Date(2026, 12, day, 9, 0, 0, 0, time.UTC)
	return m
}

// 下書きは「未読だけ」でも全部出し、宛先を見せる。U では切り替わらず、ほかのメールボックスの設定は残る。
func TestDraftsIgnoreUnreadOnly(t *testing.T) {
	e, inbox, _ := setup(t)
	drafts := e.Core.AddMailbox("home", "Drafts", mailcore.UseDrafts)
	e.Core.AddMail(drafts, sent("書きかけ", "山田", 14, mailcore.FlagDraft))
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "inbox", func() bool { return strings.Contains(e.Text(), "見積書") })
	l.DispatchKey(leaftest.Key("U"))
	e.Until(l, "unread only", func() bool { return len(l.items) == 1 && !l.loading })
	l.ShowMailbox(drafts)
	e.Until(l, "drafts", func() bool { return len(l.items) == 1 && !l.loading })
	if s := e.Text(); !strings.Contains(s, "書きかけ") || !strings.Contains(s, "山田") || strings.Contains(s, "[未読のみ]") {
		t.Errorf("drafts:\n%s", s)
	}
	l.DispatchKey(leaftest.Key("U"))
	if !l.unread || l.loading {
		t.Errorf("U in Drafts changed the setting: unread %v loading %v", l.unread, l.loading)
	}
	l.ShowMailbox(inbox)
	e.Until(l, "inbox again", func() bool { return len(l.items) == 1 && !l.loading })
	if s := e.Text(); !strings.Contains(s, "[未読のみ]") {
		t.Errorf("inbox again:\n%s", s)
	}
}

// 送信済みの差出人順は宛先順になる。絞り込みは表示している相手に効く。
func TestSentSortAndFilter(t *testing.T) {
	e, inbox, _ := setup(t)
	box := e.Core.AddMailbox("home", "Sent", mailcore.UseSent)
	e.Core.AddMail(box, sent("一", "山田", 14))
	e.Core.AddMail(box, sent("二", "佐藤", 15))
	l := newLeaf(t, e)
	l.sortKey = mailcore.SortFrom
	l.ShowMailbox(box)
	e.Until(l, "sent", func() bool { return len(l.items) == 2 && !l.loading })
	if !strings.Contains(e.Text(), "宛先順") || l.query(0, 1).Sort != mailcore.SortTo {
		t.Errorf("sort %v\n%s", l.query(0, 1).Sort, e.Text())
	}
	typeText(l, "佐藤")
	if v := l.visible(); len(v) != 1 || v[0].Envelope.Subject != "二" {
		t.Errorf("filtered %+v", v)
	}
	l.ShowMailbox(inbox)
	e.Until(l, "inbox", func() bool { return len(l.items) == 3 && !l.loading })
	if !strings.Contains(e.Text(), "差出人順") || l.query(0, 1).Sort != mailcore.SortFrom {
		t.Errorf("inbox sort:\n%s", e.Text())
	}
}

// 検索結果では、メールごとに元のメールボックスで相手を決める。
func TestPartyInSearch(t *testing.T) {
	e, inbox, _ := setup(t)
	box := e.Core.AddMailbox("home", "Sent", mailcore.UseSent)
	e.Core.AddMail(inbox, mail("受けた件", "鈴木", 14))
	e.Core.AddMail(box, sent("送った件", "山田", 15))
	l := newLeaf(t, e)
	l.ShowMailbox(inbox)
	e.Until(l, "inbox", func() bool { return len(l.items) == 4 })
	id, err := e.Core.Search(context.Background(), mailcore.SearchScope{Account: "home"}, mailcore.Criteria{Text: "た件"})
	if err != nil {
		t.Fatal(err)
	}
	l.ShowSearch(id, "検索")
	e.Until(l, "results", func() bool { return len(l.items) == 2 && !l.loading })
	if s := e.Text(); !strings.Contains(s, "山田") || !strings.Contains(s, "鈴木") || strings.Contains(s, "自分") {
		t.Errorf("results:\n%s", s)
	}
}

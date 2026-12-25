package mailcomposeleaf

import (
	"context"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/mailenv"
	"github.com/ge-editor/gemailclient/mailcore"
)

// jobSender は Job でジョブを返す fakeSender（読み直した後の Sender）。
type jobSender struct {
	*fakeSender
	job mailcore.SendJob
}

func (s *jobSender) Job(context.Context, mailcore.SendJobID) (mailcore.SendJob, error) {
	return s.job, nil
}

// 設定を読み直しても作成中の下書きは残り、送信待ちのジョブは新しい Sender で見張り直す。
func TestReloadKeepsDraftAndRewatches(t *testing.T) {
	e, _, fs, l := setup(t)
	l.Start(mailcore.ComposeRequest{Kind: mailcore.DraftNew})
	e.Until(l, "new draft", func() bool { return l.ready })
	edit(t, l, "To: \n", "To: a@example.jp\n")
	edit(t, l, "Subject: \n", "Subject: 読み直し\n")
	before := l.Text()

	// 送る前に読み直す：下書きはそのまま
	if err := mailenv.Reload(func(old *mailenv.Env) (*mailenv.Env, bool, error) { c := *old; return &c, true, nil }); err != nil {
		t.Fatal(err)
	}
	e.Until(l, "reload event", func() bool { return true })
	if l.Text() != before || !l.ready {
		t.Fatalf("draft changed after reload:\n%s", l.Text())
	}

	// 送信待ちのまま読み直す
	e.Prompt.Yes = true
	l.Send()
	e.Until(l, "submitted", func() bool { fs.mu.Lock(); defer fs.mu.Unlock(); return len(fs.submitted) == 1 })
	e.Until(l, "job", func() bool { return l.job != nil })
	fs2 := &jobSender{fakeSender: &fakeSender{}, job: mailcore.SendJob{ID: "job1", Account: "home", State: mailcore.SendQueued}}
	if err := mailenv.Reload(func(old *mailenv.Env) (*mailenv.Env, bool, error) {
		c := *old
		c.Senders = map[mailcore.AccountID]mailcore.Sender{"home": fs2, "work": fs2}
		return &c, false, nil
	}); err != nil {
		t.Fatal(err)
	}
	e.Until(l, "rewatch", func() bool { fs2.mu.Lock(); defer fs2.mu.Unlock(); return len(fs2.watchers) == 1 })
	fs2.push(mailcore.SendJob{ID: "job1", Account: "home", State: mailcore.SendSaved})
	e.Until(l, "sent via the new sender", func() bool { return l.Sent() })
}

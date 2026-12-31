package mailenv

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ge-editor/gemailclient/mailcore"
)

type accountsCore struct{ mailcore.Core }

func (accountsCore) Accounts(context.Context) ([]mailcore.Account, error) {
	return []mailcore.Account{{ID: "home", DisplayName: "自宅"}, {ID: "work"}}, nil
}

// 名前が空なら、また知らないアカウントなら ID を出す。
func TestAccountName(t *testing.T) {
	for id, want := range map[mailcore.AccountID]string{"home": "自宅", "work": "work", "gone": "gone"} {
		if got := AccountName(t.Context(), accountsCore{}, id); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}

func TestReload(t *testing.T) {
	old := &Env{ContactsPath: "old"}
	Set(old)
	defer Set(nil)
	var got []EnvEvent
	defer Listen(func(ev EnvEvent) { got = append(got, ev) })()

	// 作り直している間、Wait は待ち、Current は nil
	release := make(chan struct{})
	waited := make(chan *Env)
	done := make(chan error)
	go func() {
		done <- Reload(func(o *Env) (*Env, bool, error) {
			if o != old {
				t.Error("old env not passed")
			}
			<-release
			return &Env{ContactsPath: "new"}, true, nil
		})
	}()
	for Current() != nil {
		time.Sleep(time.Millisecond)
	}
	go func() { e, _ := Wait(context.Background()); waited <- e }()
	select {
	case <-waited:
		t.Fatal("Wait returned while reloading")
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if e := <-waited; e.ContactsPath != "new" {
		t.Errorf("Wait got %q", e.ContactsPath)
	}
	if len(got) != 1 || !got[0].Reloaded || !got[0].CoreChanged {
		t.Errorf("events %+v", got)
	}

	// 失敗したら今の Env のまま、知らせない
	cur := Current()
	if err := Reload(func(*Env) (*Env, bool, error) { return nil, false, errors.New("bad") }); err == nil {
		t.Error("no error")
	}
	if Current() != cur || len(got) != 1 {
		t.Errorf("env changed after a failed reload (%d events)", len(got))
	}
	// Env がまだ無ければ何もしない
	Set(nil)
	if err := Reload(func(*Env) (*Env, bool, error) { t.Error("called"); return nil, false, nil }); err != nil {
		t.Error(err)
	}
	// 案内
	SetNotice("x")
	SetNotice("x") // 同じなら知らせない
	if Notice() != "x" || len(got) != 2 || !got[1].Notice {
		t.Errorf("notice %q %+v", Notice(), got)
	}
	SetNotice("")
}

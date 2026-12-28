package account

import (
	"reflect"
	"testing"

	"github.com/ge-editor/gemailclient/mailcore"
)

func TestSameStore(t *testing.T) {
	acct := func(id, server, user string) Account {
		return Account{ID: id, IMAP: Server{Server: server, Username: user}}
	}
	c := &Config{Accounts: []Account{acct("a", "127.0.0.1:1143", "info"), acct("b", "127.0.0.1:1143", "info"),
		acct("c", "127.0.0.1:1143", "other"), acct("d", "imap.example.jp:993", "info")}}
	want := map[mailcore.AccountID][]string{"a": {"a", "b"}, "b": {"a", "b"}, "c": {"c"}, "d": {"d"}}
	if got := c.SameStore(); !reflect.DeepEqual(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

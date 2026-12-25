package ui

import (
	"errors"
	"net"
	"testing"

	"github.com/ge-editor/keychord"

	"github.com/ge-editor/gemailclient/mailcore"
)

func TestBindReportsErrors(t *testing.T) {
	KeyErrors = nil
	km := keychord.NewRootNode()
	Bind(km, "Alt+v")(func() {})
	Bind(km, "NoSuchKey+++")(func() {})
	if len(KeyErrors) != 1 {
		t.Errorf("KeyErrors %v", KeyErrors)
	}
	KeyErrors = nil
}

func TestFitWrapSize(t *testing.T) {
	if got := Fit("日本語の件名", 7); got != "日本語…" {
		t.Errorf("Fit %q", got)
	}
	if got := Fit("ab", 4); got != "ab  " {
		t.Errorf("Fit %q", got)
	}
	if got := Wrap("あいうえお\tx", 4); len(got) != 5 || got[0] != "あい" || got[4] != "x" {
		t.Errorf("Wrap %q", got)
	}
	if Size(1500) != "1.5K" || Size(999) != "999B" || Size(25*1024*1024) != "25M" {
		t.Errorf("Size %q %q %q", Size(1500), Size(999), Size(25*1024*1024))
	}
	var c Cursor
	c.Move(10, 5, 3)
	if c.Sel != 4 || c.Top != 2 {
		t.Errorf("cursor %+v", c)
	}
}

func TestShortReason(t *testing.T) {
	op := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}
	for _, c := range []struct {
		err  error
		want string
	}{
		{nil, ""},
		{&mailcore.Error{Kind: mailcore.KindUnavailable, Op: "Connect", Err: op}, "connection refused"},
		{&mailcore.Error{Kind: mailcore.KindUnavailable, Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("i/o timeout")}}, "i/o timeout"},
		{&mailcore.Error{Kind: mailcore.KindAuth, Op: "Connect", Err: &mailcore.Error{Kind: mailcore.KindAuth, Err: errors.New("NO authentication failed")}}, "NO authentication failed"},
		{errors.New("plain"), "plain"},
	} {
		if got := ShortReason(c.err); got != c.want {
			t.Errorf("ShortReason(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

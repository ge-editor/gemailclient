package idn

import "testing"

func TestIDN(t *testing.T) {
	a, err := ASCII("info@例え.jp")
	if err != nil || a != "info@xn--r8jz45g.jp" {
		t.Errorf("ASCII %q %v", a, err)
	}
	if u := Unicode(a); u != "info@例え.jp" {
		t.Errorf("Unicode %q", u)
	}
	if a, _ := ASCII("x@Bücher.DE"); a != "x@xn--bcher-kva.de" {
		t.Errorf("mixed case %q", a)
	}
	if a, err := ASCII("me@example.jp"); a != "me@example.jp" || err != nil {
		t.Error("ascii")
	}
	if _, err := ASCII("山田@example.jp"); err != ErrLocalPart {
		t.Errorf("local part %v", err)
	}
	if u := Unicode("a@xn--zz-broken.jp"); u == "" {
		t.Error("broken")
	}
	if u := Unicode("plain@example.jp"); u != "plain@example.jp" {
		t.Error("plain")
	}
}

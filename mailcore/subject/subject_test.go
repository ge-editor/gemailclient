package subject

import "testing"

func TestReplySubject(t *testing.T) {
	for in, want := range map[string]string{
		"会議":               "Re: 会議",
		"Re: 会議":           "Re: 会議",
		"RE: Re: 会議":       "Re: 会議",
		"AW: Antw: Termin": "Re: Termin",
		"SV: möte":         "Re: möte",
		"Re[2]: x":         "Re: x",
		"Re(3): x":         "Re: x",
		"Re^2: x":          "Re: x",
		"返信：見積":            "Re: 見積",
		"回复: 你好":           "Re: 你好",
		"Отв: привет":      "Re: привет",
		"Re: Fwd: 資料":      "Re: Fwd: 資料",
		"Fwd: 資料":          "Re: Fwd: 資料",
		"R: something":     "Re: R: something", // 1 文字は受けない
		"Report: Q4":       "Re: Report: Q4",
		"  re :  spaced  ": "Re: spaced",
		"":                 "Re: ",
	} {
		if got := ReplySubject(in); got != want {
			t.Errorf("ReplySubject(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestForwardSubject(t *testing.T) {
	for in, want := range map[string]string{
		"資料":         "Fwd: 資料",
		"FW: 資料":     "Fwd: 資料",
		"WG: Fwd: x": "Fwd: x",
		"TR: x":      "Fwd: x",
		"転送: x":      "Fwd: x",
		"Re: x":      "Fwd: Re: x",
	} {
		if got := ForwardSubject(in); got != want {
			t.Errorf("ForwardSubject(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBase(t *testing.T) {
	for in, want := range map[string]string{
		"Re: AW: [ml:12] Fwd: Hello": "hello",
		"[ML] Re: Hello (fwd)":       "hello",
		"hello":                      "hello",
		"Report: x":                  "report: x",
	} {
		if got := Base(in); got != want {
			t.Errorf("Base(%q) = %q, want %q", in, got, want)
		}
	}
	if !Has("aw: x", Reply) || Has("x: y", Reply) || Has("Fwd: x", Reply) {
		t.Error("Has")
	}
}

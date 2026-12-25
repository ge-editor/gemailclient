package ui

import "testing"

func TestKeyName(t *testing.T) {
	for in, want := range map[string]string{
		"Ctrl+C Ctrl+F": "C-c C-f", "Alt+m": "M-m", "Space": "Space", "m": "m",
		"Esc <": "ESC <", "Ctrl+X o": "C-x o", "Ctrl+C ?": "C-c ?", "Enter": "Enter",
	} {
		if got := KeyName(in); got != want {
			t.Errorf("KeyName(%q) = %q, want %q", in, got, want)
		}
	}
}

// 入らない項目は後ろから省き、最後の項目（全キー）は必ず残す。
func TestFitHints(t *testing.T) {
	hs := []Hint{{"Enter", "表示"}, {"Space", "印"}, {"m", "移動"}, {"?", "全キー"}}
	full := HintText(hs)
	if got := HintText(FitHints(hs, Width(full))); got != full {
		t.Errorf("full %q", got)
	}
	got := HintText(FitHints(hs, Width(full)-1))
	if got != " Enter 表示  Space 印  ? 全キー" {
		t.Errorf("narrow %q", got)
	}
	if got := HintText(FitHints(hs, 10)); got != " ? 全キー" {
		t.Errorf("narrowest %q", got)
	}
	if got := FitHints(hs, 5); got != nil {
		t.Errorf("too narrow %v", got)
	}
}

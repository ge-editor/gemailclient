package ui

import (
	"github.com/ge-editor/gemailclient/i18n"
)

// Confirmation は、長くなることがある y/n の問い。
type Confirmation struct {
	// Full はふつうの問い（窓の幅に収まればミニバッファにこのまま出す）。
	Full string
	// Short は収まらないときにポップアップの頭に出す短い問い（件数など、要点だけ）。
	Short string
	// Details は収まらないときにポップアップに 1 行ずつ出す内訳（宛先、警告、行き先ごとの数、パスなど）。
	Details []string
	// Yes は y（はい）のとき呼ばれる。
	Yes func()
}

// answerWidth はミニバッファで問いの後ろに付く「[y/n]: 」とカーソルの幅。
const answerWidth = 9

// ConfirmFits は問いが幅 width のミニバッファに収まるか。
func ConfirmFits(full string, width int) bool { return Width(full)+answerWidth <= width }

// ConfirmLong は c を確かめる。Full が窓の幅に収まればふつうの y/n、収まらなければ Short を頭にした
// ポップアップに「はい」「いいえ」と内訳を出す（y・n でも答えられる。C-g は いいえ）。
// テストの Prompter（ConfirmLong を持たないもの）には Full をそのまま Confirm で渡す。
func ConfirmLong(c Confirmation) {
	if p, ok := Prompt.(interface{ ConfirmLong(Confirmation) }); ok {
		p.ConfirmLong(c)
		return
	}
	Prompt.Confirm(c.Full, c.Yes)
}

func (m minibuffer) ConfirmLong(c Confirmation) {
	w := 80
	if s := Screen(); s != nil {
		w, _ = s.Size()
	}
	if ConfirmFits(c.Full, w) {
		m.Confirm(c.Full, c.Yes)
		return
	}
	items := ConfirmItems(c, w)
	Pick.Pick(PickRequest{
		Prompt: ShortPrompt(c.Short, w),
		Items:  func(string) []PickItem { return items },
		Keys:   map[string]func(){"y": c.Yes, "Y": c.Yes, "n": func() {}, "N": func() {}},
		Done: func(it PickItem) {
			if yes, _ := it.Value.(bool); yes {
				c.Yes()
			}
		},
	})
}

// ShortPrompt はポップアップの頭の問い（幅に収まらなければ末尾を … にする）。
func ShortPrompt(short string, width int) string {
	return Truncate(short, width-answerWidth)
}

// ConfirmItems はポップアップの行：はい、いいえ、内訳の見出し、内訳（幅 width に収まるよう折り返す。選べない行）。
func ConfirmItems(c Confirmation, width int) []PickItem {
	items := []PickItem{
		{Label: i18n.T("ui.confirm.yes"), Value: true},
		{Label: i18n.T("ui.confirm.no"), Value: false},
	}
	if len(c.Details) == 0 {
		return items
	}
	why := i18n.T("ui.confirm.detail.why")
	items = append(items, PickItem{Label: i18n.T("ui.confirm.detail"), Disabled: why})
	max := PopupLabelWidth(width) - 2 // 字下げの 2 桁
	if max < 10 {
		max = 10
	}
	for _, d := range c.Details {
		for _, line := range Wrap(d, max) {
			items = append(items, PickItem{Label: "  " + line, Disabled: why})
		}
	}
	return items
}

// Truncate は s を幅 max に収める（収まらなければ末尾を … にする）。
func Truncate(s string, max int) string {
	if Width(s) <= max {
		return s
	}
	if max < 1 {
		return ""
	}
	w := 0
	out := []rune{}
	ell := Width("…")
	for _, r := range s {
		rw := Width(string(r))
		if w+rw > max-ell {
			break
		}
		out = append(out, r)
		w += rw
	}
	return string(out) + "…"
}

// FitEcho は、エコー行の文 full が幅 width に収まらなければ short を使う（short も収まらなければ末尾を …）。
func FitEcho(full, short string, width int) string {
	if Width(full) < width {
		return full
	}
	return Truncate(short, width-1)
}

// EchoWidth は今のエコー行の幅。
func EchoWidth() int {
	if s := Screen(); s != nil {
		if w, _ := s.Size(); w > 0 {
			return w
		}
	}
	return 80
}

// PopupLabelWidth は幅 width の画面で ge のポップアップに切れずに出せる行の幅（ポップアップは 8 桁目から、
// 右に 3 桁と、行の前後に 2 桁を空ける）。
func PopupLabelWidth(width int) int { return width - 14 }

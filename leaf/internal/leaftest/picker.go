package leaftest

import (
	"fmt"
	"strings"

	"github.com/ge-editor/gemailclient/leaf/internal/ui"
)

// Picker は ui.Picker の代わり：要求を覚え、テストが絞り込みの文字と選ぶ行を決める。
type Picker struct {
	Requests []ui.PickRequest
}

func (p *Picker) Pick(r ui.PickRequest) { p.Requests = append(p.Requests, r) }

// Last は最後の要求（無ければ nil）。
func (p *Picker) Last() *ui.PickRequest {
	if len(p.Requests) == 0 {
		return nil
	}
	return &p.Requests[len(p.Requests)-1]
}

// Labels は最後の要求で filter と打ったときの行。
func (p *Picker) Labels(filter string) []string {
	r := p.Last()
	if r == nil {
		return nil
	}
	var out []string
	for _, it := range r.Items(filter) {
		out = append(out, it.Label)
	}
	return out
}

// Choose は最後の要求で filter と打ち、label を含む最初の行で Enter を押す。選べない行なら
// その理由を返す（ポップアップは閉じない）。
func (p *Picker) Choose(filter, label string) error {
	r := p.Last()
	if r == nil {
		return fmt.Errorf("no pick request")
	}
	for _, it := range r.Items(filter) {
		if strings.Contains(it.Label, label) {
			if it.Disabled != "" {
				return fmt.Errorf("%s", it.Disabled)
			}
			r.Done(it)
			return nil
		}
	}
	return fmt.Errorf("no item %q", label)
}

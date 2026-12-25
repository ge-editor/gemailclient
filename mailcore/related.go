package mailcore

import (
	"net/url"
	"strings"
)

// Related は part を囲む multipart/related にある、Content-ID 付きの他のパート（内側の related から順）。
// HTML のパートなら、HTML から cid: で参照される画像など。
func (m Message) Related(part PartID) []Part {
	var out []Part
	var leaves func(p Part)
	leaves = func(p Part) {
		if strings.HasPrefix(p.ContentType, "multipart/") {
			for _, ch := range p.Children {
				leaves(ch)
			}
			return
		}
		if p.ID == part || p.ContentID == "" {
			return
		}
		for _, o := range out {
			if o.ID == p.ID {
				return // 内側の related で入れた
			}
		}
		out = append(out, p)
	}
	// find は p の下に part があれば true。戻りながら（内側から）related の中身を集める。
	var find func(p Part) bool
	find = func(p Part) bool {
		if !strings.HasPrefix(p.ContentType, "multipart/") {
			return p.ID == part
		}
		for _, ch := range p.Children {
			if find(ch) {
				if p.ContentType == "multipart/related" {
					leaves(p)
				}
				return true
			}
		}
		return false
	}
	find(m.Structure)
	return out
}

// PartByCID は part（HTML）の中の "cid:…" が指すパート。part に近い multipart/related から探し、
// 無ければ添付から探す（画像を multipart/mixed に置くメールソフトがある）。同じ Content-ID が
// いくつもあれば最初のもの。
func (m Message) PartByCID(part PartID, ref string) (Part, bool) {
	ref = strings.TrimSpace(ref)
	if len(ref) < 4 || !strings.EqualFold(ref[:4], "cid:") {
		return Part{}, false
	}
	want := []string{trimCID(ref[4:])}
	if u, err := url.PathUnescape(ref[4:]); err == nil && trimCID(u) != want[0] {
		want = append(want, trimCID(u)) // cid: の URL は %40 のように書いてよい（RFC 2392）
	}
	for _, l := range [][]Part{m.Related(part), m.Attachments} {
		for _, p := range l {
			for _, w := range want {
				if w != "" && trimCID(p.ContentID) == w {
					return p, true
				}
			}
		}
	}
	return Part{}, false
}

// trimCID は Content-ID の山括弧と空白を外す。
func trimCID(s string) string { return strings.Trim(strings.TrimSpace(s), "<>") }

package mailcore

import "testing"

// 同じ Content-ID があれば、HTML に近い multipart/related のものを使う。
func TestPartByCID(t *testing.T) {
	img := func(id, cid string) Part { return Part{ID: PartID(id), ContentType: "image/png", ContentID: cid} }
	m := Message{
		Structure: Part{ContentType: "multipart/related", Children: []Part{
			{ContentType: "multipart/related", ID: "1", Children: []Part{{ID: "1.1", ContentType: "text/html"}, img("1.2", "a@x")}},
			img("2", "a@x"), img("3", "<b@x>"),
		}},
		Attachments: []Part{img("9", "c@x")},
	}
	for ref, want := range map[string]PartID{
		"cid:a@x": "1.2", "CID:b@x": "3", "cid:%62%40x": "3", "cid:<c@x>": "9", "cid:none": "", "a@x": "", "cid:": "", "https://a@x": "",
	} {
		if p, ok := m.PartByCID("1.1", ref); p.ID != want || ok != (want != "") {
			t.Errorf("%s: %q %v, want %q", ref, p.ID, ok, want)
		}
	}
}

package mailpreviewleaf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/fakecore"
	"github.com/ge-editor/gemailclient/leaf/internal/leaftest"
	"github.com/ge-editor/gemailclient/mailcore"
)

const relatedHTML = `<html><head><meta charset="iso-2022-jp"><script>EVIL()</script></head><body><p>図です</p>` +
	`<img src="cid:fig%40x" alt="図"><img src="cid:fig@x"><img src="cid:none@x" alt="無い"><img src="https://EVIL.example/t.png" alt="外部"></body></html>`

func relatedMail(t *testing.T, e *leaftest.Env) mailcore.MessageID {
	img := mailcore.Part{ID: "3", ContentType: "image/png", Filename: "../../fig.png", ContentID: "fig@x", Disposition: "inline", Encoding: "base64", Size: 400}
	return e.Core.AddMail(e.Core.Boxes["home"][0].ID, &fakecore.Mail{
		Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "関連画像"}},
		Text:    "テキスト版", HTML: relatedHTML,
		Structure: mailcore.Part{ContentType: "multipart/related", Children: []mailcore.Part{{ID: "2", ContentType: "text/html"}, img}},
		Parts:     []mailcore.Part{img, {ID: "4", ContentType: "text/html", Filename: "report.html", Disposition: "attachment"}},
		Attachments: map[mailcore.PartID][]byte{
			"3": pngBytes(t, 4, 3), "4": []byte("<script>attached</script>"),
		},
	})
}

// gotoPart は一覧の i 番目の行にカーソルを置く。
func gotoPart(t *testing.T, l *Leaf, i int) {
	t.Helper()
	for row, n := range l.attRows {
		if n == i {
			l.GotoLine(row, 0)
			return
		}
	}
	t.Fatalf("part %d not listed:\n%s", i, l.Text())
}

func captureOpener(t *testing.T) *[]string {
	var opened []string
	old := Opener
	Opener = func(p string) error { opened = append(opened, p); return nil }
	t.Cleanup(func() { Opener = old })
	return &opened
}

// HTML のパートは添付の後に出て、C-c C-o は表示用の HTML と cid の画像をブラウザに渡し、C-c C-s は元のまま保存する。
func TestHTMLPart(t *testing.T) {
	setImages(t, false)
	e, plain, _ := setup(t)
	opened := captureOpener(t)
	l := newLeaf(t, e)
	l.Show(relatedMail(t, e))
	e.Until(l, "message", func() bool { return l.msg != nil && !l.loading })
	text := l.Text()
	for _, want := range []string{"テキスト版", "fig.png (300B) HTML の画像", "[2] report.html", "[3] message.html (", " text/html"} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q:\n%s", want, text)
		}
	}

	gotoPart(t, l, 2)
	l.DispatchKey(leaftest.Key("Ctrl+C"))
	l.DispatchKey(leaftest.Key("Ctrl+O"))
	e.Until(l, "opened", func() bool { return len(*opened) == 1 })
	p := (*opened)[0]
	if filepath.Base(p) != "message.html" || !strings.HasPrefix(p, filepath.Join(e.StateDir, "open")+string(filepath.Separator)) {
		t.Errorf("path %s", p)
	}
	b, _ := os.ReadFile(p)
	out := string(b)
	if strings.Count(out, `src="image-1.png"`) != 2 || strings.Contains(out, "EVIL") || strings.Contains(out, "cid:") ||
		!strings.Contains(out, "図です") || !strings.Contains(out, "Content-Security-Policy") {
		t.Errorf("html:\n%s", out)
	}
	ents, _ := os.ReadDir(filepath.Dir(p))
	if len(ents) != 2 {
		t.Errorf("files %v", ents)
	}
	for _, en := range ents {
		if st, _ := en.Info(); st.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v", en.Name(), st.Mode())
		}
	}
	if img, _ := os.ReadFile(filepath.Join(filepath.Dir(p), "image-1.png")); string(img) != string(pngBytes(t, 4, 3)) {
		t.Error("image differs")
	}

	// attachment の HTML は通常の添付：元のまま開く
	gotoPart(t, l, 1)
	l.DispatchKey(leaftest.Key("Ctrl+C"))
	l.DispatchKey(leaftest.Key("Ctrl+O"))
	e.Until(l, "attached", func() bool { return len(*opened) == 2 })
	if b, _ := os.ReadFile((*opened)[1]); string(b) != "<script>attached</script>" || filepath.Base((*opened)[1]) != "report.html" {
		t.Errorf("attached %s %q", (*opened)[1], b)
	}

	// 保存は元のデータ
	dir := t.TempDir()
	if err := savePart(t.Context(), l.id, "2", filepath.Join(dir, "a.html"), false); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.html")); string(b) != relatedHTML {
		t.Errorf("saved %q", b)
	}

	// 別のメールに切り替えると一覧に残らない
	l.Show(plain)
	e.Until(l, "plain", func() bool { return l.id == plain && l.msg != nil && !l.loading })
	if s := l.Text(); strings.Contains(s, "message.html") || strings.Contains(s, "report.html") {
		t.Errorf("mixed:\n%s", s)
	}
}

func TestHTMLPartTooLarge(t *testing.T) {
	setImages(t, false)
	e, _, html := setup(t)
	l := newLeaf(t, e)
	l.Show(html)
	e.Until(l, "message", func() bool { return l.msg != nil && !l.loading })
	p := l.msg.BodyParts[0]
	p.Size = maxBrowserHTML + 1
	if _, err := writeBrowserHTML(t.Context(), *l.msg, p); err == nil || !strings.Contains(err.Error(), "大きすぎます") {
		t.Errorf("err %v", err)
	}
	if ents, _ := os.ReadDir(filepath.Join(e.StateDir, "open")); len(ents) != 0 {
		t.Errorf("left %v", ents)
	}
}

func TestFileNames(t *testing.T) {
	m := &mailcore.Message{
		Attachments: []mailcore.Part{{ContentType: "application/pdf"}, {Filename: "../a/b.pdf"}},
		BodyParts: []mailcore.Part{{ContentType: "text/html"}, {ContentType: "text/plain"}, {ContentType: "text/html", Filename: "x.html"},
			{ContentType: "text/html"}},
	}
	var got []string
	for i := range listed(m) {
		got = append(got, fileName(m, i))
	}
	if s := strings.Join(got, " "); s != "attachment-1 _a_b.pdf message.html message.txt x.html message-2.html" {
		t.Error(s)
	}
	if m.BodyParts[0].Filename != "" {
		t.Error("made-up name stored in the part")
	}
}

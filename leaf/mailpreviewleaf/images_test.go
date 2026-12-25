package mailpreviewleaf

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ge-editor/gemailclient/leaf/internal/fakecore"
	"github.com/ge-editor/gemailclient/leaf/mailmode"
	"github.com/ge-editor/gemailclient/mailcore"
)

func pngBytes(t *testing.T, w, h int) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func setImages(t *testing.T, on bool) {
	old := imagesEnabled
	imagesEnabled = func() bool { return on }
	t.Cleanup(func() { imagesEnabled = old })
}

func imageMail(t *testing.T, c *fakecore.Core, box mailcore.MailboxID) mailcore.MessageID {
	return c.AddMail(box, &fakecore.Mail{
		Summary: mailcore.Summary{Envelope: mailcore.Envelope{Subject: "図面"}},
		HTML:    `<p>図です<img src="cid:fig1@x" alt="図1"></p><img src="https://example.com/track.png" alt="外部">`,
		Parts: []mailcore.Part{
			{ID: "3", ContentType: "image/png", Filename: "a.png", ContentID: "<fig1@x>", Disposition: "inline"},
			{ID: "4", ContentType: "image/png", Filename: "b.png"},
			{ID: "5", ContentType: "image/png", Filename: "broken.png"},
			{ID: "6", ContentType: "application/pdf", Filename: "仕様.pdf"},
		},
		Attachments: map[mailcore.PartID][]byte{
			"3": pngBytes(t, 4, 3), "4": pngBytes(t, 2, 2), "5": []byte("not a png"), "6": []byte("%PDF"),
		},
	})
}

// 画像を表示できない端末：何も取り出さず、画像の行も書かない（「[画像: 名前]」のまま）。
func TestImagesUnsupportedTerminal(t *testing.T) {
	setImages(t, false)
	e, _, _ := setup(t)
	id := imageMail(t, e.Core, e.Core.Boxes["home"][0].ID)
	l := newLeaf(t, e)
	l.Show(id)
	e.Until(l, "message", func() bool { return l.msg != nil && !l.loading })
	text := l.Text()
	if !strings.Contains(text, "[画像: 図1]") || !strings.Contains(text, "[画像: 外部]") || strings.Contains(text, "](/") {
		t.Errorf("text:\n%s", text)
	}
	if strings.Contains(text, "表示できません") {
		t.Errorf("image errors shown on an unsupported terminal:\n%s", text)
	}
	if _, err := os.Stat(filepath.Join(e.StateDir, "images")); !os.IsNotExist(err) {
		t.Errorf("images dir made: %v", err)
	}
	for _, c := range e.Core.Calls() {
		if strings.HasPrefix(c, "OpenPart") {
			t.Errorf("part read: %s", c)
		}
	}
}

// 表示できる端末：cid の画像は本文の中、他の画像は添付の行の下に画像の行。読めない画像は理由を出す。
// 外部の URL の画像は読まない。別のメールにすると取り出した画像は消える。
func TestImagesKitty(t *testing.T) {
	setImages(t, true)
	e, text, _ := setup(t)
	id := imageMail(t, e.Core, e.Core.Boxes["home"][0].ID)
	l := newLeaf(t, e)
	l.Show(id)
	e.Until(l, "message", func() bool { return l.msg != nil && !l.loading })
	body := l.Text()
	rows := strings.Split(body, "\n")
	var imgRows []string
	for _, r := range rows {
		if _, ok := mailmode.DetectImage([]byte(r)); ok {
			imgRows = append(imgRows, r)
		}
	}
	if len(imgRows) != 2 || !strings.HasPrefix(imgRows[0], "[画像: 図1](") || !strings.HasPrefix(imgRows[1], "[画像: b.png](") {
		t.Fatalf("image rows %q\n%s", imgRows, body)
	}
	if strings.Index(body, imgRows[0]) > strings.Index(body, "-- 添付") {
		t.Errorf("cid image not in the body:\n%s", body)
	}
	if !strings.Contains(body, "[画像: 外部]") || !strings.Contains(body, "broken.png (画像を表示できません: 画像として読めません)") {
		t.Errorf("body:\n%s", body)
	}
	if strings.Contains(body, "[画像: a.png](") {
		t.Errorf("inline image shown twice:\n%s", body)
	}
	dir := l.imgDir
	if !strings.HasPrefix(dir, filepath.Join(e.StateDir, "images")+string(filepath.Separator)) {
		t.Fatalf("dir %s", dir)
	}
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %v %v", st, err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 2 { // a.png・b.png（読めないものは消す）
		t.Errorf("files %v", ents)
	}
	for _, en := range ents {
		if st, _ := en.Info(); st.Mode().Perm() != 0o600 {
			t.Errorf("%s mode %v", en.Name(), st.Mode())
		}
	}
	// 画像の行の上でも添付の操作ができる
	for row, i := range l.attRows {
		if rows[row] == imgRows[1] && l.msg.Attachments[i].Filename != "b.png" {
			t.Errorf("image row maps to %d", i)
		}
	}
	l.Show(text)
	e.Until(l, "next", func() bool { return l.id == text && l.msg != nil && !l.loading })
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("images left: %v", err)
	}
}

func TestExtractImageTooLarge(t *testing.T) {
	p := filepath.Join(t.TempDir(), "big.png")
	// 画素が多すぎる PNG（ヘッダだけ見る）
	var b bytes.Buffer
	png.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 1)))
	data := b.Bytes()
	// IHDR の幅・高さを 100000x100000 に書き換え、CRC も直す
	copy(data[16:24], []byte{0, 1, 0x86, 0xa0, 0, 1, 0x86, 0xa0})
	binary.BigEndian.PutUint32(data[29:33], crc32.ChecksumIEEE(data[12:29]))
	os.WriteFile(p, data, 0o600)
	if err := checkImage(p); err != errTooLarge {
		t.Errorf("checkImage %v", err)
	}
}

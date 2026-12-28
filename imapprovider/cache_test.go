package imapprovider

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-imap/v2/imapserver"
)

const multipartMail = "From: =?UTF-8?B?5aSq6YOO?= <taro@example.jp>\r\nTo: me@example.jp\r\nSubject: =?UTF-8?B?5Lya6K2w?=\r\n" +
	"Date: Mon, 21 Dec 2026 10:00:00 +0900\r\nMessage-ID: <m1@example.jp>\r\nReferences: <r0@example.jp>\r\n" +
	"Received: from x by y; Mon, 21 Dec 2026 10:00:00 +0900\r\nDKIM-Signature: v=1; b=AAAA\r\n" +
	"MIME-Version: 1.0\r\nContent-Type: multipart/mixed; boundary=b1\r\n\r\n" +
	"--b1\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nhello\r\n" +
	"--b1\r\nContent-Type: message/rfc822\r\n\r\nFrom: a@example.jp\r\nSubject: inner\r\n\r\ninner body\r\n" +
	"--b1\r\nContent-Type: application/pdf; name=\"a.pdf\"\r\nContent-Disposition: attachment; filename=\"a.pdf\"\r\nContent-Transfer-Encoding: base64\r\n\r\nQUJD\r\n" +
	"--b1--\r\n"

// BODYSTRUCTURE は JSON にして戻しても同じ。
func TestBodyStructureJSON(t *testing.T) {
	bs := imapserver.ExtractBodyStructure(strings.NewReader(multipartMail))
	info := infoFromBytes([]byte(multipartMail), time.Unix(100, 0))
	js, err := jsonRoundTrip(info)
	if err != nil {
		t.Fatal(err)
	}
	if got := js.bodyStructure(); !reflect.DeepEqual(got, bs) {
		t.Errorf("body structure differs:\n got %#v\nwant %#v", got, bs)
	}
	if !reflect.DeepEqual(js.Env, envelope([]byte(multipartMail))) {
		t.Errorf("envelope differs: %#v", js.Env)
	}
	if bytes.Contains(info.Hdr, []byte("Received")) || bytes.Contains(info.Hdr, []byte("DKIM")) || !bytes.Contains(info.Hdr, []byte("References: <r0@example.jp>\r\n")) || !bytes.HasSuffix(info.Hdr, []byte("\r\n\r\n")) {
		t.Errorf("header %q", info.Hdr)
	}
}

func jsonRoundTrip(info *msgInfo) (*msgInfo, error) {
	dir, _ := os.MkdirTemp("", "c")
	defer os.RemoveAll(dir)
	b := openBoxCache(newMemCache(0), filepath.Join(dir, "x.cache"), 1, func(string, ...any) {})
	b.put("k", info)
	b.close()
	b = openBoxCache(newMemCache(0), filepath.Join(dir, "x.cache"), 1, func(string, ...any) {})
	defer b.close()
	return b.get("k"), nil
}

var summaryOpts = &imap.FetchOptions{UID: true, Flags: true, Envelope: true, InternalDate: true, RFC822Size: true,
	BodyStructure: &imap.FetchItemBodyStructure{Extended: true},
	BodySection:   []*imap.FetchItemBodySection{{Specifier: imap.PartSpecifierHeader, Peek: true, HeaderFields: []string{"References"}}}}

func fetchSummary(t *testing.T, c *imapclient.Client) *imapclient.FetchMessageBuffer {
	t.Helper()
	msgs, err := c.Fetch(imap.UIDSetNum(1), summaryOpts).Collect()
	if err != nil || len(msgs) != 1 {
		t.Fatalf("fetch %v %d", err, len(msgs))
	}
	return msgs[0]
}

// 2 回目からはファイルを読まずにキャッシュから答える。Provider を起動し直してもディスクから。
func TestCacheServesSummaries(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Maildir")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	ts := startProviderCache(t, root, time.Hour, cacheDir)
	c := dial(t, ts.addr, nil)
	appendMsg(t, c, "INBOX", strings.ReplaceAll(multipartMail, "\r\n", "\n")) // 改行は LF のファイルにする
	if _, err := c.Select("INBOX", nil).Wait(); err != nil {
		t.Fatal(err)
	}
	first := fetchSummary(t, c)
	if first.Envelope == nil || first.Envelope.Subject != "会議" || first.RFC822Size != int64(len(multipartMail)) {
		t.Fatalf("first %+v", first)
	}
	files, _ := filepath.Glob(filepath.Join(root, "*", "*.*"))
	if len(files) != 1 {
		t.Fatalf("files %v", files)
	}
	// ファイルの中身を変える（Maildir では起きないが、キャッシュから答えていることを確かめる）
	fi, _ := os.Stat(files[0])
	os.WriteFile(files[0], []byte("Subject: changed\n\nx\n"), 0o600)
	os.Chtimes(files[0], fi.ModTime(), fi.ModTime())
	check := func(what string, m *imapclient.FetchMessageBuffer) {
		t.Helper()
		if !reflect.DeepEqual(m.Envelope, first.Envelope) || !reflect.DeepEqual(m.BodyStructure, first.BodyStructure) ||
			m.RFC822Size != first.RFC822Size || !m.InternalDate.Equal(first.InternalDate) ||
			string(m.FindBodySection(summaryOpts.BodySection[0])) != "References: <r0@example.jp>\r\n\r\n" {
			t.Errorf("%s: %+v", what, m)
		}
	}
	check("memory", fetchSummary(t, c))
	c.Close()
	ts.close()

	cf := filepath.Join(cacheDir, testUser, "INBOX.cache")
	if st, err := os.Stat(cf); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("cache file %v %v", st, err)
	}
	if st, _ := os.Stat(filepath.Dir(cf)); st.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %v", st.Mode())
	}
	ts = startProviderCache(t, root, time.Hour, cacheDir)
	c = dial(t, ts.addr, nil)
	c.Select("INBOX", nil).Wait()
	check("disk", fetchSummary(t, c))
	// キャッシュに無いフィールド（Received）や本文はファイルから
	msgs, _ := c.Fetch(imap.UIDSetNum(1), &imap.FetchOptions{BodySection: []*imap.FetchItemBodySection{
		{Specifier: imap.PartSpecifierHeader, Peek: true, HeaderFields: []string{"Subject"}},
		{Specifier: imap.PartSpecifierHeader, Peek: true, HeaderFields: []string{"Received"}}}}).Collect()
	if len(msgs) != 1 || len(msgs[0].BodySection) != 2 || !strings.Contains(string(msgs[0].BodySection[0].Bytes), "changed") {
		t.Errorf("from file: %+v", msgs)
	}
	// 検索：件名はキャッシュのヘッダ、大きさ・日付もキャッシュ
	sd, err := c.UIDSearch(&imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: "Subject", Value: "会議"}},
		Larger: 100, Since: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)}, nil).Wait()
	if err != nil || len(sd.AllUIDs()) != 1 {
		t.Errorf("search %v %v", sd, err)
	}
}

// 消えたメールの分はキャッシュから消え、壊れた・版の違う・UIDVALIDITY の違うファイルは作り直す。
func TestCacheFileLifecycle(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "u", "INBOX.cache")
	var logs []string
	logf := func(f string, a ...any) { logs = append(logs, f) }
	info := infoFromBytes([]byte(multipartMail), time.Unix(100, 0))
	b := openBoxCache(newMemCache(10), path, 7, logf)
	b.put("a", info)
	b.put("b", info)
	b.put("a", info) // 古い行は無効になる
	if b.garbage != 1 || len(b.index) != 2 {
		t.Fatalf("garbage %d index %d", b.garbage, len(b.index))
	}
	b.close() // 無効な行が少ないので書き直さない
	// 書きかけの行は切り捨てる
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("c\t{\"s\":1")
	f.Close()
	b = openBoxCache(newMemCache(10), path, 7, logf)
	if len(b.index) != 2 || b.get("a") == nil || b.get("c") != nil {
		t.Fatalf("reload: %d", len(b.index))
	}
	b.keep(map[string]bool{"b": true})
	if b.get("a") != nil || b.get("b") == nil {
		t.Error("keep")
	}
	b.compact()
	if b.garbage != 0 || len(b.index) != 1 || b.get("b") == nil {
		t.Errorf("compact %d %d", b.garbage, len(b.index))
	}
	b.close()
	// UIDVALIDITY が変わった
	b = openBoxCache(newMemCache(10), path, 8, logf)
	if len(b.index) != 0 || !strings.Contains(strings.Join(logs, "\n"), "rebuilding") {
		t.Errorf("uidvalidity: %d %v", len(b.index), logs)
	}
	b.put("x", info)
	b.close()
	// 壊れたファイル
	os.WriteFile(path, []byte("garbage\n"), 0o644)
	b = openBoxCache(newMemCache(10), path, 8, logf)
	if len(b.index) != 0 || b.f == nil {
		t.Error("broken file not rebuilt")
	}
	b.close()
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	// 書けない場所ならメモリだけ
	os.WriteFile(filepath.Join(dir, "file"), nil, 0o600)
	b = openBoxCache(newMemCache(10), filepath.Join(dir, "file", "x.cache"), 1, logf)
	b.put("m", info)
	if b.path != "" || b.get("m") == nil {
		t.Error("memory only")
	}
}

// メモリの LRU は上限を超えたら古いものから捨てる。
func TestMemCacheLRU(t *testing.T) {
	m := newMemCache(2)
	b := &boxCache{mem: m}
	i := &msgInfo{}
	m.put(memKey{b, "1"}, i)
	m.put(memKey{b, "2"}, i)
	m.get(memKey{b, "1"})
	m.put(memKey{b, "3"}, i)
	if m.get(memKey{b, "2"}) != nil || m.get(memKey{b, "1"}) == nil || m.len() != 2 {
		t.Error("lru")
	}
	m.removeBox(b)
	if m.len() != 0 {
		t.Error("removeBox")
	}
}

// 日本語の長い名前（%XX で 255 バイトを超える）のメールボックスもディスクに置ける。
func TestCacheLongName(t *testing.T) {
	if got := cacheName("INBOX.仕事"); got != "INBOX.%E4%BB%95%E4%BA%8B.cache" {
		t.Errorf("短い名前が変わった: %s", got)
	}
	// ちょうど上限までは、そのまま
	if got := cacheName(strings.Repeat("a", 249)); got != strings.Repeat("a", 249)+".cache" {
		t.Errorf("249 文字: %s", got)
	}
	long := strings.Repeat("長い名前", 20)
	a, b := cacheName(long+"1"), cacheName(long+"2")
	if a == b || len(a) > maxFileName || len(b) > maxFileName || a != cacheName(long+"1") {
		t.Errorf("長い名前: %q %q", a, b)
	}
	logf := func(f string, v ...any) { t.Errorf(f, v...) }
	openBoxCache(newMemCache(0), cacheFile(t.TempDir(), "u", long), 1, logf)
}

// 子の無い multipart（同じ boundary の入れ子、boundary の間違い、添付のメールの中）でも FETCH に答える。
func TestFetchEmptyMultipart(t *testing.T) {
	head := "From: a@example.com\nSubject: x\nMIME-Version: 1.0\nContent-Type: "
	mails := []string{
		// ウイルス対策ソフトが作った、外側と同じ boundary の入れ子
		head + "multipart/mixed; boundary=\"B\"\n\n--B\nContent-Type: text/plain\n\nhello\n--B\nContent-Type: multipart/alternative; boundary=\"B\"\n\n--B\nContent-Type: text/plain\n\nfooter\n--B--\n--B--\n",
		head + "multipart/mixed; boundary=\"B\"\n\nno parts\n",
		head + "multipart/mixed\n\nno boundary\n",
		head + "message/rfc822\n\nSubject: y\nContent-Type: multipart/mixed; boundary=\"B\"\n\nno parts\n",
	}
	root := filepath.Join(t.TempDir(), "Maildir")
	cacheDir := filepath.Join(t.TempDir(), "cache")
	for _, what := range []string{"file", "disk cache"} {
		ts := startProviderCache(t, root, time.Hour, cacheDir)
		c := dial(t, ts.addr, nil)
		if what == "file" {
			for _, m := range mails {
				appendMsg(t, c, "INBOX", m)
			}
		}
		if _, err := c.Select("INBOX", nil).Wait(); err != nil {
			t.Fatal(err)
		}
		msgs, err := c.Fetch(imap.UIDSet{{Start: 1, Stop: 0}}, summaryOpts).Collect()
		if err != nil || len(msgs) != len(mails) {
			t.Fatalf("%s: %v, %d messages", what, err, len(msgs))
		}
		for i, m := range msgs {
			empty := 0
			m.BodyStructure.Walk(func(_ []int, p imap.BodyStructure) bool {
				if mp, ok := p.(*imap.BodyStructureMultiPart); ok && len(mp.Children) == 0 {
					empty++
				}
				return true
			})
			if empty > 0 {
				t.Errorf("%s: mail %d: %d empty multiparts", what, i, empty)
			}
		}
		c.Close()
		ts.close()
	}
	// 前の版が書いたキャッシュ（子の無い multipart がそのまま入っている）
	old := &msgInfo{BS: &bsJSON{Multi: &multiJSON{Subtype: "mixed"}}}
	if bs := old.bodyStructure().(*imap.BodyStructureMultiPart); len(bs.Children) != 1 {
		t.Errorf("old cache: %+v", bs)
	}
}

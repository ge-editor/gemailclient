package spam

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/text/encoding/japanese"

	"github.com/ge-editor/gemailclient/mailcore"
	"github.com/ge-editor/gemailclient/mailcore/rawtext"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func tokensOf(raw string) []string {
	b, _ := rawtext.Read(strings.NewReader(raw))
	return parse(b, "mx.home.arpa").tokens
}

func wantTokens(t *testing.T, got []string, want, not []string) {
	t.Helper()
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("no %q in %q", w, got)
		}
	}
	for _, w := range not {
		if slices.Contains(got, w) {
			t.Errorf("%q in %q", w, got)
		}
	}
}

func TestWords(t *testing.T) {
	s := &set{seen: map[string]bool{}}
	words("無料プレゼントを今すぐ！ ＦＲＥＥ ﾌﾟﾚｾﾞﾝﾄ 無\u200b料 a 12345678 2026 円", "b:", s)
	wantTokens(t, s.list, []string{"b:無料", "b:プレ", "b:ント", "b:free", "b:2026", "b:円", "b:今"},
		[]string{"b:すぐ", "b:a", "b:12345678", "b:FREE"})
	n := 0
	for _, x := range s.list {
		if x == "b:無料" || x == "b:プレ" {
			n++
		}
	}
	if n != 2 {
		t.Errorf("duplicates: %q", s.list)
	}
}

func TestParse(t *testing.T) {
	jis, err := japanese.ISO2022JP.NewEncoder().String("お支払い方法の確認\n")
	if err != nil {
		t.Fatal(err)
	}
	wantTokens(t, tokensOf("From: =?UTF-8?B?"+b64("当選事務局")+"?= <Info@Mail.example.com>\r\n"+
		"Subject: =?ISO-2022-JP?B?"+b64(strings.TrimSpace(jis))+"?=\r\n"+
		"Authentication-Results: mx.home.arpa; spf=pass smtp.mailfrom=x; dkim=fail\r\n"+
		"Authentication-Results: evil.example; dmarc=pass\r\n"+
		"List-Id: <x.example.com>\r\nContent-Type: text/plain; charset=ISO-2022-JP\r\n\r\n"+jis+
		"https://user@login.shop.example.co.jp:8443/secretpath?q=1\r\n"),
		[]string{"fn:当選", "f:info@mail.example.com", "f:mail.example.com", "s:支払", "b:支払", "b:方法", "u:login.shop.example.co.jp",
			"u:example.co.jp", "a:spf=pass", "a:dkim=fail", "h:list-id"},
		[]string{"a:dmarc=pass", "b:secretpath", "x:html-only"})

	html := "<html><head><style>.hidden{}</style></head><body><a href=\"http://bad.example.net/a\">銀行口座</a></body></html>"
	wantTokens(t, tokensOf("Subject: x\nContent-Type: multipart/mixed; boundary=\"B\"\n\npreamble\n--B\n"+
		"Content-Type: text/html; charset=utf-8\nContent-Transfer-Encoding: base64\n\n"+b64(html)+"\n--B\n"+
		"Content-Type: application/zip; name=\"a.ZIP\"\nContent-Disposition: attachment; filename=\"a.ZIP\"\n\nPK\n--B--\nepilogue\n"),
		[]string{"x:html-only", "x:attach=zip", "u:bad.example.net", "b:銀行", "b:口座"}, []string{"b:hidden", "b:pk", "b:preamble", "b:epilogue"})
}

// 壊れた・途中で切れたメールでも止まらず、読めたところまで使う。
func TestParseBroken(t *testing.T) {
	big := "Subject: s\nContent-Type: multipart/mixed; boundary=B\n\n--B\nContent-Type: text/plain\n\nhello world\n--B\n" +
		"Content-Type: application/pdf\nContent-Transfer-Encoding: base64\n\n" + strings.Repeat("QUJD\n", 200000)
	wantTokens(t, tokensOf(big), []string{"b:hello", "x:attach=application/pdf"}, nil)
	for _, raw := range []string{"", "\n", "garbage", ": x\n y\n", "From: <<<>\nSubject: =?x?B?!!?=\n\n\xff\xfe\x00",
		"Content-Type: multipart/mixed\n\n--\n", "Content-Type: multipart/mixed; boundary=B\n\n--B", "Content-Type: ;;;\n\nabc",
		strings.Repeat("Content-Type: multipart/mixed; boundary=B\n\n--B\n", 1000),
		"Content-Type: text/html\nContent-Transfer-Encoding: quoted-printable\n\n=Z=\n<a href='http://"} {
		tokensOf(raw)
	}
}

// 改行の形と、全体を読むか先頭だけ読むかで、印と語が変わらない（POP3 の取り込みと IMAP で同じになる）。
func TestSameFromAnySource(t *testing.T) {
	for _, n := range []int{10, 3000, 20000} {
		lf := "Subject: x\n\n" + strings.Repeat("some words here\n", n)
		crlf := strings.ReplaceAll(lf, "\n", "\r\n")
		a, _ := rawtext.Read(strings.NewReader(lf))
		b, _ := rawtext.Read(strings.NewReader(crlf))
		c, _ := rawtext.Read(strings.NewReader(crlf[:min(len(crlf), rawtext.RawLimit)]))
		if !bytes.Equal(a, b) || !bytes.Equal(b, c) {
			t.Errorf("n=%d: %d %d %d", n, len(a), len(b), len(c))
		}
	}
}

func TestChi2Q(t *testing.T) {
	// 自由度 2 は exp(-x/2)、自由度 4 は exp(-x/2)(1+x/2)
	for _, tc := range []struct {
		x    float64
		k    int
		want float64
	}{{2, 1, math.Exp(-1)}, {6, 2, math.Exp(-3) * 4}, {0, 5, 1}, {4000, 3, 0}} {
		if got := chi2Q(tc.x, tc.k); math.Abs(got-tc.want) > 1e-12 {
			t.Errorf("chi2Q(%v, %d) = %v, want %v", tc.x, tc.k, got, tc.want)
		}
	}
	if got := chi2Q(1600, 800); got < 0.45 || got > 0.55 { // exp(-800) は 0 になる大きさ
		t.Errorf("large: %v", got)
	}
	if s, _ := score(nil, nil, count{}); s != 0.5 {
		t.Errorf("no words: %v", s)
	}
}

func spamMail(i int) string {
	return fmt.Sprintf("From: win%d@prize.example.net\nSubject: 当選のお知らせ %d\n\n無料プレゼント当選 今すぐ口座番号を http://prize.example.net/%d\n", i, i, i)
}

func hamMail(i int) string {
	return fmt.Sprintf("From: yamada@work.home.arpa\nSubject: 会議の議事録 %d\n\n打ち合わせの資料を添付します。確認をお願いします。第 %d 回\n", i, i)
}

func newFilter(t *testing.T, conf string) (*Filter, string) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, FileName)
	if err := os.WriteFile(p, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	f := New(Options{ConfigPath: p, DB: filepath.Join(dir, "state", DBName), Contacts: filepath.Join(dir, "contacts.vcf")})
	t.Cleanup(func() { f.Close() })
	return f, dir
}

func learn(t *testing.T, f *Filter, raw string, isSpam bool) bool {
	t.Helper()
	ok, err := f.Learn(context.Background(), strings.NewReader(raw), isSpam)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func judge(t *testing.T, f *Filter, raw string) Verdict {
	t.Helper()
	v, err := f.Judge(context.Background(), strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestLearnAndJudge(t *testing.T) {
	f, dir := newFilter(t, "mode = \"move\"\nmin_messages = 5\n")
	for i := range 5 {
		learn(t, f, spamMail(i), true)
	}
	if v := judge(t, f, spamMail(100)); v.Class != Untrained || v.Move || v.Keyword() != "" {
		t.Errorf("before enough training: %+v", v)
	}
	for i := range 5 {
		learn(t, f, hamMail(i), false)
	}
	if v := judge(t, f, spamMail(100)); v.Class != Spam || !v.Move || v.Keyword() != mailcore.KeywordAutoJunk {
		t.Errorf("spam: %+v", v)
	}
	if v := judge(t, f, hamMail(100)); v.Class != Ham || v.Move || v.Keyword() != "" {
		t.Errorf("ham: %+v", v)
	}
	if v := judge(t, f, "Subject: zzz\n\nunseen words only\n"); v.Class != Unsure || v.Score != 0.5 || v.Keyword() != mailcore.KeywordMaybeJunk {
		t.Errorf("unknown: %+v", v)
	}

	// アドレス帳の相手は判定しない。自分のサーバーが認証の失敗を付けていれば信頼しない
	vcf := "BEGIN:VCARD\r\nVERSION:4.0\r\nUID:u\r\nFN:x\r\nEMAIL:Win7@prize.example.net\r\nEND:VCARD\r\n"
	if err := os.WriteFile(filepath.Join(dir, "contacts.vcf"), []byte(vcf), 0o600); err != nil {
		t.Fatal(err)
	}
	f.bookAt = time.Time{}
	if v := judge(t, f, spamMail(7)); v.Class != Trusted || v.Move {
		t.Errorf("contact: %+v", v)
	}
	// 設定を変えると読み直す：score では動かさない
	write := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, FileName), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("mode = \"score\"\nmin_messages = 5\nauth_server = \"mx.home.arpa\"\n")
	if v := judge(t, f, "Authentication-Results: mx.home.arpa; spf=fail\n"+spamMail(7)); v.Class != Spam || v.Move {
		t.Errorf("forged contact: %+v", v)
	}
	// 壊れた設定では前のまま
	write("mode = \"bogus\"\n")
	if _, on, err := f.Config(); !on || err == nil {
		t.Errorf("broken: on %v, %v", on, err)
	}
	write("mode = \"off\"\n")
	if _, err := f.Judge(context.Background(), strings.NewReader("")); !errors.Is(err, ErrOff) {
		t.Errorf("off: %v", err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "state", DBName)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("database mode %v %v", fi, err)
	}
}

func dump(t *testing.T, f *Filter) map[string]count {
	t.Helper()
	_, db, err := f.open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.db.Query(`SELECT token, spam, ham FROM token WHERE spam + ham > 0`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]count{}
	for rows.Next() {
		var k string
		var c count
		if err := rows.Scan(&k, &c.spam, &c.ham); err != nil {
			t.Fatal(err)
		}
		out[k] = c
	}
	return out
}

// 学んだことを取り消すと、学ぶ前と同じになる（学んでいなかった・逆に学んでいた）。学び直した後や 2 回目は何もしない。
func TestUnlearn(t *testing.T) {
	f, _ := newFilter(t, "")
	ctx := context.Background()
	learn(t, f, hamMail(1), false)
	learn(t, f, spamMail(2), true)
	teach := func(raw string, isSpam bool) Lesson {
		t.Helper()
		ok, l, err := f.teach(ctx, strings.NewReader(raw), isSpam)
		if !ok || err != nil {
			t.Fatal(ok, err)
		}
		return l
	}
	undo := func(raw string, l Lesson) bool {
		t.Helper()
		c, db, err := f.open(ctx)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := rawtext.Read(strings.NewReader(raw))
		ok, err := db.unlearn(ctx, parse(b, c.AuthServer), l.class, l.prev)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	for _, c := range []struct {
		name, raw string
		isSpam    bool
	}{{"new", spamMail(1), true}, {"flipped to spam", hamMail(1), true}, {"flipped to ham", spamMail(2), false}} {
		before := fmt.Sprint(dump(t, f))
		s0, h0, _ := f.Learned(ctx)
		l := teach(c.raw, c.isSpam)
		if !undo(c.raw, l) || undo(c.raw, l) {
			t.Errorf("%s: undone wrongly", c.name)
		}
		if after := fmt.Sprint(dump(t, f)); after != before {
			t.Errorf("%s: %s\nwant %s", c.name, after, before)
		}
		if s, h, _ := f.Learned(ctx); s != s0 || h != h0 {
			t.Errorf("%s: learned %d %d, want %d %d", c.name, s, h, s0, h0)
		}
	}
	l := teach(spamMail(1), true)
	teach(spamMail(1), false)
	if undo(spamMail(1), l) {
		t.Error("undid a lesson that was replaced")
	}
}

// 同じメールを 2 回学んでも数は変わらない。逆に学び直すと、初めからそう学んだのと同じになる。
func TestRelearn(t *testing.T) {
	a, _ := newFilter(t, "")
	b, _ := newFilter(t, "")
	learn(t, a, hamMail(1), false)
	learn(t, b, hamMail(1), false)
	if !learn(t, a, spamMail(1), true) || learn(t, a, strings.ReplaceAll(spamMail(1), "\n", "\r\n"), true) {
		t.Error("the second time counted")
	}
	before := dump(t, a)
	learn(t, a, spamMail(1), false)
	learn(t, b, spamMail(1), false)
	if x, y := dump(t, a), dump(t, b); fmt.Sprint(x) != fmt.Sprint(y) {
		t.Errorf("flipped %v\nwant %v", x, y)
	}
	learn(t, a, spamMail(1), true)
	if x := dump(t, a); fmt.Sprint(x) != fmt.Sprint(before) {
		t.Errorf("flipped back %v\nwant %v", x, before)
	}
	if s, h, err := a.Learned(context.Background()); s != 1 || h != 1 || err != nil {
		t.Errorf("learned %d %d %v", s, h, err)
	}
}

// 2 つのプロセス（ここでは 2 つの Filter）が同時に学び、判定しても、失敗も数のずれも出ない。
func TestConcurrent(t *testing.T) {
	a, dir := newFilter(t, "min_messages = 1\n")
	b := New(Options{ConfigPath: filepath.Join(dir, FileName), DB: filepath.Join(dir, "state", DBName)})
	defer b.Close()
	const n = 40
	var wg sync.WaitGroup
	for w, f := range []*Filter{a, b, a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range n {
				// 2 つずつが同じメールを学ぶ
				if _, err := f.Learn(context.Background(), strings.NewReader(spamMail(i+w/2*n)), true); err != nil {
					t.Error(err)
				}
				if _, err := f.Judge(context.Background(), strings.NewReader(hamMail(i))); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	wg.Wait()
	if s, _, err := a.Learned(context.Background()); s != 2*n || err != nil {
		t.Errorf("learned %d %v", s, err)
	}
	if c := dump(t, b)["b:無料"]; c.spam != 2*n {
		t.Errorf("count %+v", c)
	}
}

// 版の違うデータは使わない。壊れたファイルはエラーになる。消せば作り直す。
func TestBadDatabase(t *testing.T) {
	f, dir := newFilter(t, "")
	learn(t, f, spamMail(1), true)
	if _, err := f.db.db.Exec(`UPDATE meta SET value = '0' WHERE key = 'tokenizer'`); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := f.Judge(context.Background(), strings.NewReader("")); !errors.Is(err, ErrVersion) {
		t.Errorf("version: %v", err)
	}
	db := filepath.Join(dir, "state", DBName)
	for _, s := range []string{"", "-wal", "-shm"} {
		os.Remove(db + s)
	}
	if err := os.WriteFile(db, bytes.Repeat([]byte("not a database "), 100), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Judge(context.Background(), strings.NewReader("")); err == nil {
		t.Error("a broken file was used")
	}
	os.Remove(db)
	if !learn(t, f, spamMail(1), true) {
		t.Error("not made again")
	}
	// 開いている間に消しても、次に使うときに作り直す
	for _, s := range []string{"", "-wal", "-shm"} {
		os.Remove(db + s)
	}
	if !learn(t, f, spamMail(1), true) {
		t.Error("the removed file is still used")
	}
}

func TestSweep(t *testing.T) {
	f, _ := newFilter(t, "")
	learn(t, f, spamMail(1), true)
	learn(t, f, spamMail(2), true)
	if _, err := f.db.db.Exec(`UPDATE token SET day = day - 200; UPDATE meta SET value = value - 7 WHERE key = 'swept'`); err != nil {
		t.Fatal(err)
	}
	learn(t, f, hamMail(1), false)
	d := dump(t, f)
	if _, ok := d["f:win1@prize.example.net"]; ok {
		t.Error("an old rare word is left")
	}
	if d["b:無料"].spam != 2 || d["b:資料"].ham != 1 {
		t.Errorf("lost words: %v", d)
	}
}

func TestLoadConfig(t *testing.T) {
	p := filepath.Join(t.TempDir(), FileName)
	for s, ok := range map[string]bool{"": true, "mode = \"move\"": true, "mode = \"x\"": false, "ham_cutoff = 0.995": false,
		"min_messages = 0": false, "typo = 1": false, "db = \"rel.db\"": false, "db = \"~/x.db\"": true} {
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadConfig(p); (err == nil) != ok {
			t.Errorf("%q: %v", s, err)
		}
	}
	var nilf *Filter
	if nilf.Enabled() || nilf.Close() != nil || New(Options{}).Enabled() || New(Options{ConfigPath: p + ".none"}).Enabled() {
		t.Error("enabled without a configuration")
	}
}

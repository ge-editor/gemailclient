package spam

import (
	"crypto/sha256"
	"io"
	"mime"
	"net/mail"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/publicsuffix"
	"golang.org/x/text/unicode/norm"

	"github.com/ge-editor/gemailclient/mailcore/htmltext"
	"github.com/ge-editor/gemailclient/mailcore/rawtext"
	"github.com/ge-editor/gemailclient/mailcore/textenc"
)

// tokenizerVersion は語の切り方の版。切り方を変えたら上げる（前の版で学習したデータとは混ぜない）。
const tokenizerVersion = "1"

const (
	maxTokens   = 5000
	maxTokenLen = 80
)

// message は 1 通の原文から読み取ったもの。
type message struct {
	id       [sha256.Size]byte // 学習したメールを見分ける印（読んだ範囲の SHA-256）
	from     string            // 差出人のアドレス（小文字）
	authFail bool              // 自分のサーバーの Authentication-Results に失敗がある
	tokens   []string          // 重複なし
}

// parse は原文（rawtext.Read の結果）を語の集合にする。壊れた MIME や途中で切れたものも、読めたところまで使う。
// authServer は Authentication-Results を信じるサーバーの名前（空なら使わない）。
func parse(raw []byte, authServer string) message {
	m := message{id: sha256.Sum256(raw)}
	s := &set{seen: map[string]bool{}}
	h, body := rawtext.SplitHeader(raw)

	words(textenc.Header(h.Get("Subject")), "s:", s)
	name, addr := address(h.Get("From"))
	m.from = addr
	if addr != "" {
		s.add("f:" + addr)
		if _, dom, ok := strings.Cut(addr, "@"); ok {
			s.add("f:" + dom)
		}
	}
	words(name, "fn:", s)
	if h.Get("List-Id") != "" {
		s.add("h:list-id")
	}
	for _, r := range authResults(h, authServer) {
		s.add("a:" + r)
		if strings.HasSuffix(r, "=fail") {
			m.authFail = true
		}
	}

	c := rawtext.Parse(h, body)
	for _, ext := range c.Attachments {
		s.add("x:attach=" + ext)
	}
	html, text := c.HTML, c.Plain
	if strings.TrimSpace(text) == "" && html != "" {
		s.add("x:html-only")
		text = htmltext.Convert(html)
	}
	hosts(html, s)
	hosts(text, s)
	words(urlRE.ReplaceAllString(text, " "), "b:", s)
	m.tokens = s.list
	return m
}

// set は出た順の語の集合。
type set struct {
	seen map[string]bool
	list []string
}

func (s *set) add(t string) {
	if len(t) > maxTokenLen || len(s.list) >= maxTokens || s.seen[t] {
		return
	}
	s.seen[t] = true
	s.list = append(s.list, t)
}

// ---- 語 ----

type class int

const (
	sep class = iota
	han
	kata
	hira
	word // 英字・数字・その他の文字
)

func classOf(r rune) class {
	switch {
	case r == '々' || r == '〆' || unicode.Is(unicode.Han, r):
		return han
	case r == 'ー' || unicode.Is(unicode.Katakana, r):
		return kata
	case unicode.Is(unicode.Hiragana, r):
		return hira
	case unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r):
		return word
	}
	return sep
}

// words は text を語に切って prefix を付けて入れる。漢字とカタカナは文字種の並びごとに 2 文字ずつ、
// 英数字などは 1 語のまま。ひらがなだけの並びは捨てる（どのメールにもある語が多い）。
func words(text, prefix string, s *set) {
	text = norm.NFKC.String(text) // 全角英数・半角カナ・囲み文字をそろえる
	var run []rune
	cur := sep
	flush := func() {
		switch cur {
		case han, kata:
			if len(run) == 1 {
				s.add(prefix + string(run))
			}
			for i := 0; i+2 <= len(run); i++ {
				s.add(prefix + string(run[i:i+2]))
			}
		case word:
			digits := true
			for _, r := range run {
				digits = digits && unicode.IsDigit(r)
			}
			// 長い数字と長すぎる語は番号や符号なので、次のメールには出てこない
			if n := len(run); n >= 2 && n <= 24 && !(digits && n > 6) {
				s.add(prefix + strings.ToLower(string(run)))
			}
		}
		run = run[:0]
	}
	for _, r := range text {
		if unicode.Is(unicode.Cf, r) || r == utf8.RuneError {
			continue // ゼロ幅の文字など（語を分けて判定を避けるのに使われる）
		}
		if c := classOf(r); c != cur {
			flush()
			cur = c
		}
		if cur != sep {
			run = append(run, r)
		}
	}
	flush()
}

var urlRE = regexp.MustCompile(`(?i)\bhttps?://([^\s/?#"'<>\\()\[\]]+)[^\s"'<>]*`)

// hosts は text の URL のホスト名と、その登録されたドメインを入れる。
func hosts(text string, s *set) {
	for _, m := range urlRE.FindAllStringSubmatch(text, -1) {
		h := m[1]
		if i := strings.LastIndexByte(h, '@'); i >= 0 {
			h = h[i+1:]
		}
		h, _, _ = strings.Cut(h, ":")
		h = strings.Trim(strings.ToLower(h), ".")
		if h == "" {
			continue
		}
		s.add("u:" + h)
		if d, err := publicsuffix.EffectiveTLDPlusOne(h); err == nil {
			s.add("u:" + d)
		}
	}
}

// ---- ヘッダ ----

var addrRE = regexp.MustCompile(`[^\s<>"(),:;]+@[^\s<>"(),:;]+`)

// address は From の表示名とアドレス。
func address(v string) (name, addr string) {
	if l, err := (&mail.AddressParser{WordDecoder: &mime.WordDecoder{CharsetReader: rawReader}}).ParseList(v); err == nil && len(l) > 0 {
		// 名前は符号化されたままの値から textenc で読む（Core と同じ変換にする）
		return textenc.Header(displayName(v)), strings.ToLower(l[0].Address)
	}
	// 文法に合わないもの：アドレスらしい最後のもの
	if all := addrRE.FindAllString(v, -1); len(all) > 0 {
		addr = strings.ToLower(all[len(all)-1])
	}
	return textenc.Header(displayName(v)), addr
}

func rawReader(_ string, r io.Reader) (io.Reader, error) { return r, nil }

func displayName(v string) string {
	if i := strings.LastIndexByte(v, '<'); i >= 0 {
		return strings.Trim(strings.TrimSpace(v[:i]), `"`)
	}
	return ""
}

var authRE = regexp.MustCompile(`(?i)\b(spf|dkim|dmarc)\s*=\s*([a-z]+)`)

// authResults は server が付けた Authentication-Results の「spf=pass」など。ほかの名前のものは、
// 差出人が自分で書けるので使わない。
func authResults(h rawtext.Header, server string) []string {
	if server == "" {
		return nil
	}
	var out []string
	for _, f := range h {
		if !strings.EqualFold(f.Name, "Authentication-Results") {
			continue
		}
		id, rest, _ := strings.Cut(f.Value, ";")
		if w := strings.Fields(id); len(w) == 0 || !strings.EqualFold(w[0], server) {
			continue
		}
		for _, m := range authRE.FindAllStringSubmatch(rest, -1) {
			out = append(out, strings.ToLower(m[1]+"="+m[2]))
		}
	}
	return out
}

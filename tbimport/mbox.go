package tbimport

import (
	"bufio"
	"bytes"
	"io"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// X-Mozilla-Status のビット。
const (
	stRead      = 0x0001
	stReplied   = 0x0002
	stMarked    = 0x0004
	stExpunged  = 0x0008
	stForwarded = 0x1000
)

// message は mbox の 1 通。
type message struct {
	Raw       []byte // Thunderbird が足した行を除いた原文
	Status    uint16
	HasStatus bool
	Keywords  []string
	Date      time.Time
	Escaped   int // 本文の ">From " で始まる行の数（そのまま残す）
}

func (m *message) Expunged() bool { return m.Status&stExpunged != 0 }

// Flags は Maildir のフラグの文字。
func (m *message) Flags() string {
	s := ""
	for _, f := range []struct {
		bit uint16
		c   string
	}{{stMarked, "F"}, {stForwarded, "P"}, {stReplied, "R"}, {stRead, "S"}} {
		if m.Status&f.bit != 0 {
			s += f.c
		}
	}
	return s
}

var (
	// 区切りは "From - <日時>"（Thunderbird）、"From <差出人> <日時>"（ほかのソフト）、"From " だけの 3 通り。
	sepRE = regexp.MustCompile(`^From (?:|- .*\d{4}|\S+ .*\d{4}.*)\r?\n$`)
	// 時刻まである区切り。直前に空行がなくても、次の行がヘッダなら区切りと見なす
	datedRE = regexp.MustCompile(`^From (?:-|\S+) .*\d:\d\d:\d\d.*\r?\n$`)
	// 書きかけのメール（"X-Mozi" で切れている）のすぐ後ろに次の区切りが続いた行
	brokenRE = regexp.MustCompile(`^[!-9;-~]*From - .*\d:\d\d:\d\d.*\r?\n$`)
	headerRE = regexp.MustCompile(`^[!-9;-~]+:`)
	// Thunderbird がメールの先頭に足す行
	ownRE = regexp.MustCompile(`(?i)^(X-Mozilla-Status2?|X-Mozilla-Keys|X-Account-Key|X-UIDL):`)
)

func blank(l []byte) bool { return string(l) == "\n" || string(l) == "\r\n" }

// scanMbox は r のメールを順に f に渡す。本文にある "From " の行で分けないように、区切りと見なすのは
// sepRE に合い、次の行がヘッダで、直前が空行のときにする。ただし空行のない区切りも実際にあるので、
// 次の行が Thunderbird の足した行か、区切りに時刻まであるときは、直前が空行でなくてもよい。
func scanMbox(r io.Reader, f func(*message) error) error {
	br := bufio.NewReaderSize(r, 1<<20)
	next := func() ([]byte, error) {
		l, err := br.ReadBytes('\n')
		if err == io.EOF && len(l) > 0 {
			err = nil
		}
		return l, err
	}
	line, err := next()
	if err == io.EOF {
		return nil
	} else if err != nil {
		return err
	}
	if !sepRE.Match(line) {
		return errNotMbox
	}
	sep := line
	var body []byte
	prevBlank := false
	line, err = next()
	for err == nil {
		if bytes.HasPrefix(line, []byte("From ")) && sepRE.Match(line) {
			nl, nerr := next()
			if nerr != nil && nerr != io.EOF {
				return nerr
			}
			if ownRE.Match(nl) || headerRE.Match(nl) && (prevBlank || datedRE.Match(line)) || prevBlank && brokenRE.Match(nl) {
				if err := f(parseMessage(sep, body)); err != nil {
					return err
				}
				sep, body, prevBlank = line, nil, false
			} else {
				body = append(body, line...)
				prevBlank = false
			}
			line, err = nl, nerr
			continue
		}
		body = append(body, line...)
		prevBlank = blank(line)
		line, err = next()
	}
	if err != io.EOF {
		return err
	}
	return f(parseMessage(sep, body))
}

// parseMessage は区切りの行と、次の区切りまでの内容から 1 通を作る。
func parseMessage(sep, b []byte) *message {
	m := &message{}
	if i := bytes.IndexByte(b, '\n'); i >= 0 && brokenRE.Match(b[:i+1]) {
		b = b[i+1:]
	}
	// 先頭の Thunderbird の行だけを除く（途中にある同じ名前のヘッダは元のメールのもの）
	for {
		i := bytes.IndexByte(b, '\n')
		if i < 0 || !ownRE.Match(b[:i+1]) {
			break
		}
		name, val, _ := strings.Cut(string(b[:i]), ":")
		val = strings.TrimSpace(val)
		switch strings.ToLower(name) {
		case "x-mozilla-status":
			if v, err := strconv.ParseUint(val, 16, 16); err == nil {
				m.Status, m.HasStatus = uint16(v), true
			}
		case "x-mozilla-keys":
			for _, k := range strings.Fields(val) {
				// 迷惑メールの判定の結果はタグではない
				if !strings.EqualFold(k, "junk") && !strings.EqualFold(k, "nonjunk") {
					m.Keywords = append(m.Keywords, k)
				}
			}
		}
		b = b[i+1:]
	}
	// 次の区切りの前の空行 1 つは mbox のもの
	if n := len(b); n >= 2 && b[n-1] == '\n' {
		switch {
		case bytes.HasSuffix(b, []byte("\n\r\n")):
			b = b[:n-2]
		case bytes.HasSuffix(b, []byte("\n\n")):
			b = b[:n-1]
		}
	}
	m.Raw = b
	m.Date = messageDate(sep, b)
	for rest := b; ; {
		i := bytes.Index(rest, []byte("\n>"))
		if i < 0 {
			break
		}
		rest = rest[i+1:]
		if bytes.HasPrefix(bytes.TrimLeft(rest, ">"), []byte("From ")) {
			m.Escaped++
		}
	}
	return m
}

// messageDate は受信日時：いちばん上の Received、Date、mbox の区切りの順に使う。
func messageDate(sep, raw []byte) time.Time {
	ok := func(t time.Time) bool { return t.Year() >= 1980 && t.Year() < 2100 }
	var received, date string
	last := ""
	for len(raw) > 0 {
		i := bytes.IndexByte(raw, '\n')
		if i < 0 {
			i = len(raw) - 1
		}
		l := strings.TrimRight(string(raw[:i+1]), "\r\n")
		raw = raw[i+1:]
		if l == "" {
			break
		}
		if l[0] == ' ' || l[0] == '\t' {
			switch last {
			case "received":
				received += " " + strings.TrimSpace(l)
			case "date":
				date += " " + strings.TrimSpace(l)
			}
			continue
		}
		name, val, _ := strings.Cut(l, ":")
		last = strings.ToLower(strings.TrimSpace(name))
		switch {
		case last == "received" && received == "":
			received = val
		case last == "date" && date == "":
			date = strings.TrimSpace(val)
		default:
			last = ""
		}
	}
	if i := strings.LastIndex(received, ";"); i >= 0 {
		if t, err := mail.ParseDate(strings.TrimSpace(received[i+1:])); err == nil && ok(t) {
			return t
		}
	}
	if t, err := mail.ParseDate(date); err == nil && ok(t) {
		return t
	}
	if fs := strings.Fields(string(sep)); len(fs) >= 7 {
		if t, err := time.ParseInLocation("Jan 2 15:04:05 2006", strings.Join(fs[3:7], " "), time.Local); err == nil && ok(t) {
			return t
		}
	}
	return time.Now()
}

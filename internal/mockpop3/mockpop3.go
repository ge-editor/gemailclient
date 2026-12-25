// Package mockpop3 はテスト用の模擬 POP3 サーバー（127.0.0.1 だけで待ち受ける）。
// 実在のサーバーには接続しないテストのために使う。
package mockpop3

import (
	"bufio"
	"crypto/md5"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
)

// Message はサーバーにあるメール 1 通。
type Message struct {
	UID  string
	Body string // 改行は LF でも CRLF でもよい
}

// Server は模擬 POP3 サーバー。フィールドは Start の前に設定する（Messages は後から
// Add で足せる）。
type Server struct {
	User, Pass string
	NoUIDL     bool        // UIDL に -ERR を返す
	TLS        *tls.Config // 指定すると接続直後から TLS（POP3S）
	STLS       *tls.Config // 指定すると STLS に応じる

	// CutRetr が true を返すと、その RETR の途中で接続を切る（UID を渡す）。
	CutRetr func(uid string) bool
	// OnDele は DELE を受けたときに呼ばれる（UID を渡す）。
	OnDele func(uid string)

	mu       sync.Mutex
	msgs     []*Message
	commands []string
	l        net.Listener
	wg       sync.WaitGroup
}

// Add はメールを足す。
func (s *Server) Add(m ...*Message) {
	s.mu.Lock()
	s.msgs = append(s.msgs, m...)
	s.mu.Unlock()
}

// UIDs はサーバーに残っている UID。
func (s *Server) UIDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, m := range s.msgs {
		out = append(out, m.UID)
	}
	return out
}

// Commands は受けたコマンド（PASS の引数は伏せる）。
func (s *Server) Commands() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.commands...)
}

// Start は 127.0.0.1 の空きポートで待ち受け、アドレスを返す。
func (s *Server) Start() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	if s.TLS != nil {
		l = tls.NewListener(l, s.TLS)
	}
	s.l = l
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			s.wg.Add(1)
			go func() { defer s.wg.Done(); s.serve(c) }()
		}
	}()
	return l.Addr().String(), nil
}

// Close は待受を閉じ、接続が終わるのを待つ。
func (s *Server) Close() {
	if s.l != nil {
		s.l.Close()
	}
	s.wg.Wait()
}

const timestamp = "<1896.697170952@mock.example>"

func (s *Server) serve(c net.Conn) {
	defer c.Close()
	r := bufio.NewReader(c)
	w := bufio.NewWriter(c)
	reply := func(format string, a ...any) { fmt.Fprintf(w, format+"\r\n", a...); w.Flush() }
	reply("+OK mock POP3 ready %s", timestamp)
	var user string
	authed := false
	deleted := map[int]bool{}
	var view []*Message // セッション開始時の一覧（番号はこの中の位置 + 1）
	get := func(arg string) (int, *Message) {
		n, err := strconv.Atoi(arg)
		if err != nil || n < 1 || n > len(view) || deleted[n] {
			return 0, nil
		}
		return n, view[n-1]
	}
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		cmd, arg, _ := strings.Cut(line, " ")
		cmd = strings.ToUpper(cmd)
		s.mu.Lock()
		if cmd == "PASS" || cmd == "APOP" {
			s.commands = append(s.commands, cmd+" ***")
		} else {
			s.commands = append(s.commands, line)
		}
		s.mu.Unlock()
		if !authed {
			switch cmd {
			case "CAPA":
				reply("+OK")
				if s.STLS != nil {
					reply("STLS")
				}
				reply("USER")
				if !s.NoUIDL {
					reply("UIDL")
				}
				reply(".")
			case "STLS":
				if s.STLS == nil {
					reply("-ERR no STLS")
					continue
				}
				reply("+OK begin TLS")
				tc := tls.Server(c, s.STLS)
				if err := tc.Handshake(); err != nil {
					return
				}
				c = tc
				r, w = bufio.NewReader(tc), bufio.NewWriter(tc)
			case "USER":
				user = arg
				reply("+OK")
			case "PASS":
				if user == s.User && arg == s.Pass {
					authed = true
				}
			case "APOP":
				u, d, _ := strings.Cut(arg, " ")
				sum := md5.Sum([]byte(timestamp + s.Pass))
				if u == s.User && d == hex.EncodeToString(sum[:]) {
					authed = true
				}
			case "QUIT":
				reply("+OK bye")
				return
			default:
				reply("-ERR authenticate first")
				continue
			}
			if cmd == "PASS" || cmd == "APOP" {
				if authed {
					s.mu.Lock()
					view = append([]*Message(nil), s.msgs...)
					s.mu.Unlock()
					reply("+OK logged in")
				} else {
					reply("-ERR authentication failed")
				}
			}
			continue
		}
		switch cmd {
		case "STAT":
			reply("+OK %d 0", len(view)-len(deleted))
		case "LIST":
			reply("+OK")
			for i, m := range view {
				if !deleted[i+1] {
					reply("%d %d", i+1, len(m.Body))
				}
			}
			reply(".")
		case "UIDL":
			if s.NoUIDL {
				reply("-ERR UIDL not supported")
				continue
			}
			reply("+OK")
			for i, m := range view {
				if !deleted[i+1] {
					reply("%d %s", i+1, m.UID)
				}
			}
			reply(".")
		case "RETR":
			_, m := get(arg)
			if m == nil {
				reply("-ERR no such message")
				continue
			}
			reply("+OK")
			body := strings.ReplaceAll(strings.ReplaceAll(m.Body, "\r\n", "\n"), "\n", "\r\n")
			lines := strings.SplitAfter(body, "\r\n")
			cut := s.CutRetr != nil && s.CutRetr(m.UID)
			for i, l := range lines {
				if cut && i == len(lines)/2 {
					w.Flush()
					return // 途中で切る（QUIT していないので DELE は無効）
				}
				if strings.HasPrefix(l, ".") {
					l = "." + l
				}
				w.WriteString(l)
			}
			if !strings.HasSuffix(body, "\r\n") {
				w.WriteString("\r\n")
			}
			reply(".")
		case "DELE":
			n, m := get(arg)
			if m == nil {
				reply("-ERR no such message")
				continue
			}
			if s.OnDele != nil {
				s.OnDele(m.UID)
			}
			deleted[n] = true
			reply("+OK deleted")
		case "RSET":
			deleted = map[int]bool{}
			reply("+OK")
		case "NOOP":
			reply("+OK")
		case "QUIT":
			s.mu.Lock()
			var keep []*Message
			for _, m := range s.msgs {
				gone := false
				for n := range deleted {
					if view[n-1] == m {
						gone = true
					}
				}
				if !gone {
					keep = append(keep, m)
				}
			}
			s.msgs = keep
			s.mu.Unlock()
			reply("+OK bye")
			return
		default:
			reply("-ERR unknown command")
		}
	}
}

package pop3

import (
	"bufio"
	"bytes"
	"context"
	"crypto/md5"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// Security は接続の保護の仕方。
type Security string

const (
	SecurityTLS      Security = "tls"      // 接続直後から TLS（POP3S、既定のポート 995）
	SecurityStartTLS Security = "starttls" // 平文で接続して STLS（RFC 2595、既定のポート 110）
	SecurityNone     Security = "none"     // 平文。loopback のサーバーにだけ使える
)

// DefaultTimeout は 1 回の読み書きの待ち時間。
const DefaultTimeout = 60 * time.Second

// Error は POP3 サーバーの -ERR 応答。
type Error struct {
	Command string // パスワードは入れない
	Text    string
}

func (e *Error) Error() string { return fmt.Sprintf("pop3: %s: -ERR %s", e.Command, e.Text) }

// Client は最小限の POP3 クライアント（RFC 1939、2449 の CAPA、2595 の STLS）。
// メールは 1 行ずつ読んで io.Writer に流すので、大きなメールでもメモリに溜めない。
type Client struct {
	conn     net.Conn
	r        *bufio.Reader
	timeout  time.Duration
	greeting string
	host     string
}

// UIDEntry は UIDL の 1 行。
type UIDEntry struct {
	Num int    // メッセージ番号（このセッションの中だけ有効）
	UID string // 一意な ID（セッションをまたいで変わらない）
}

// Dial は addr（host:port）に接続し、挨拶を読む。SecurityStartTLS なら STLS まで行う。
// tlsConfig の ServerName が空ならホスト名を入れる。証明書は常に検証する。
func Dial(ctx context.Context, addr string, sec Security, tlsConfig *tls.Config) (*Client, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if tlsConfig == nil {
		tlsConfig = &tls.Config{}
	}
	tlsConfig = tlsConfig.Clone()
	if tlsConfig.ServerName == "" {
		tlsConfig.ServerName = host
	}
	if tlsConfig.MinVersion == 0 {
		tlsConfig.MinVersion = tls.VersionTLS12
	}
	var d net.Dialer
	var conn net.Conn
	switch sec {
	case SecurityTLS:
		td := tls.Dialer{NetDialer: &d, Config: tlsConfig}
		conn, err = td.DialContext(ctx, "tcp", addr)
	case SecurityStartTLS, SecurityNone:
		conn, err = d.DialContext(ctx, "tcp", addr)
	default:
		return nil, fmt.Errorf("pop3: unknown security %q", sec)
	}
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn, r: bufio.NewReader(conn), timeout: DefaultTimeout, host: host}
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	if c.greeting, err = c.response("greeting"); err != nil {
		conn.Close()
		return nil, err
	}
	if sec == SecurityStartTLS {
		if err := c.startTLS(tlsConfig); err != nil {
			conn.Close()
			return nil, err
		}
	}
	return c, nil
}

func (c *Client) startTLS(conf *tls.Config) error {
	if _, err := c.cmd("STLS", "STLS"); err != nil {
		return fmt.Errorf("pop3: STLS not available: %w", err)
	}
	tc := tls.Client(c.conn, conf)
	tc.SetDeadline(time.Now().Add(c.timeout))
	if err := tc.Handshake(); err != nil {
		return err
	}
	c.conn = tc
	c.r = bufio.NewReader(tc)
	return nil
}

// Close は接続を閉じる（QUIT しないので、DELE は取り消される）。
func (c *Client) Close() error { return c.conn.Close() }

func (c *Client) readLine() (string, error) {
	c.conn.SetReadDeadline(time.Now().Add(c.timeout))
	line, err := c.r.ReadString('\n')
	if err != nil {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// response は 1 行の応答を読み、+OK の後ろを返す。
func (c *Client) response(name string) (string, error) {
	line, err := c.readLine()
	if err != nil {
		return "", err
	}
	switch {
	case strings.HasPrefix(line, "+OK"):
		return strings.TrimSpace(line[3:]), nil
	case strings.HasPrefix(line, "-ERR"):
		return "", &Error{Command: name, Text: strings.TrimSpace(line[4:])}
	}
	return "", fmt.Errorf("pop3: %s: unexpected response %q", name, line)
}

// cmd は 1 行のコマンドを送って応答を読む。name はエラーに出す名前（パスワードを入れない）。
func (c *Client) cmd(name, line string) (string, error) {
	if strings.ContainsAny(line, "\r\n") {
		return "", fmt.Errorf("pop3: %s: CR/LF in command", name)
	}
	c.conn.SetWriteDeadline(time.Now().Add(c.timeout))
	if _, err := io.WriteString(c.conn, line+"\r\n"); err != nil {
		return "", err
	}
	return c.response(name)
}

// multiline は "." までの複数行を読み、ドットの詰め物を外して行ごとに f に渡す（改行なし）。
func (c *Client) multiline(f func(line []byte) error) error {
	for {
		c.conn.SetReadDeadline(time.Now().Add(c.timeout))
		line, err := c.r.ReadSlice('\n')
		if err == bufio.ErrBufferFull {
			// 長い行：続きをつなげる
			buf := append([]byte(nil), line...)
			for err == bufio.ErrBufferFull {
				line, err = c.r.ReadSlice('\n')
				buf = append(buf, line...)
			}
			line = buf
		}
		if err != nil {
			return err
		}
		line = bytes.TrimRight(line, "\r\n")
		if len(line) == 1 && line[0] == '.' {
			return nil
		}
		if len(line) > 0 && line[0] == '.' {
			line = line[1:]
		}
		if err := f(line); err != nil {
			return err
		}
	}
}

// Capa は CAPA の結果（大文字の名前と引数）。対応しないサーバーでは nil。
func (c *Client) Capa() ([]string, error) {
	if _, err := c.cmd("CAPA", "CAPA"); err != nil {
		var pe *Error
		if errors.As(err, &pe) {
			return nil, nil
		}
		return nil, err
	}
	var caps []string
	err := c.multiline(func(l []byte) error { caps = append(caps, string(l)); return nil })
	return caps, err
}

// Login は USER / PASS で認証する。
func (c *Client) Login(user, pass string) error {
	if _, err := c.cmd("USER", "USER "+user); err != nil {
		return err
	}
	_, err := c.cmd("PASS", "PASS "+pass)
	return err
}

// APOP は APOP で認証する（挨拶に <timestamp> が無いサーバーではエラー）。
func (c *Client) APOP(user, pass string) error {
	i, j := strings.IndexByte(c.greeting, '<'), strings.LastIndexByte(c.greeting, '>')
	if i < 0 || j < i {
		return errors.New("pop3: server does not support APOP (no timestamp in greeting)")
	}
	sum := md5.Sum([]byte(c.greeting[i:j+1] + pass))
	_, err := c.cmd("APOP", "APOP "+user+" "+hex.EncodeToString(sum[:]))
	return err
}

// UIDL は全メールの番号と UID を返す。対応しないサーバーでは *Error。
func (c *Client) UIDL() ([]UIDEntry, error) {
	if _, err := c.cmd("UIDL", "UIDL"); err != nil {
		return nil, err
	}
	var out []UIDEntry
	err := c.multiline(func(l []byte) error {
		f := strings.Fields(string(l))
		if len(f) != 2 {
			return fmt.Errorf("pop3: bad UIDL line %q", l)
		}
		n, err := strconv.Atoi(f[0])
		if err != nil {
			return fmt.Errorf("pop3: bad UIDL line %q", l)
		}
		out = append(out, UIDEntry{Num: n, UID: f[1]})
		return nil
	})
	return out, err
}

// List は全メールの番号を返す（UIDL が無いサーバー用）。
func (c *Client) List() ([]int, error) {
	if _, err := c.cmd("LIST", "LIST"); err != nil {
		return nil, err
	}
	var out []int
	err := c.multiline(func(l []byte) error {
		f := strings.Fields(string(l))
		if len(f) < 1 {
			return fmt.Errorf("pop3: bad LIST line %q", l)
		}
		n, err := strconv.Atoi(f[0])
		if err != nil {
			return fmt.Errorf("pop3: bad LIST line %q", l)
		}
		out = append(out, n)
		return nil
	})
	return out, err
}

// Retr はメール n を w に書く。改行は LF にする（Dovecot の Maildir と同じ）。
// 途中で切れたらエラーを返す（w には途中までが書かれている）。
func (c *Client) Retr(n int, w io.Writer) error {
	if _, err := c.cmd("RETR", fmt.Sprintf("RETR %d", n)); err != nil {
		return err
	}
	bw := bufio.NewWriter(w)
	err := c.multiline(func(l []byte) error {
		if _, err := bw.Write(l); err != nil {
			return err
		}
		return bw.WriteByte('\n')
	})
	if err != nil {
		return err
	}
	return bw.Flush()
}

// Dele はメール n に削除の印を付ける（QUIT で確定する）。
func (c *Client) Dele(n int) error {
	_, err := c.cmd("DELE", fmt.Sprintf("DELE %d", n))
	return err
}

// Quit は QUIT して閉じる。+OK が返れば DELE が確定している。
func (c *Client) Quit() error {
	_, err := c.cmd("QUIT", "QUIT")
	c.conn.Close()
	return err
}

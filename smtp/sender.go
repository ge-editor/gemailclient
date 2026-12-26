package smtp

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"

	"github.com/ge-editor/gemailclient/mailcore"
)

// Security は接続の保護の仕方。
type Security string

const (
	SecurityTLS      Security = "tls"      // 接続直後から TLS（SMTPS、既定のポート 465）
	SecurityStartTLS Security = "starttls" // STARTTLS（既定のポート 587）
	SecurityNone     Security = "none"     // 平文。loopback のサーバーにだけ使える
)

// SentSaver は送信済みメールの保存先。mailcore の Backend（IMAP APPEND）で実装する
// （BackendSentSaver）。
type SentSaver interface {
	SaveSent(ctx context.Context, account mailcore.AccountID, raw []byte, date time.Time) (mailcore.MessageID, error)
}

// BackendSentSaver は mailcore.Backend の Append で送信済みメールボックスに保存する。
type BackendSentSaver struct {
	Backend mailcore.Backend
	Mailbox mailcore.MailboxName // 例 "Sent"
	// ID は APPENDUID から MessageID を作る（Core の内部形式）。nil なら空の ID を返す。
	ID func(uidValidity uint32, uid mailcore.UID) mailcore.MessageID
}

func (s BackendSentSaver) SaveSent(ctx context.Context, _ mailcore.AccountID, raw []byte, date time.Time) (mailcore.MessageID, error) {
	uv, uid, err := s.Backend.Append(ctx, s.Mailbox, strings.NewReader(string(raw)), []mailcore.Flag{mailcore.FlagSeen}, date)
	if err != nil {
		return "", err
	}
	if s.ID == nil || uid == 0 {
		return "", nil
	}
	return s.ID(uv, uid), nil
}

// Config は 1 アカウント分の SMTP 送信の設定。
type Config struct {
	Account mailcore.AccountID
	// AccountName はアカウントの表示名（エラーの文に出す。空なら ID だけ）。
	AccountName string
	Server      string // host:port
	Security    Security
	Username    string // 空なら認証しない
	// Password はパスワードを返す（account パッケージがキーリングなどから取る）。
	Password func(ctx context.Context) (string, error)
	Auth     string         // "plain" / "login" / ""（サーバーの対応から PLAIN、LOGIN の順に選ぶ）
	RootCAs  *x509.CertPool // nil ならシステムの CA。証明書は常に検証する
	// StateDir はジョブを置くディレクトリ（ge の状態ディレクトリの下。アカウントごとに分ける）。
	StateDir string
	Saver    SentSaver
	// DeleteDraft は SMTP が受理した後に下書きを消す（nil なら消さない）。
	DeleteDraft func(ctx context.Context, id mailcore.MessageID) error
	Timeout     time.Duration // 1 回の送信の上限（既定 5 分）
	// Charset は送るメールの文字コード（空は UTF-8。ISO-2022-JP で表せなければ UTF-8 にして、
	// ジョブの Note で知らせる）。
	Charset Charset
	Logger  *log.Logger
}

// ジョブの状態の保存名。
var stateNames = map[mailcore.SendState]string{
	mailcore.SendQueued:     "queued",
	mailcore.SendSending:    "sending",
	mailcore.SendSent:       "sent",
	mailcore.SendSaved:      "saved",
	mailcore.SendFailed:     "failed",
	mailcore.SendUnknown:    "unknown",
	mailcore.SendSaveFailed: "save_failed",
}

func stateFromName(s string) (mailcore.SendState, bool) {
	for k, v := range stateNames {
		if v == s {
			return k, true
		}
	}
	return 0, false
}

// jobFile は job.json の中身。
type jobFile struct {
	ID        mailcore.SendJobID `json:"id"`
	Account   mailcore.AccountID `json:"account"`
	State     string             `json:"state"`
	Subject   string             `json:"subject"`
	Updated   time.Time          `json:"updated"`
	LastError string             `json:"last_error,omitempty"`
	Sent      mailcore.MessageID `json:"sent,omitempty"`
	Draft     mailcore.MessageID `json:"draft,omitempty"`
	From      string             `json:"from"`
	Rcpt      []string           `json:"rcpt"`
	Date      time.Time          `json:"date"`
	// Bcc は送信済みに保存する写しに足す Bcc ヘッダ（Built.Bcc）。message.eml には入れない。
	Bcc string `json:"bcc_header,omitempty"`
	// Fallback は send_charset の文字コードで表せない文字があって UTF-8 で送るとき、その文字。
	Fallback string `json:"charset_fallback,omitempty"`
}

func (s *Sender) public(j *jobFile) mailcore.SendJob {
	st, _ := stateFromName(j.State)
	sj := mailcore.SendJob{ID: j.ID, Account: j.Account, State: st, Subject: j.Subject, Updated: j.Updated, Sent: j.Sent,
		From: j.From, Server: s.cfg.Server, CharsetFallback: j.Fallback}
	if j.LastError != "" {
		sj.LastError = errors.New(j.LastError)
	}
	return sj
}

// Sender は mailcore.Sender の SMTP 実装。
//
// 送信は「ジョブ」で、状態を StateDir/<ID>/job.json に原子的に書く（メッセージ本体は
// 同じディレクトリの message.eml。再送でも同じバイト列を使う）。送信済みには、message.eml に
// Bcc ヘッダを足した写しを保存する（SentCopy。Bcc は job.json にだけ持ち、送るものには入れない）。
//
//		queued → sending → sent（SMTP が受理）→ saved（送信済みに保存して完了）
//		                 ↘ failed（受理されなかったことが確か）
//		                 ↘ unknown（DATA の終わりを送った後で切れた等。届いたか分からない）
//		         sent → save_failed（保存だけ再試行できる。再送はしない）
//
//	  - ジョブの ID は同じ下書きから同じ値になり（下書きの ID、無ければ内容から作る）、
//	    Message-ID ヘッダにも使う。同じ ID のジョブがあれば Submit は新しく作らない（二重送信の防止）。
//	  - unknown は自動で再送しない。Retry に force を付けたときだけ送る。
//	  - 起動時に sending のまま残っていたジョブ（送信中にプロセスが止まった）は unknown にする。
type Sender struct {
	cfg    Config
	logger *log.Logger

	mu       sync.Mutex
	jobs     map[mailcore.SendJobID]*jobFile
	watchers map[int]chan mailcore.SendJob
	nextW    int

	queue  chan mailcore.SendJobID
	stop   chan struct{} // 閉じると新しいジョブを取らない（Drain）
	once   sync.Once
	lock   *os.File
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

var _ mailcore.Sender = (*Sender)(nil)

// NewSender は StateDir のジョブを読み込み、送信を始める。
func NewSender(cfg Config) (*Sender, error) {
	host, _, err := net.SplitHostPort(cfg.Server)
	if err != nil {
		return nil, fmt.Errorf("smtp: server: %w", err)
	}
	if cfg.Security == "" {
		cfg.Security = SecurityStartTLS
	}
	switch cfg.Security {
	case SecurityTLS, SecurityStartTLS:
	case SecurityNone:
		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			return nil, errors.New("smtp: security = none is allowed only for a loopback server")
		}
	default:
		return nil, fmt.Errorf("smtp: unknown security %q", cfg.Security)
	}
	if cfg.StateDir == "" || cfg.Saver == nil {
		return nil, errors.New("smtp: StateDir and Saver are required")
	}
	if cfg.Username != "" && cfg.Password == nil {
		return nil, errors.New("smtp: Password is required with Username")
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 5 * time.Minute
	}
	if cfg.Logger == nil {
		cfg.Logger = log.New(os.Stderr, "smtp: ", log.LstdFlags)
	}
	if err := os.MkdirAll(cfg.StateDir, 0700); err != nil {
		return nil, err
	}
	lf, err := os.OpenFile(filepath.Join(cfg.StateDir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lf.Close()
		return nil, fmt.Errorf("smtp: %s is used by another process: %w", cfg.StateDir, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Sender{cfg: cfg, logger: cfg.Logger, jobs: map[mailcore.SendJobID]*jobFile{}, watchers: map[int]chan mailcore.SendJob{},
		queue: make(chan mailcore.SendJobID, 1024), stop: make(chan struct{}), lock: lf, ctx: ctx, cancel: cancel}
	if err := s.load(); err != nil {
		lf.Close()
		cancel()
		return nil, err
	}
	s.wg.Add(1)
	go s.worker()
	return s, nil
}

// Server は送る先の SMTP サーバー（host:port）。
func (s *Sender) Server() string { return s.cfg.Server }

// Drain は新しいジョブを取るのをやめ、送信中のものが終わるのを待つ（設定を読み直して
// Sender を作り直す前に呼ぶ。送信を途中で切らないため）。送っていないジョブは queued のまま
// ディレクトリに残り、同じ StateDir で作った次の Sender が送る。この後は Close だけを呼ぶ。
func (s *Sender) Drain(ctx context.Context) error {
	s.once.Do(func() { close(s.stop) })
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close は送信を止める（送信中のものは unknown か failed になる）。
func (s *Sender) Close() error {
	s.cancel()
	s.wg.Wait()
	return s.lock.Close()
}

func (s *Sender) jobDir(id mailcore.SendJobID) string {
	return filepath.Join(s.cfg.StateDir, string(id))
}

func (s *Sender) load() error {
	ents, err := os.ReadDir(s.cfg.StateDir)
	if err != nil {
		return err
	}
	var pending []*jobFile
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(s.cfg.StateDir, e.Name(), "job.json"))
		if err != nil {
			continue // 作りかけ（job.json を書く前に止まった）。送っていない
		}
		var j jobFile
		if err := json.Unmarshal(b, &j); err != nil {
			return fmt.Errorf("smtp: %s: %w", e.Name(), err)
		}
		if _, ok := stateFromName(j.State); !ok {
			return fmt.Errorf("smtp: %s: unknown state %q", e.Name(), j.State)
		}
		s.jobs[j.ID] = &j
		switch j.State {
		case "sending":
			// 送信中に止まった：届いたか分からないので自動で再送しない
			j.State = stateNames[mailcore.SendUnknown]
			j.LastError = "interrupted while sending; it may or may not have been delivered"
			j.Updated = time.Now()
			if err := s.persist(&j); err != nil {
				return err
			}
		case "queued", "sent":
			pending = append(pending, &j)
		case "saved":
			// saved を記録した後、本体を消す前に止まった：本体はもう要らない
			if err := os.Remove(filepath.Join(s.jobDir(j.ID), "message.eml")); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	sort.Slice(pending, func(a, b int) bool { return pending[a].Updated.Before(pending[b].Updated) })
	for _, j := range pending {
		s.queue <- j.ID
	}
	return nil
}

// persist は job.json を原子的に書く。
func (s *Sender) persist(j *jobFile) error {
	b, err := json.MarshalIndent(j, "", "\t")
	if err != nil {
		return err
	}
	return writeFileAtomic(filepath.Join(s.jobDir(j.ID), "job.json"), b)
}

func writeFileAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// JobIDFor は下書きからジョブの ID を作る。同じ下書き（同じ下書き ID、無ければ同じ内容）
// からは同じ値になる。
func JobIDFor(account mailcore.AccountID, d mailcore.Draft, draft mailcore.MessageID) mailcore.SendJobID {
	h := sha256.New()
	fmt.Fprintf(h, "gemail-send-v1\x00%s\x00", account)
	if draft != "" {
		fmt.Fprintf(h, "draft\x00%s", draft)
	} else {
		b, _ := json.Marshal(d)
		h.Write([]byte("content\x00"))
		h.Write(b)
	}
	return mailcore.SendJobID(hex.EncodeToString(h.Sum(nil))[:32])
}

func messageIDFor(id mailcore.SendJobID, from string) string {
	domain := "localhost"
	if i := strings.LastIndexByte(from, '@'); i >= 0 && i+1 < len(from) {
		domain = from[i+1:]
	}
	return string(id) + ".gemail@" + domain
}

// Submit は下書きを送信キューに入れる。同じ ID のジョブがあれば、状態にかかわらず
// 新しく作らずにそれを返す（失敗したものを送り直すのは Retry）。
func (s *Sender) Submit(ctx context.Context, d mailcore.Draft, draft mailcore.MessageID) (mailcore.SendJob, error) {
	if d.Account == "" {
		d.Account = s.cfg.Account
	}
	if d.Account != s.cfg.Account {
		return mailcore.SendJob{}, fmt.Errorf("smtp: draft is for account %q, not %q", d.Account, s.cfg.Account)
	}
	id := JobIDFor(d.Account, d, draft)
	s.mu.Lock()
	defer s.mu.Unlock()
	if j := s.jobs[id]; j != nil {
		return s.public(j), nil
	}
	built, err := BuildMessage(d, BuildOptions{MessageID: messageIDFor(id, d.From.Address),
		InReplyTo: d.InReplyToHeader, References: d.References, Charset: s.cfg.Charset})
	if err != nil {
		return mailcore.SendJob{}, &mailcore.Error{Kind: mailcore.KindInvalid, Err: err}
	}
	j := &jobFile{ID: id, Account: d.Account, State: stateNames[mailcore.SendQueued], Subject: d.Subject,
		Updated: time.Now(), Draft: draft, From: built.From, Rcpt: built.Rcpt, Date: built.Date, Bcc: built.Bcc}
	if built.Fallback != 0 {
		j.Fallback = string(built.Fallback)
		s.logger.Printf("%s: send_charset %s: %q cannot be encoded; sending as UTF-8", id, s.cfg.Charset, built.Fallback)
	}
	dir := s.jobDir(id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return mailcore.SendJob{}, err
	}
	// message.eml を先に書き、job.json を書いた時点でジョブができる
	if err := writeFileAtomic(filepath.Join(dir, "message.eml"), built.Raw); err != nil {
		return mailcore.SendJob{}, err
	}
	if err := s.persist(j); err != nil {
		return mailcore.SendJob{}, err
	}
	s.jobs[id] = j
	s.notifyLocked(j)
	s.queue <- id
	return s.public(j), nil
}

func (s *Sender) Job(_ context.Context, id mailcore.SendJobID) (mailcore.SendJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[id]
	if j == nil {
		return mailcore.SendJob{}, mailcore.ErrNotFound
	}
	return s.public(j), nil
}

// Jobs は完了していない（saved 以外の）ジョブを返す。
func (s *Sender) Jobs(context.Context) ([]mailcore.SendJob, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []mailcore.SendJob
	for _, j := range s.jobs {
		if j.State != stateNames[mailcore.SendSaved] {
			out = append(out, s.public(j))
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Updated.Before(out[b].Updated) })
	return out, nil
}

// Retry は failed を送り直し、save_failed は保存だけやり直す。unknown は force のときだけ送り直す。
func (s *Sender) Retry(_ context.Context, id mailcore.SendJobID, force bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[id]
	if j == nil {
		return mailcore.ErrNotFound
	}
	switch j.State {
	case stateNames[mailcore.SendFailed]:
		j.State = stateNames[mailcore.SendQueued]
	case stateNames[mailcore.SendUnknown]:
		if !force {
			return &mailcore.Error{Kind: mailcore.KindConflict, Err: errors.New("smtp: delivery is unknown; retry with force to send it again")}
		}
		j.State = stateNames[mailcore.SendQueued]
	case stateNames[mailcore.SendSaveFailed]:
		j.State = stateNames[mailcore.SendSent]
	default:
		return &mailcore.Error{Kind: mailcore.KindConflict, Err: fmt.Errorf("smtp: job is %s", j.State)}
	}
	j.LastError = ""
	j.Updated = time.Now()
	if err := s.persist(j); err != nil {
		return err
	}
	s.notifyLocked(j)
	s.queue <- id
	return nil
}

// Cancel は送っていない（queued / failed / unknown）ジョブを消す。
func (s *Sender) Cancel(_ context.Context, id mailcore.SendJobID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[id]
	if j == nil {
		return mailcore.ErrNotFound
	}
	switch j.State {
	case stateNames[mailcore.SendQueued], stateNames[mailcore.SendFailed], stateNames[mailcore.SendUnknown]:
	default:
		return &mailcore.Error{Kind: mailcore.KindConflict, Err: fmt.Errorf("smtp: cannot cancel a job that is %s", j.State)}
	}
	if err := os.RemoveAll(s.jobDir(id)); err != nil {
		return err
	}
	delete(s.jobs, id)
	return nil
}

func (s *Sender) Watch() (<-chan mailcore.SendJob, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := make(chan mailcore.SendJob, 64)
	n := s.nextW
	s.nextW++
	s.watchers[n] = ch
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if c, ok := s.watchers[n]; ok {
			delete(s.watchers, n)
			close(c)
		}
	}
}

func (s *Sender) notifyLocked(j *jobFile) {
	pj := s.public(j)
	for _, ch := range s.watchers {
		select {
		case ch <- pj:
		default: // 読まれていなければ捨てる（Job で取り直せる）
		}
	}
}

// setState は状態を変えて書き、通知する。
func (s *Sender) setState(j *jobFile, st mailcore.SendState, lastErr error) error {
	return s.setStateThen(j, st, lastErr, nil)
}

// setStateThen は状態を記録し、then（あれば。引数は記録できたか）を呼んでから知らせる。
func (s *Sender) setStateThen(j *jobFile, st mailcore.SendState, lastErr error, then func(persisted bool)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j.State = stateNames[st]
	j.LastError = ""
	if lastErr != nil {
		j.LastError = lastErr.Error()
	}
	j.Updated = time.Now()
	switch st {
	case mailcore.SendFailed, mailcore.SendUnknown, mailcore.SendSaveFailed:
		s.logger.Printf("send %s: %s: %s", j.ID, j.State, j.LastError)
	}
	err := s.persist(j)
	if then != nil {
		then(err == nil)
	}
	s.notifyLocked(j)
	return err
}

func (s *Sender) worker() {
	defer s.wg.Done()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.stop:
			return
		case id := <-s.queue:
			select {
			case <-s.stop: // Drain の後は取らない（queued のまま次の Sender に任せる）
				return
			default:
			}
			s.process(id)
		}
	}
}

func (s *Sender) process(id mailcore.SendJobID) {
	s.mu.Lock()
	j := s.jobs[id]
	var state string
	if j != nil {
		state = j.State
	}
	s.mu.Unlock()
	if j == nil {
		return // 取り消された
	}
	raw, err := os.ReadFile(filepath.Join(s.jobDir(id), "message.eml"))
	if err != nil {
		s.setState(j, mailcore.SendFailed, err)
		return
	}
	switch state {
	case stateNames[mailcore.SendQueued]:
		// sending を書いてから接続する。これより後に止まると、起動時に unknown になる
		if err := s.setState(j, mailcore.SendSending, nil); err != nil {
			s.logger.Printf("%s: %v", id, err)
			return
		}
		ctx, cancel := context.WithTimeout(s.ctx, s.cfg.Timeout)
		res, err := s.send(ctx, j, raw)
		cancel()
		switch res {
		case sendAccepted:
			if err := s.setState(j, mailcore.SendSent, nil); err != nil {
				s.logger.Printf("%s: %v", id, err)
				return
			}
			if j.Draft != "" && s.cfg.DeleteDraft != nil {
				if err := s.cfg.DeleteDraft(s.ctx, j.Draft); err != nil {
					s.logger.Printf("%s: deleting draft: %v", id, err)
				}
			}
		case sendRejected:
			s.setState(j, mailcore.SendFailed, err)
			return
		default:
			s.setState(j, mailcore.SendUnknown, err)
			return
		}
		fallthrough
	case stateNames[mailcore.SendSent]:
		sent, err := s.cfg.Saver.SaveSent(s.ctx, j.Account, SentCopy(raw, j.Bcc), j.Date)
		if err != nil {
			err = s.stageErr(StageSave, err)
			// 送信は済んでいるので、再送はしない
			s.setState(j, mailcore.SendSaveFailed, err)
			return
		}
		s.mu.Lock()
		j.Sent = sent
		s.mu.Unlock()
		// saved を記録してから本体を消し、最後に知らせる（知らせを受けた側には、もう本体が無い）。
		// 本体はもう要らない（job.json は二重送信の防止のために残す）。記録に失敗したら、
		// 再起動後に保存し直せるよう本体を残す。
		s.setStateThen(j, mailcore.SendSaved, nil, func(persisted bool) {
			if persisted {
				os.Remove(filepath.Join(s.jobDir(id), "message.eml"))
			}
		})
	}
}

type sendResult int

const (
	sendRejected sendResult = iota // 受理されていないことが確か
	sendUnknown                    // 受理されたか分からない
	sendAccepted
)

// send は 1 通送る。DATA の終わりを送るより前の失敗は sendRejected、終わりを送った後の
// 応答が読めなかったときは sendUnknown。
func (s *Sender) send(ctx context.Context, j *jobFile, raw []byte) (sendResult, error) {
	c, err := s.dial(ctx)
	if err != nil {
		return sendRejected, err // dial が段階を付ける
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	// EHLO は "localhost" で送る（STARTTLS のときは TLS の前後で 2 回。dial の中で済んでいる）
	if s.cfg.Security != SecurityStartTLS {
		if err := c.Hello("localhost"); err != nil {
			return sendRejected, s.stageErr(StageGreeting, err)
		}
	}
	if s.cfg.Security != SecurityNone {
		if _, ok := c.TLSConnectionState(); !ok {
			return sendRejected, s.stageErr(StageTLS, errors.New("smtp: connection is not encrypted"))
		}
	}
	if s.cfg.Username != "" {
		pass, err := s.cfg.Password(ctx)
		if err != nil {
			return sendRejected, s.stageErr(StageAuth, err)
		}
		var a sasl.Client
		mech := strings.ToLower(s.cfg.Auth)
		if mech == "" {
			if c.SupportsAuth("PLAIN") {
				mech = "plain"
			} else if c.SupportsAuth("LOGIN") {
				mech = "login"
			} else {
				return sendRejected, s.stageErr(StageAuth, errors.New("smtp: server offers neither AUTH PLAIN nor LOGIN"))
			}
		}
		switch mech {
		case "plain":
			a = sasl.NewPlainClient("", s.cfg.Username, pass)
		case "login":
			a = sasl.NewLoginClient(s.cfg.Username, pass)
		default:
			return sendRejected, s.stageErr(StageAuth, fmt.Errorf("smtp: unknown auth %q", s.cfg.Auth))
		}
		if err := c.Auth(a); err != nil {
			return sendRejected, s.stageErr(StageAuth, &mailcore.Error{Kind: mailcore.KindAuth, Err: err})
		}
	}
	if err := c.Mail(j.From, nil); err != nil {
		return sendRejected, s.stageErr(StageMail, err)
	}
	for _, r := range j.Rcpt {
		if err := c.Rcpt(r, nil); err != nil {
			return sendRejected, s.stageErr(StageRcpt, fmt.Errorf("%s: %w", r, err))
		}
	}
	w, err := c.Data()
	if err != nil {
		return sendRejected, s.stageErr(StageData, err)
	}
	if _, err := w.Write(raw); err != nil {
		// 終わりの "." を送っていないので受理されない
		return sendRejected, s.stageErr(StageData, err)
	}
	if err := w.Close(); err != nil {
		var se *gosmtp.SMTPError
		if errors.As(err, &se) {
			return sendRejected, s.stageErr(StageData, err) // サーバーが DATA を拒否した
		}
		return sendUnknown, s.stageErr(StageData, err)
	}
	c.Quit() // 受理された後の QUIT の失敗は気にしない
	return sendAccepted, nil
}

func (s *Sender) dial(ctx context.Context) (*gosmtp.Client, error) {
	host, _, _ := net.SplitHostPort(s.cfg.Server)
	tc := &tls.Config{ServerName: host, RootCAs: s.cfg.RootCAs, MinVersion: tls.VersionTLS12}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", s.cfg.Server)
	if err != nil {
		return nil, s.stageErr(StageConnect, err)
	}
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	switch s.cfg.Security {
	case SecurityTLS:
		t := tls.Client(conn, tc)
		if err := t.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, s.stageErr(StageTLS, err)
		}
		return gosmtp.NewClient(t), nil
	case SecurityStartTLS:
		c, err := gosmtp.NewClientStartTLS(conn, tc)
		if err != nil {
			conn.Close()
			return nil, s.stageErr(StageStartTLS, err)
		}
		// go-smtp は TLS の握手を次のコマンドまで延ばすので、ここで済ませて段階を分ける
		if err := c.Noop(); err != nil {
			c.Close()
			return nil, s.stageErr(StageStartTLS, err)
		}
		return c, nil
	}
	return gosmtp.NewClient(conn), nil
}

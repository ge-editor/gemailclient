package pop3

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/emersion/go-message"
	gomail "github.com/emersion/go-message/mail"
	"github.com/emersion/go-message/textproto"

	"github.com/ge-editor/gemailclient/mailcore/rawtext"
	"github.com/ge-editor/gemailclient/maildir"
	"github.com/ge-editor/gemailclient/rules"
)

// Fetcher は 1 つの POP3 アカウントからメールを取得して Maildir の INBOX に配送する。
//
// 重複も消失も起こさないための順序（1 通ごと）：
//
//  1. RETR の内容を tmp/<アカウントと UIDL から決まる名前> に書いて fsync
//  2. 配送先の名前（Base）を決め、対応表に「UIDL → Base、delivering」を書く（原子的）
//  3. tmp/ から new/<Base> へ rename し、new/ を fsync、UID を割り当てる
//  4. 対応表を「delivered」にする（原子的）
//
// DELE はすべての「delivered」より後、同じセッションの最後に行い、QUIT で確定させる。
// どこで止まっても、次の取得の始めに「delivering」の行を直す：new/ か cur/ に Base が
// あれば delivered に、tmp/ に残っていれば 3 からやり直し、どちらも無ければ行を消して
// 取り直す。UIDL がサーバーから消えた行は対応表から消す。
type Fetcher struct {
	acct   Account
	store  *maildir.Store
	logger *log.Logger
	// OnDeliver は 1 回の取得で 1 通以上配送したときに、配送したメールボックスの名前で呼ばれる
	// （Provider がそれらを Sync する）。
	OnDeliver func(mailboxes []string)
	// Rules は振り分けの規則を返す（取得のたびに呼ぶ。nil か規則なしなら INBOX に置く）。
	Rules func() *rules.Rules
	// RulesAccount は規則の account と比べる名前（空ならアカウントの ID）。
	RulesAccount string
	// Judge は規則が行き先を決めなかったメールの原文を調べ、行き先のメールボックス（"" なら INBOX のまま）、
	// 付けるキーワード、ログに出す文を返す（迷惑メールのフィルタ。nil なら使わない）。
	Judge func(raw io.Reader) (mailbox string, keywords []string, note string)
	// Now は時刻（テスト用）。
	Now func() time.Time

	mu sync.Mutex // 同じアカウントの取得は 1 つずつ

	rules   *rules.Rules    // この回の規則（Fetch の始めに Rules から取る）
	touched map[string]bool // この回に配送したメールボックス

	// テスト用：途中で止まった（クラッシュした）ことにする
	hookBeforeCommit func(uidl string) error
	hookAfterCommit  func(uidl string) error
	hookBeforeDele   func(uidl string)
}

// Result は 1 回の取得の結果。
type Result struct {
	Delivered int // 新しく配送した数
	Recovered int // 前回止まった配送を仕上げた数
	Deleted   int // サーバーで消した数（QUIT で確定したもの）
	OnServer  int // サーバーにあった数
}

// NewFetcher は store の INBOX に配送する Fetcher を作る。
func NewFetcher(acct Account, store *maildir.Store, logger *log.Logger) (*Fetcher, error) {
	if err := acct.Validate(); err != nil {
		return nil, err
	}
	if logger == nil {
		logger = log.New(os.Stderr, "pop3: ", log.LstdFlags)
	}
	return &Fetcher{acct: acct, store: store, logger: logger, Now: time.Now}, nil
}

// Account は設定を返す。
func (f *Fetcher) Account() Account { return f.acct }

// tmpName は UIDL ごとに決まる tmp/ のファイル名。
func (f *Fetcher) tmpName(uidl string) string {
	sum := sha256.Sum256([]byte(f.acct.ID + "\x00" + uidl))
	return "gemail-pop3." + hex.EncodeToString(sum[:12])
}

// lockState は対応表をプロセスをまたいで排他する（同じ Maildir に 2 つの Provider が
// 取りに行くのを防ぐ）。
func (f *Fetcher) lockState(path string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	lf, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lf.Close()
		return nil, fmt.Errorf("pop3 %s: another fetch is running: %w", f.acct.Label(), err)
	}
	return func() { lf.Close() }, nil
}

// checkRenamed は、ID の対応表がまだ無いのに、Name の対応表が同じサーバーの同じ利用者のものとしてあれば
// エラーにする。Name をファイル名にしていた頃の設定に、違う id を書き足したとき、全部を取り直して二重に
// しないため。
func (f *Fetcher) checkRenamed(path string) error {
	if f.acct.Name == f.acct.ID || !accountIDRe.MatchString(f.acct.Name) {
		return nil
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		return nil // 読めないときは loadState がエラーにする
	}
	old := statePath(f.store.Root, f.acct.Name)
	if _, err := os.Stat(old); err != nil {
		return nil
	}
	if _, err := loadState(old, f.acct.Server, f.acct.Username); err != nil {
		return nil // 別のアカウントのもの
	}
	return fmt.Errorf("pop3 %s: the fetch record is %s; set id = %q or rename it to %s (otherwise all mail on the server would be fetched again)",
		f.acct.Label(), old, f.acct.Name, filepath.Base(path))
}

// Fetch は 1 回取得する。
func (f *Fetcher) Fetch(ctx context.Context) (res Result, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	inbox, err := f.store.Mailbox(maildir.Inbox)
	if err != nil {
		return res, err
	}
	path := statePath(f.store.Root, f.acct.ID)
	unlock, err := f.lockState(path)
	if err != nil {
		return res, err
	}
	defer unlock()
	if err := f.checkRenamed(path); err != nil {
		return res, err
	}
	st, err := loadState(path, f.acct.Server, f.acct.Username)
	if err != nil {
		return res, err
	}
	f.touched = map[string]bool{}
	defer func() {
		if (res.Delivered > 0 || res.Recovered > 0) && f.OnDeliver != nil {
			var l []string
			for n := range f.touched {
				l = append(l, n)
			}
			sort.Strings(l)
			f.OnDeliver(l)
		}
	}()
	f.rules = nil
	if f.Rules != nil {
		f.rules = f.Rules()
	}

	// 前回の途中を直す
	if res.Recovered, err = f.recover(inbox, st); err != nil {
		return res, err
	}

	pass, err := f.acct.password()
	if err != nil {
		return res, err
	}
	tc, err := f.acct.tlsConfig()
	if err != nil {
		return res, err
	}
	c, err := Dial(ctx, f.acct.Server, f.acct.Security, tc)
	if err != nil {
		return res, err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	if f.acct.APOP {
		err = c.APOP(f.acct.Username, pass)
	} else {
		err = c.Login(f.acct.Username, pass)
	}
	if err != nil {
		return res, err
	}

	list, err := c.UIDL()
	var pe *Error
	if errors.As(err, &pe) {
		return f.fetchWithoutUIDL(ctx, c, inbox, res)
	}
	if err != nil {
		return res, err
	}
	res.OnServer = len(list)

	// サーバーから消えた UIDL の行を消す（delivering の行は recover で片付いている）
	onServer := make(map[string]bool, len(list))
	for _, e := range list {
		onServer[e.UID] = true
	}
	pruned := false
	for u := range st.Messages {
		if !onServer[u] {
			delete(st.Messages, u)
			pruned = true
		}
	}
	if pruned {
		if err := st.save(); err != nil {
			return res, err
		}
	}

	// 取得と配送
	for _, e := range list {
		if st.Messages[e.UID] != nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if err := f.deliverOne(c, inbox, st, e); err != nil {
			return res, err
		}
		res.Delivered++
	}

	// 削除（すべて delivered になってから）
	var dele []string
	now := f.Now()
	for _, e := range list {
		se := st.Messages[e.UID]
		if se == nil || se.State != entryDelivered || !f.shouldDelete(se, now) {
			continue
		}
		if f.hookBeforeDele != nil {
			f.hookBeforeDele(e.UID)
		}
		if err := c.Dele(e.Num); err != nil {
			f.logger.Printf("%s: DELE %d: %v", f.acct.Label(), e.Num, err)
			continue
		}
		dele = append(dele, e.UID)
	}
	if err := c.Quit(); err != nil {
		if len(dele) > 0 {
			// QUIT が失敗すると DELE は確定しない。次の取得で消し直す
			return res, fmt.Errorf("pop3 %s: QUIT: %w", f.acct.Label(), err)
		}
		return res, nil
	}
	res.Deleted = len(dele)
	return res, nil
}

func (f *Fetcher) shouldDelete(se *stateEntry, now time.Time) bool {
	switch f.acct.Delete {
	case DeleteImmediately:
		return true
	case DeleteAfterDays:
		return !now.Before(se.Fetched.Add(time.Duration(f.acct.DeleteAfterDays) * 24 * time.Hour))
	}
	return false
}

// deliverOne は 1 通を取得して配送し、対応表を delivered にする。
func (f *Fetcher) deliverOne(c *Client, inbox maildir.Mailbox, st *state, e UIDEntry) error {
	tmpName := f.tmpName(e.UID)
	pr, pw := io.Pipe()
	errc := make(chan error, 1)
	go func() {
		err := c.Retr(e.Num, pw)
		pw.CloseWithError(err)
		errc <- err
	}()
	t, werr := inbox.WriteTmp(pr, tmpName)
	pr.CloseWithError(werr)
	rerr := <-errc
	if rerr != nil || werr != nil {
		os.Remove(filepath.Join(inbox.Dir, "tmp", tmpName))
		if rerr != nil {
			return fmt.Errorf("pop3 %s: RETR %d: %w", f.acct.Label(), e.Num, rerr)
		}
		return werr
	}
	now := f.Now()
	base := maildir.NewBase(now, t.Size, t.VSize)
	r := f.route(t.Path)
	st.Messages[e.UID] = &stateEntry{Key: base, State: entryDelivering, Fetched: now, Mailbox: r.mailbox, Flags: r.flags, Keywords: r.keywords}
	if err := st.save(); err != nil {
		delete(st.Messages, e.UID)
		os.Remove(t.Path)
		return err
	}
	if f.hookBeforeCommit != nil {
		if err := f.hookBeforeCommit(e.UID); err != nil {
			return err
		}
	}
	dst, err := f.target(inbox, r.mailbox)
	if err != nil {
		return err
	}
	if _, err := dst.CommitTmp(t, base, r.flags); err != nil {
		return err
	}
	if f.hookAfterCommit != nil {
		if err := f.hookAfterCommit(e.UID); err != nil {
			return err
		}
	}
	if err := setKeywords(dst, base, r.flags, r.keywords); err != nil {
		return err
	}
	f.touched[dst.Name] = true
	if len(r.matched) > 0 {
		f.logger.Printf("%s: rules %v: %s", f.acct.Label(), r.matched, dst.Name)
	}
	st.Messages[e.UID].State = entryDelivered
	return st.save()
}

// routed は振り分けの結果：配送先（"" は INBOX）、フラグの文字（Maildir の情報部、"" なら new/）、
// キーワード、合った規則。
type routed struct {
	mailbox  string
	flags    string
	keywords []string
	matched  []string
}

// route は tmp/ に書いたメールに規則を当て、規則が行き先を決めなければ Judge に聞く。
func (f *Fetcher) route(path string) routed {
	r, decided := f.applyRules(path)
	if decided || f.Judge == nil {
		return r
	}
	fh, err := os.Open(path)
	if err != nil {
		return r
	}
	defer fh.Close()
	box, kws, note := f.Judge(fh)
	r.mailbox = box
	r.keywords = append(r.keywords, kws...)
	if note != "" {
		if box != "" {
			note += ": " + box
		}
		f.logger.Printf("%s: %s", f.acct.Label(), note)
	}
	return r
}

// applyRules は規則を当てる（本文は、body の条件の結果が要るときだけ読む）。読めなければ INBOX。規則が行き先を決めたら decided
// （move = "INBOX" も。判定させずに受信箱に置く規則を書ける）。
func (f *Fetcher) applyRules(path string) (_ routed, decided bool) {
	if f.rules.Len() == 0 {
		return routed{}, false
	}
	fh, err := os.Open(path)
	if err != nil {
		return routed{}, false
	}
	defer fh.Close()
	h, err := textproto.ReadHeader(bufio.NewReader(fh))
	if err != nil {
		f.logger.Printf("%s: rules: header not readable: %v", f.acct.Label(), err)
		return routed{}, false
	}
	acct := f.RulesAccount
	if acct == "" {
		acct = f.acct.ID
	}
	m := rules.FromHeader(acct, gomail.Header{Header: message.Header{Header: h}})
	var bodyErr error
	m.Body = func() []string {
		t, err := bodyTexts(path)
		bodyErr = err
		return t
	}
	a := f.rules.Apply(m)
	if bodyErr != nil { // 本文が分からないまま動かさない
		f.logger.Printf("%s: rules: body not readable: %v", f.acct.Label(), bodyErr)
		return routed{}, false
	}
	r := routed{keywords: a.Keywords, matched: a.Matched}
	if a.Move != "" {
		r.mailbox = strings.ReplaceAll(a.Move, "/", string(maildir.Separator))
		if maildir.IsInbox(r.mailbox) {
			r.mailbox = ""
		}
	}
	var letters []byte
	if a.Flagged != nil && *a.Flagged {
		letters = append(letters, 'F')
	}
	if a.Seen != nil && *a.Seen {
		letters = append(letters, 'S')
	}
	r.flags = string(letters) // F < S（情報部は ASCII 順）
	return r, a.Move != ""
}

func bodyTexts(path string) ([]string, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	return rawtext.Texts(fh)
}

// target は配送先のメールボックス。無ければ作って購読する。作れなければ INBOX に置く（ログに出す）。
func (f *Fetcher) target(inbox maildir.Mailbox, name string) (maildir.Mailbox, error) {
	if name == "" {
		return inbox, nil
	}
	m, err := f.store.Mailbox(name)
	if err == nil {
		return m, nil
	}
	if !errors.Is(err, maildir.ErrNotFound) {
		f.logger.Printf("%s: rules: %q: %v; delivering to INBOX", f.acct.Label(), name, err)
		return inbox, nil
	}
	if m, err = f.store.Create(name); err != nil {
		f.logger.Printf("%s: rules: cannot create %q: %v; delivering to INBOX", f.acct.Label(), name, err)
		return inbox, nil
	}
	if err := maildir.SetSubscribed(f.store.Root, name, true); err != nil {
		f.logger.Printf("%s: rules: subscribe %q: %v", f.acct.Label(), name, err)
	}
	f.logger.Printf("%s: rules: created %q", f.acct.Label(), name)
	return m, nil
}

// setKeywords は規則のキーワードを付ける（何度呼んでも同じ）。
func setKeywords(m maildir.Mailbox, base, flags string, kws []string) error {
	if len(kws) == 0 {
		return nil
	}
	_, err := m.SetFlags(base, flags, kws)
	return err
}

// recover は前回止まった delivering の行を片付ける。仕上げた数を返す。
func (f *Fetcher) recover(inbox maildir.Mailbox, st *state) (int, error) {
	n := 0
	changed := false
	for uidl, se := range st.Messages {
		if se.State != entryDelivering {
			continue
		}
		changed = true
		dst, err := f.target(inbox, se.Mailbox)
		if err != nil {
			return n, err
		}
		if x, err := dst.Find(se.Key); err == nil {
			// 置いた後で止まった。キーワードを付ける前だったかもしれない
			if err := setKeywords(dst, se.Key, x.Name.Flags(), se.Keywords); err != nil {
				return n, err
			}
			se.State = entryDelivered
			f.touched[dst.Name] = true
			continue
		}
		tmp := filepath.Join(inbox.Dir, "tmp", f.tmpName(uidl))
		if _, err := os.Stat(tmp); err == nil {
			if _, err := dst.CommitTmp(maildir.TmpMessage{Path: tmp}, se.Key, se.Flags); err != nil {
				return n, err
			}
			if err := setKeywords(dst, se.Key, se.Flags, se.Keywords); err != nil {
				return n, err
			}
			se.State = entryDelivered
			f.touched[dst.Name] = true
			n++
			continue
		}
		// どこにも無い：配送していないので取り直す
		delete(st.Messages, uidl)
	}
	if changed {
		if err := st.save(); err != nil {
			return n, err
		}
	}
	if n > 0 {
		f.logger.Printf("%s: recovered %d interrupted deliveries", f.acct.Label(), n)
	}
	return n, nil
}

// fetchWithoutUIDL は UIDL の無いサーバー用。重複を防ぐ手がかりが無いので、
// delete = immediately のときだけ、全部取って配送し、配送できたものを DELE する。
// QUIT の前に切れると、次回同じメールをもう一度取る（重複はありうるが消失はしない）。
func (f *Fetcher) fetchWithoutUIDL(ctx context.Context, c *Client, inbox maildir.Mailbox, res Result) (Result, error) {
	if f.acct.Delete != DeleteImmediately {
		c.Quit()
		return res, fmt.Errorf("pop3 %s: server does not support UIDL; set delete = \"immediately\" to fetch from it", f.acct.Label())
	}
	nums, err := c.List()
	if err != nil {
		return res, err
	}
	res.OnServer = len(nums)
	var dele []int
	for _, n := range nums {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		pr, pw := io.Pipe()
		errc := make(chan error, 1)
		go func() { err := c.Retr(n, pw); pw.CloseWithError(err); errc <- err }()
		t, werr := inbox.WriteTmp(pr, "")
		pr.CloseWithError(werr)
		if rerr := <-errc; rerr != nil || werr != nil {
			if werr == nil {
				os.Remove(t.Path)
				werr = rerr
			}
			return res, werr
		}
		r := f.route(t.Path)
		dst, err := f.target(inbox, r.mailbox)
		if err != nil {
			return res, err
		}
		base := maildir.NewBase(f.Now(), t.Size, t.VSize)
		if _, err := dst.CommitTmp(t, base, r.flags); err != nil {
			return res, err
		}
		if err := setKeywords(dst, base, r.flags, r.keywords); err != nil {
			return res, err
		}
		f.touched[dst.Name] = true
		res.Delivered++
		dele = append(dele, n)
	}
	for _, n := range dele {
		if err := c.Dele(n); err != nil {
			return res, err
		}
	}
	if err := c.Quit(); err != nil {
		return res, err
	}
	res.Deleted = len(dele)
	return res, nil
}

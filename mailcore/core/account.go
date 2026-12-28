package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ge-editor/gemailclient/mailcore"
)

// account は 1 アカウントの状態。mu で守る。
type account struct {
	c   *Core
	cfg AccountConfig
	b   mailcore.Backend

	mu      sync.Mutex
	state   mailcore.AccountState
	lastErr error
	retryAt time.Time // 自動で再接続する予定の時刻（再試行を待っていないときはゼロ）
	listed  bool      // 一度でも LIST が成功した
	boxes   []mailcore.BackendMailbox
	byID    map[mailcore.MailboxID]*mailcore.BackendMailbox
	byName  map[mailcore.MailboxName]mailcore.MailboxID
	uv      map[mailcore.MailboxID]uint32
	view    map[mailcore.MailboxID]uint64
	table   map[mailcore.MailboxName]string // OBJECTID の無いメールボックスの ID（名前 → 値）
	delim   rune
	// LIST は同時にいくつも走るので、始めた順の番号を付け、古い結果で新しい一覧を上書きしない。
	listSeq     uint64 // 最後に始めた LIST の番号
	listApplied uint64 // boxes などに入っている結果の番号
	listStale   uint64 // この番号までの LIST は、メールボックスを作る・消すなどの前に始めたもの
	lost        bool   // 見張りが切れた（次に見張りが始まったら EventResync を出す）

	retry chan struct{}

	statusMu sync.Mutex // 件数を調べて知らせる間（publishStatus）
}

func newAccount(c *Core, cfg AccountConfig) (*account, error) {
	a := &account{c: c, cfg: cfg, b: cfg.Backend, byID: map[mailcore.MailboxID]*mailcore.BackendMailbox{},
		byName: map[mailcore.MailboxName]mailcore.MailboxID{}, uv: map[mailcore.MailboxID]uint32{},
		view: map[mailcore.MailboxID]uint64{}, table: map[mailcore.MailboxName]string{}, delim: '/',
		retry: make(chan struct{}, 1)}
	if err := a.loadTable(); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *account) info() mailcore.Account {
	a.mu.Lock()
	defer a.mu.Unlock()
	return mailcore.Account{ID: a.cfg.ID, DisplayName: a.cfg.DisplayName, Address: a.cfg.Address, State: a.state, LastError: a.lastErr, RetryAt: a.retryAt}
}

func (a *account) setState(st mailcore.AccountState, err error) {
	a.setStatus(st, err, time.Time{})
}

// setStatus は接続状態・理由・再接続の予定を変え、どれかが変わったら知らせる。
// 状態か理由が変わったときはログにも書く（エラーの文にパスワードは含まれない）。
func (a *account) setStatus(st mailcore.AccountState, err error, retryAt time.Time) {
	a.mu.Lock()
	prev, prevErr := a.state, errText(a.lastErr)
	changed := prev != st || prevErr != errText(err) || !a.retryAt.Equal(retryAt)
	a.state, a.lastErr, a.retryAt = st, err, retryAt
	a.mu.Unlock()
	if prev != st || prevErr != errText(err) {
		a.logStatus(prev, st, err, retryAt)
	}
	if changed {
		a.c.publish(mailcore.Event{Kind: mailcore.EventAccountState, Account: a.cfg.ID})
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (a *account) logStatus(prev, st mailcore.AccountState, err error, retryAt time.Time) {
	id := a.cfg.ID
	switch st {
	case mailcore.AccountOnline:
		if prev != mailcore.AccountOnline {
			a.c.logger.Printf("%s: connected", id)
		}
	case mailcore.AccountError:
		a.c.logger.Printf("%s: authentication failed (not retrying automatically): %v", id, err)
	case mailcore.AccountOffline:
		if err == nil {
			return
		}
		if retryAt.IsZero() {
			a.c.logger.Printf("%s: offline: %v", id, err)
		} else {
			a.c.logger.Printf("%s: offline: %v (retrying in %s)", id, err, time.Until(retryAt).Round(time.Second))
		}
	}
}

// waitingRetry は、接続できずに自動の再接続を待っているところなら、その理由を返す。
func (a *account) waitingRetry() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state == mailcore.AccountOffline && a.lastErr != nil && !a.retryAt.IsZero() {
		return a.lastErr
	}
	return nil
}

// noteErr は Backend の呼び出しの結果から接続状態を直す。
func (a *account) noteErr(err error) {
	switch mailcore.KindOf(err) {
	case mailcore.KindAuth:
		a.setState(mailcore.AccountError, err)
	case mailcore.KindUnavailable:
		a.mu.Lock()
		prev, retryAt := a.state, a.retryAt
		a.mu.Unlock()
		if prev == mailcore.AccountOffline {
			// 既に再接続を待っている：予定は変えず、見張りも急かさない（急かすと待たずに
			// 接続し直すことを繰り返す）
			a.setStatus(mailcore.AccountOffline, err, retryAt)
			return
		}
		// 使えていた接続が切れた：見張りにすぐ張り直させる
		a.setState(mailcore.AccountOffline, err)
		select {
		case a.retry <- struct{}{}:
		default:
		}
	default:
		if err == nil {
			a.mu.Lock()
			st := a.state
			a.mu.Unlock()
			if st != mailcore.AccountOnline {
				a.setState(mailcore.AccountOnline, nil)
			}
		}
	}
}

// ---- メールボックスの ID ----
//
// MailboxID は "<account>:x<MAILBOXID>"（サーバーの OBJECTID）か "<account>:t<値>"
// （対応表で割り当てた値）。

func (a *account) mailboxID(m mailcore.BackendMailbox) (mailcore.MailboxID, bool) {
	if m.ObjectID != "" {
		return mailcore.MailboxID(string(a.cfg.ID) + ":x" + m.ObjectID), false
	}
	v, ok := a.table[m.Name]
	if !ok {
		var b [8]byte
		rand.Read(b[:])
		v = hex.EncodeToString(b[:])
		a.table[m.Name] = v
	}
	return mailcore.MailboxID(string(a.cfg.ID) + ":t" + v), !ok
}

type tableFile struct {
	Version   int                             `json:"version"`
	Mailboxes map[mailcore.MailboxName]string `json:"mailboxes"`
}

func (a *account) tablePath() string {
	if a.c.opt.StateDir == "" {
		return ""
	}
	return filepath.Join(a.c.opt.StateDir, string(a.cfg.ID), "mailboxes.json")
}

func (a *account) loadTable() error {
	p := a.tablePath()
	if p == "" {
		return nil
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var f tableFile
	if err := json.Unmarshal(b, &f); err != nil {
		return fmt.Errorf("core: %s: %w", p, err)
	}
	if f.Mailboxes != nil {
		a.table = f.Mailboxes
	}
	return nil
}

// saveTableLocked は対応表を原子的に書く。
func (a *account) saveTableLocked() error {
	p := a.tablePath()
	if p == "" {
		return nil
	}
	b, err := json.MarshalIndent(tableFile{Version: 1, Mailboxes: a.table}, "", "\t")
	if err != nil {
		return err
	}
	return writeFileAtomic(p, b)
}

func writeFileAtomic(path string, b []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// refresh は LIST を取り直して ID の対応を作り直す。戻ったとき、呼んだ後に始めた LIST の結果が入っている。
func (a *account) refresh(ctx context.Context) error {
	for {
		a.mu.Lock()
		a.listSeq++
		seq := a.listSeq
		a.mu.Unlock()
		l, err := a.b.ListMailboxes(ctx, false)
		a.noteErr(err)
		if err != nil {
			return err
		}
		if a.applyList(seq, l) {
			return nil
		}
	}
}

// outdateLists は、もう始めている LIST の結果を使わないようにする（メールボックスを作る・消す・
// 改名する・購読を変えるのに成功した後に呼ぶ）。
func (a *account) outdateLists() {
	a.mu.Lock()
	a.listStale = a.listSeq
	a.mu.Unlock()
}

// applyList は seq 番目に始めた LIST の結果を入れる。後から始めた LIST の結果がもう入っていれば
// 何もしない（そちらの方が新しい）。変更の前に始めたもので取り直しが要るなら false。
func (a *account) applyList(seq uint64, l []mailcore.BackendMailbox) bool {
	delim := a.b.Delimiter()
	a.mu.Lock()
	defer a.mu.Unlock()
	if seq < a.listApplied {
		return true
	}
	if seq <= a.listStale {
		return false
	}
	a.listApplied = seq
	a.delim = delim
	changed := false
	byID := map[mailcore.MailboxID]*mailcore.BackendMailbox{}
	byName := map[mailcore.MailboxName]mailcore.MailboxID{}
	present := map[mailcore.MailboxName]bool{}
	for i := range l {
		m := &l[i]
		id, added := a.mailboxID(*m)
		changed = changed || added
		byID[id] = m
		byName[m.Name] = id
		present[m.Name] = true
	}
	// ge の外で消えた（改名された）ものの対応は捨てる
	for n := range a.table {
		if !present[n] {
			delete(a.table, n)
			changed = true
		}
	}
	for id := range a.uv {
		if byID[id] == nil {
			delete(a.uv, id)
		}
	}
	a.boxes, a.byID, a.byName, a.listed = l, byID, byName, true
	if changed {
		if err := a.saveTableLocked(); err != nil {
			a.c.logger.Printf("%s: saving mailbox table: %v", a.cfg.ID, err)
		}
	}
	return true
}

// resolve は MailboxID の名前を返す。知らなければ LIST を取り直す。
func (a *account) resolve(ctx context.Context, id mailcore.MailboxID) (mailcore.MailboxName, *mailcore.BackendMailbox, error) {
	a.mu.Lock()
	m := a.byID[id]
	listed := a.listed
	a.mu.Unlock()
	if m == nil {
		if err := a.refresh(ctx); err != nil {
			if listed {
				return "", nil, err
			}
			return "", nil, err
		}
		a.mu.Lock()
		m = a.byID[id]
		a.mu.Unlock()
	}
	if m == nil {
		return "", nil, &mailcore.Error{Kind: mailcore.KindNotFound, Mailbox: id, Err: fmt.Errorf("no mailbox %s", id)}
	}
	mm := *m
	return mm.Name, &mm, nil
}

func (a *account) idOf(name mailcore.MailboxName) (mailcore.MailboxID, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	id, ok := a.byName[name]
	return id, ok
}

// checkUV は UIDVALIDITY を記録し、変わっていたら MailboxInvalidated を出して true を返す。
func (a *account) checkUV(id mailcore.MailboxID, uv uint32) bool {
	if uv == 0 {
		return false
	}
	a.mu.Lock()
	old, ok := a.uv[id]
	a.uv[id] = uv
	if ok && old != uv {
		a.view[id]++
	}
	a.mu.Unlock()
	if ok && old != uv {
		a.c.publish(mailcore.Event{Kind: mailcore.EventMailboxInvalidated, Account: a.cfg.ID, Mailbox: id})
		return true
	}
	return false
}

// gone は UIDVALIDITY が変わったときに LIST を取り直し、ID のメールボックスが無くなって
// いれば（OBJECTID が変わった＝別のメールボックス）true を返す。
func (a *account) gone(ctx context.Context, id mailcore.MailboxID) bool {
	if a.refresh(ctx) != nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.byID[id] == nil
}

func (a *account) knownUV(id mailcore.MailboxID) uint32 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.uv[id]
}

func (a *account) bumpView(id mailcore.MailboxID) uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.view[id]++
	return a.view[id]
}

func (a *account) currentView(id mailcore.MailboxID) uint64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.view[id]
}

func (a *account) path(name mailcore.MailboxName) []string {
	a.mu.Lock()
	d := a.delim
	a.mu.Unlock()
	if d == 0 {
		return []string{string(name)}
	}
	return strings.Split(string(name), string(d))
}

// ---- 見張り ----

// watchLoop は接続と Watch を繰り返す。失敗したら指数バックオフで待つ（Connect が
// 呼ばれたらすぐやり直す）。認証の失敗では自動でやり直さない。
func (a *account) watchLoop(ctx context.Context) {
	backoff := a.c.opt.MinBackoff
	for ctx.Err() == nil {
		a.mu.Lock()
		st, failed := a.state, a.lastErr != nil
		a.mu.Unlock()
		if st != mailcore.AccountOnline && !failed {
			// 最初の接続だけ「接続中」にする。再試行の間は「オフライン」（理由と次の予定）を保ち、
			// 表示が接続中とオフラインの間で入れ替わり続けないようにする
			a.setState(mailcore.AccountConnecting, nil)
		}
		err := a.b.Connect(ctx)
		if err == nil || mailcore.KindOf(err) == mailcore.KindAuth {
			a.noteErr(err)
		}
		started := time.Now()
		if err == nil {
			if rerr := a.refresh(ctx); rerr != nil {
				a.c.logger.Printf("%s: %v", a.cfg.ID, rerr)
			}
			err = a.watch(ctx)
		}
		if ctx.Err() != nil {
			return
		}
		a.mu.Lock()
		a.lost = true
		a.mu.Unlock()
		if time.Since(started) > time.Minute {
			backoff = a.c.opt.MinBackoff // しばらく動いていたら最初から
		}
		var wait <-chan time.Time
		if mailcore.KindOf(err) == mailcore.KindAuth {
			a.setState(mailcore.AccountError, err)
		} else {
			if err == nil {
				err = errors.New("connection closed")
			}
			a.setStatus(mailcore.AccountOffline, err, time.Now().Add(backoff))
			wait = time.After(backoff)
			backoff *= 2
			if backoff > a.c.opt.MaxBackoff {
				backoff = a.c.opt.MaxBackoff
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-a.retry:
		case <-wait:
		}
	}
}

// watch は Backend.Watch を 1 回動かし、更新をイベントにする。
func (a *account) watch(ctx context.Context) error {
	names := a.cfg.Watch
	if len(names) == 0 {
		names = []mailcore.MailboxName{"INBOX"}
	}
	ch := make(chan mailcore.BackendUpdate, 64)
	done := make(chan error, 1)
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { done <- a.b.Watch(wctx, names, ch) }()
	first := true
	for {
		select {
		case u := <-ch:
			if first {
				first = false
				// 張り直した見張りが始まった：切れている間の変更は通知されていないので取り直させる
				a.mu.Lock()
				lost := a.lost
				a.lost = false
				a.mu.Unlock()
				if lost {
					a.c.publish(mailcore.Event{Kind: mailcore.EventResync, Account: a.cfg.ID})
				}
			}
			a.apply(ctx, u)
		case err := <-done:
			for {
				select {
				case u := <-ch:
					a.apply(ctx, u)
				default:
					return err
				}
			}
		}
	}
}

// apply は Backend の更新を Core のイベントにする。
func (a *account) apply(ctx context.Context, u mailcore.BackendUpdate) {
	acct := a.cfg.ID
	if u.Lost {
		a.mu.Lock()
		a.lost = true
		a.mu.Unlock()
		a.c.publish(mailcore.Event{Kind: mailcore.EventResync, Account: acct})
		return
	}
	if u.MailboxesChanged {
		if err := a.refresh(ctx); err == nil {
			a.c.publish(mailcore.Event{Kind: mailcore.EventMailboxesChanged, Account: acct})
		}
	}
	id, ok := a.idOf(u.Mailbox)
	if !ok {
		if a.refresh(ctx) != nil {
			return
		}
		if id, ok = a.idOf(u.Mailbox); !ok {
			return
		}
	}
	if a.checkUV(id, u.UIDValidity) {
		return // ID はすべて無効になった
	}
	uv := u.UIDValidity
	if uv == 0 {
		uv = a.knownUV(id)
	}
	ids := func(l []mailcore.UID) []mailcore.MessageID {
		out := make([]mailcore.MessageID, len(l))
		for i, x := range l {
			out[i] = messageID(id, uv, x)
		}
		return out
	}
	if len(u.Added) > 0 {
		a.c.publish(mailcore.Event{Kind: mailcore.EventMessagesAdded, Account: acct, Mailbox: id, Messages: ids(u.Added), View: a.bumpView(id)})
	}
	if len(u.Removed) > 0 {
		a.c.publish(mailcore.Event{Kind: mailcore.EventMessagesRemoved, Account: acct, Mailbox: id, Messages: ids(u.Removed), View: a.bumpView(id)})
	}
	if len(u.FlagsChanged) > 0 {
		a.c.publish(mailcore.Event{Kind: mailcore.EventFlagsChanged, Account: acct, Mailbox: id, Messages: ids(u.FlagsChanged), View: a.bumpView(id)})
	}
	if u.Status != nil {
		a.c.publish(mailcore.Event{Kind: mailcore.EventMailboxStatus, Account: acct, Mailbox: id, Status: toStatus(*u.Status)})
	} else if len(u.Added)+len(u.Removed)+len(u.FlagsChanged) > 0 {
		a.c.publishStatus(a, id, u.Mailbox)
	}
}

func toStatus(s mailcore.BackendStatus) *mailcore.MailboxStatus {
	return &mailcore.MailboxStatus{Messages: s.Messages, Unseen: s.Unseen, Recent: s.Recent}
}

// listedBox は LIST の結果 1 つとその ID。
type listedBox struct {
	mailcore.BackendMailbox
	id mailcore.MailboxID
}

// sortedBoxes は LIST の結果を INBOX、その他（名前順）の順に返す。
func (a *account) sortedBoxes() []listedBox {
	a.mu.Lock()
	l := make([]listedBox, len(a.boxes))
	for i, m := range a.boxes {
		l[i] = listedBox{m, a.byName[m.Name]}
	}
	a.mu.Unlock()
	sort.SliceStable(l, func(i, j int) bool {
		if (l[i].Name == "INBOX") != (l[j].Name == "INBOX") {
			return l[i].Name == "INBOX"
		}
		return l[i].Name < l[j].Name
	})
	return l
}

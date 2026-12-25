package imapclient

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/ge-editor/gemailclient/mailcore"
)

// Watch は専用の接続で names を見張り、変更を ch に流す。
//
//   - names[0]（空なら INBOX）を SELECT し、IDLE（サーバーに無ければ PollInterval ごとの NOOP）で
//     EXISTS / EXPUNGE / FETCH を受け、UID の増減・フラグの変化に直す。
//     接続で受けた順に UID の表（シーケンス番号 → UID）を直すので、EXPUNGE の番号ずれは起きない。
//   - 残りの names は PollInterval ごとに STATUS を取り、変わっていれば Status 付きで流す。
//     同時に LIST の結果を比べ、メールボックスの増減があれば MailboxesChanged を流す。
//   - 見張りを始めたら、names[0] の Status を 1 度流す。
//   - ctx が取り消されたら nil を返す。接続が切れたら Lost を流して KindUnavailable を返す
//     （張り直しと指数バックオフは呼び出し側＝Core が行う）。
func (b *Backend) Watch(ctx context.Context, names []mailcore.MailboxName, ch chan<- mailcore.BackendUpdate) error {
	if len(names) == 0 {
		names = []mailcore.MailboxName{"INBOX"}
	}
	w := &watcher{kick: make(chan struct{}, 1)}
	h := &imapclient.UnilateralDataHandler{
		Expunge: w.onExpunge,
		Mailbox: w.onMailbox,
		Fetch:   w.onFetch,
	}
	c, err := b.dial(ctx, h)
	if err != nil {
		return err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	caps := b.capsOf(c)
	_, idle := caps[imap.CapIdle]

	lost := func(err error) error {
		if ctx.Err() != nil {
			return nil
		}
		select {
		case ch <- mailcore.BackendUpdate{Mailbox: names[0], Lost: true}:
		case <-ctx.Done():
			return nil
		}
		return wrapErr("Watch", err)
	}

	main := names[0]
	sel, err := c.Select(string(main), &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return wrapErr("Watch", err)
	}
	uv := sel.UIDValidity
	var initial []imap.UID
	unseen := 0
	if sel.NumMessages > 0 {
		sd, err := c.UIDSearch(&imap.SearchCriteria{}, nil).Wait()
		if err != nil {
			return lost(err)
		}
		initial = sd.AllUIDs()
		sort.Slice(initial, func(i, j int) bool { return initial[i] < initial[j] })
		// 最初に流す Status の未読数（SELECT の応答には件数しか無い）
		su, err := c.UIDSearch(&imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagSeen}}, nil).Wait()
		if err != nil {
			return lost(err)
		}
		unseen = len(su.AllUIDs())
	}
	w.mu.Lock()
	w.uids = initial
	w.exists = uint32(len(initial))
	w.ready = true
	w.mu.Unlock()

	others := names[1:]
	last := map[mailcore.MailboxName]mailcore.BackendStatus{}
	var lastList map[string]bool
	poll := func() error {
		for _, n := range others {
			st, err := b.status(c, n)
			if err != nil {
				var ie *imap.Error
				if errors.As(err, &ie) {
					continue // 消えたメールボックスなど
				}
				return err
			}
			if old, ok := last[n]; ok && old != st {
				s := st
				if !send(ctx, ch, mailcore.BackendUpdate{Mailbox: n, UIDValidity: st.UIDValidity, Status: &s}) {
					return nil
				}
			}
			last[n] = st
		}
		l, err := c.List("", "*", nil).Collect()
		if err != nil {
			return err
		}
		cur := map[string]bool{}
		for _, d := range l {
			cur[d.Mailbox] = true
		}
		if lastList != nil && !sameSet(lastList, cur) {
			if !send(ctx, ch, mailcore.BackendUpdate{Mailbox: main, UIDValidity: uv, MailboxesChanged: true}) {
				return nil
			}
		}
		lastList = cur
		return nil
	}
	if err := poll(); err != nil {
		return lost(err)
	}
	// 見張りを始めたことを知らせる（張り直しのときは、Core がこれを見て取り直しを促す）
	ready := mailcore.BackendStatus{UIDValidity: uv, UIDNext: mailcore.UID(sel.UIDNext), Messages: len(initial), Unseen: unseen}
	if !send(ctx, ch, mailcore.BackendUpdate{Mailbox: main, UIDValidity: uv, Status: &ready}) {
		return nil
	}
	if b.watchReady != nil {
		b.watchReady()
	}

	pollT := time.NewTicker(b.cfg.PollInterval)
	defer pollT.Stop()
	for {
		// たまった変更を流す
		if err := w.flush(ctx, c, main, uv, ch); err != nil {
			return lost(err)
		}
		if ctx.Err() != nil {
			return nil
		}
		var pollNow bool
		if idle {
			cmd, err := c.Idle()
			if err != nil {
				return lost(err)
			}
			restart := time.NewTimer(b.cfg.IdleRestart)
			select {
			case <-w.kick:
			case <-pollT.C:
				pollNow = true
			case <-restart.C:
			case <-ctx.Done():
			case <-c.Closed():
			}
			restart.Stop()
			cerr := cmd.Close()
			if werr := cmd.Wait(); cerr == nil {
				cerr = werr
			}
			if ctx.Err() != nil {
				return nil
			}
			if cerr != nil {
				return lost(cerr)
			}
		} else {
			select {
			case <-w.kick:
				continue
			case <-pollT.C:
				pollNow = true
			case <-ctx.Done():
				return nil
			case <-c.Closed():
				return lost(errors.New("connection closed"))
			}
			if err := c.Noop().Wait(); err != nil {
				return lost(err)
			}
		}
		if pollNow {
			if err := poll(); err != nil {
				return lost(err)
			}
		}
	}
}

func send(ctx context.Context, ch chan<- mailcore.BackendUpdate, u mailcore.BackendUpdate) bool {
	select {
	case ch <- u:
		return true
	case <-ctx.Done():
		return false
	}
}

func sameSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

// watcher は選択中のメールボックスのシーケンス番号 → UID の表と、まだ流していない変更。
// on* は imapclient の読み取りゴルーチンから呼ばれる（コマンドは出せない）。
type watcher struct {
	mu      sync.Mutex
	ready   bool
	uids    []imap.UID // シーケンス番号 - 1 → UID（分かっている分）
	exists  uint32     // サーバーの件数
	removed []mailcore.UID
	flagged map[mailcore.UID]bool
	kick    chan struct{}
}

func (w *watcher) wake() {
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

func (w *watcher) onExpunge(seq uint32) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.ready || seq == 0 {
		return
	}
	if int(seq) <= len(w.uids) {
		u := w.uids[seq-1]
		w.uids = append(w.uids[:seq-1], w.uids[seq:]...)
		w.removed = append(w.removed, mailcore.UID(u))
		if w.flagged != nil {
			delete(w.flagged, mailcore.UID(u))
		}
	}
	if w.exists > 0 {
		w.exists--
	}
	w.wake()
}

func (w *watcher) onMailbox(d *imapclient.UnilateralDataMailbox) {
	if d.NumMessages == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.ready {
		return
	}
	w.exists = *d.NumMessages
	w.wake()
}

func (w *watcher) onFetch(m *imapclient.FetchMessageData) {
	// フラグが変わったかは FLAGS の項目があるかで見る。Collect した Flags は「FLAGS ()」（フラグが
	// 全部外れた：未読に戻したなど）でも nil になり、無いのと区別できない
	hasFlags := false
	for {
		item := m.Next()
		if item == nil {
			break
		}
		if _, ok := item.(imapclient.FetchItemDataFlags); ok {
			hasFlags = true
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.ready || !hasFlags {
		return
	}
	seq := m.SeqNum
	if seq == 0 || int(seq) > len(w.uids) {
		return // 新しいメール（flush で取る）
	}
	if w.flagged == nil {
		w.flagged = map[mailcore.UID]bool{}
	}
	w.flagged[mailcore.UID(w.uids[seq-1])] = true
	w.wake()
}

// flush は新しいメールの UID を取り、たまった変更を 1 つの BackendUpdate にして流す。
func (w *watcher) flush(ctx context.Context, c *imapclient.Client, name mailcore.MailboxName, uv uint32, ch chan<- mailcore.BackendUpdate) error {
	w.mu.Lock()
	known, exists := uint32(len(w.uids)), w.exists
	w.mu.Unlock()
	var added []mailcore.UID
	if exists > known {
		var seqs imap.SeqSet
		seqs.AddRange(known+1, exists)
		msgs, err := c.Fetch(seqs, &imap.FetchOptions{UID: true}).Collect()
		if err != nil {
			return err
		}
		sort.Slice(msgs, func(i, j int) bool { return msgs[i].SeqNum < msgs[j].SeqNum })
		w.mu.Lock()
		for _, m := range msgs {
			// 取っている間に EXPUNGE があれば番号がずれるので、表の末尾に続くものだけ足す
			if m.SeqNum == uint32(len(w.uids))+1 {
				w.uids = append(w.uids, m.UID)
				added = append(added, mailcore.UID(m.UID))
			}
		}
		if uint32(len(w.uids)) < w.exists {
			w.wake() // 残りは次の回
		}
		w.mu.Unlock()
	}
	w.mu.Lock()
	u := mailcore.BackendUpdate{Mailbox: name, UIDValidity: uv, Added: added, Removed: w.removed}
	for uid := range w.flagged {
		u.FlagsChanged = append(u.FlagsChanged, uid)
	}
	sort.Slice(u.FlagsChanged, func(i, j int) bool { return u.FlagsChanged[i] < u.FlagsChanged[j] })
	w.removed, w.flagged = nil, nil
	w.mu.Unlock()
	if len(u.Added)+len(u.Removed)+len(u.FlagsChanged) == 0 {
		return nil
	}
	send(ctx, ch, u)
	return nil
}

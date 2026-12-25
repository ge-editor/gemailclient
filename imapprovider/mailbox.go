package imapprovider

import (
	"path/filepath"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	"github.com/ge-editor/gemailclient/maildir"
)

// mailbox は Provider が開いている 1 つのメールボックス。同じメールボックスを選んだ
// 全接続で共有し、mu で操作を直列にする。他の接続への通知は tracker を通す。
//
// ロックの順序：user.mu → mailbox.mu。mailbox.mu を持ったまま user.mu や別の
// mailbox.mu を取らない。
type mailbox struct {
	user    *user
	tracker *imapserver.MailboxTracker

	mu          sync.Mutex
	md          maildir.Mailbox
	guid        string
	uidValidity uint32
	uidNext     imap.UID
	msgs        []*message // UID の昇順。添字 + 1 がサーバー側の通し番号
	views       int        // SELECT している接続の数
	lastSync    time.Time
	deleted     bool
	cache       *boxCache  // 一覧の情報のキャッシュ
	stamp       *syncStamp // 前の Sync の印（変化が無ければ Sync を飛ばす）
	skipped     int        // Sync を飛ばした回数（テスト用）
	pruned      bool       // 起動してから 1 回、消えたメールの分をキャッシュから消した
}

func newMailbox(u *user, md maildir.Mailbox) (*mailbox, error) {
	guid, err := u.store.GUID(md.Name)
	if err != nil {
		return nil, err
	}
	uv, err := u.store.UIDValidity(md.Name)
	if err != nil {
		return nil, err
	}
	mb := &mailbox{user: u, md: md, guid: guid, uidValidity: uv, tracker: imapserver.NewMailboxTracker(0),
		cache: u.openCache(md.Name, uv)}
	if err := mb.refresh(); err != nil {
		return nil, err
	}
	return mb, nil
}

func (mb *mailbox) refresh() error {
	mb.mu.Lock()
	defer mb.mu.Unlock()
	return mb.refreshLocked()
}

// refreshLocked は Maildir を Sync し、キャッシュとの差分を tracker に流す。
// 外部配送（new/ に入ったメール）や、ほかのプロセスが変えたフラグもここで拾う。
func (mb *mailbox) refreshLocked() error {
	if mb.deleted {
		return nil
	}
	pre := takeStamp(mb.md.Dir)
	if mb.stamp.unchanged(pre) {
		mb.skipped++
		mb.lastSync = time.Now()
		return nil
	}
	mb.stamp = nil
	list, err := mb.md.Sync()
	if err != nil {
		return err
	}
	kw, err := maildir.ReadKeywords(mb.md.Dir)
	if err != nil {
		return err
	}
	cur := make(map[imap.UID]maildir.Message, len(list))
	for _, x := range list {
		cur[imap.UID(x.UID)] = x
	}
	// 消えたもの（後ろから。通し番号がずれないように）
	for i := len(mb.msgs) - 1; i >= 0; i-- {
		if _, ok := cur[mb.msgs[i].uid]; !ok {
			mb.cache.forget(mb.msgs[i].name.Base)
			mb.removeLocked(i)
		}
	}
	// 変わったもの
	known := make(map[imap.UID]bool, len(mb.msgs))
	for i, m := range mb.msgs {
		x := cur[m.uid]
		known[m.uid] = true
		m.name, m.path = x.Name, x.Path
		if f := imapFlags(x.Name, kw); !equalFlags(f, m.flags) {
			m.flags = f
			mb.tracker.QueueMessageFlags(uint32(i+1), m.uid, f, nil)
		}
	}
	// 増えたもの（UID は増える一方なので末尾に足せばよい）
	for _, x := range list {
		uid := imap.UID(x.UID)
		if known[uid] {
			continue
		}
		mb.msgs = append(mb.msgs, &message{uid: uid, name: x.Name, path: x.Path, flags: imapFlags(x.Name, kw)})
		// go-imap の tracker は 1 回に 2 通以上増えると通し番号の変換を誤るので 1 通ずつ知らせる
		mb.tracker.QueueNumMessages(uint32(len(mb.msgs)))
	}
	if l, err := maildir.ReadUIDList(mb.md.Dir); err == nil {
		mb.uidNext = imap.UID(l.NextUID())
	}
	if !mb.pruned {
		live := make(map[string]bool, len(mb.msgs))
		for _, m := range mb.msgs {
			live[m.name.Base] = true
		}
		mb.cache.keep(live)
		mb.pruned = true
	}
	// ディレクトリと dovecot-keywords は Sync の前の印（その後の変化は次に必ず見つかる）、
	// dovecot-uidlist は Sync が書いたかもしれないので後の印
	pre.uidlist = stampOf(filepath.Join(mb.md.Dir, maildir.UIDListName))
	mb.stamp = &pre
	mb.lastSync = time.Now()
	return nil
}

// removeLocked は i 番目（0 起点）を消し、EXPUNGE を知らせる。
func (mb *mailbox) removeLocked(i int) {
	mb.msgs = append(mb.msgs[:i], mb.msgs[i+1:]...)
	mb.tracker.QueueExpunge(uint32(i + 1))
}

func (mb *mailbox) indexOfLocked(uid imap.UID) int {
	lo, hi := 0, len(mb.msgs)
	for lo < hi {
		m := (lo + hi) / 2
		if mb.msgs[m].uid < uid {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo < len(mb.msgs) && mb.msgs[lo].uid == uid {
		return lo
	}
	return -1
}

// setFlagsLocked は 1 通のフラグを Maildir に書き、キャッシュを直す。source には通知しない。
func (mb *mailbox) setFlagsLocked(i int, flags []imap.Flag, source *imapserver.SessionTracker) error {
	m := mb.msgs[i]
	if equalFlags(flags, m.flags) {
		return nil
	}
	letters, kws := splitFlags(flags, m.name.Flags())
	x, err := mb.md.SetFlags(m.name.Base, letters, kws)
	if err != nil {
		return err
	}
	m.name, m.path = x.Name, x.Path
	kw, err := maildir.ReadKeywords(mb.md.Dir)
	if err != nil {
		return err
	}
	m.flags = imapFlags(x.Name, kw)
	mb.tracker.QueueMessageFlags(uint32(i+1), m.uid, m.flags, source)
	return nil
}

// mailboxFlagsLocked は SELECT の FLAGS（システムフラグと、このメールボックスのキーワード）。
func (mb *mailbox) mailboxFlagsLocked() []imap.Flag {
	flags := []imap.Flag{imap.FlagAnswered, imap.FlagFlagged, imap.FlagDeleted, imap.FlagSeen, imap.FlagDraft}
	if kw, err := maildir.ReadKeywords(mb.md.Dir); err == nil {
		for _, k := range kw {
			if k != "" {
				flags = append(flags, imap.Flag(k))
			}
		}
	}
	return flags
}

func (mb *mailbox) statusLocked(options *imap.StatusOptions) *imap.StatusData {
	data := &imap.StatusData{Mailbox: mb.md.Name}
	if options.NumMessages {
		n := uint32(len(mb.msgs))
		data.NumMessages = &n
	}
	if options.UIDNext {
		data.UIDNext = mb.uidNext
	}
	if options.UIDValidity {
		data.UIDValidity = mb.uidValidity
	}
	if options.NumUnseen || options.NumDeleted {
		var unseen, deleted uint32
		for _, m := range mb.msgs {
			if !hasFlag(m.flags, imap.FlagSeen) {
				unseen++
			}
			if hasFlag(m.flags, imap.FlagDeleted) {
				deleted++
			}
		}
		data.NumUnseen, data.NumDeleted = &unseen, &deleted
	}
	if options.Size {
		var size int64
		for _, m := range mb.msgs {
			size += mb.sizeLocked(m)
		}
		data.Size = &size
	}
	if options.NumRecent {
		var n uint32
		data.NumRecent = &n
	}
	if options.MailboxID {
		data.MailboxID = mb.guid
	}
	if options.AppendLimit {
		data.AppendLimit = nil
	}
	return data
}

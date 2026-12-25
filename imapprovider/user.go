package imapprovider

import (
	"errors"
	"sort"
	"strings"
	"sync"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"

	"github.com/ge-editor/gemailclient/maildir"
)

const delim = maildir.Separator

// user は利用者 1 人分の Maildir と、開いているメールボックス。
type user struct {
	cfg   User
	store *maildir.Store

	mu        sync.Mutex
	mailboxes map[string]*mailbox // キーは maildir の名前（INBOX は "INBOX"）

	cacheDir string // "" ならディスクのキャッシュは無し
	mem      *memCache
	logf     func(string, ...any)
}

// openCache はメールボックスのキャッシュを開く。
func (u *user) openCache(name string, uv uint32) *boxCache {
	mem, logf := u.mem, u.logf
	if mem == nil {
		mem = newMemCache(DefaultCacheEntries)
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	return openBoxCache(mem, cacheFile(u.cacheDir, u.cfg.Name, name), uv, logf)
}

// closeCaches は全メールボックスのキャッシュのファイルを閉じる（Provider の終わり）。
func (u *user) closeCaches() {
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, mb := range u.mailboxes {
		mb.mu.Lock()
		mb.cache.close()
		mb.mu.Unlock()
	}
}

func newUser(cfg User) (*user, error) {
	s, err := maildir.Open(cfg.Maildir)
	if err != nil {
		return nil, err
	}
	return &user{cfg: cfg, store: s, mailboxes: map[string]*mailbox{}}, nil
}

// normName は IMAP の名前を maildir の名前にする（INBOX の大文字小文字、末尾の区切り）。
func normName(name string) string {
	name = strings.TrimRight(name, string(delim))
	if maildir.IsInbox(name) {
		return maildir.Inbox
	}
	return name
}

func imapErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, maildir.ErrNotFound):
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeNonExistent, Text: "No such mailbox"}
	case errors.Is(err, maildir.ErrExists):
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeAlreadyExists, Text: "Mailbox already exists"}
	case errors.Is(err, maildir.ErrInvalidName):
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeCannot, Text: err.Error()}
	case errors.Is(err, maildir.ErrTooManyKeywords):
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeLimit, Text: err.Error()}
	}
	var ie *imap.Error
	if errors.As(err, &ie) {
		return err
	}
	return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeServerBug, Text: err.Error()}
}

// mailbox は名前のメールボックスを開く（開いていなければ読み込んで Sync する）。
func (u *user) mailbox(name string) (*mailbox, error) {
	name = normName(name)
	u.mu.Lock()
	defer u.mu.Unlock()
	if mb := u.mailboxes[name]; mb != nil {
		return mb, nil
	}
	md, err := u.store.Mailbox(name)
	if err != nil {
		return nil, imapErr(err)
	}
	mb, err := newMailbox(u, md)
	if err != nil {
		return nil, imapErr(err)
	}
	u.mailboxes[name] = mb
	return mb, nil
}

// syncAll は全メールボックスを開いて Sync する（起動時）。
func (u *user) syncAll() error {
	list, err := u.store.Mailboxes()
	if err != nil {
		return err
	}
	for _, md := range list {
		if _, err := u.mailbox(md.Name); err != nil {
			return err
		}
	}
	return nil
}

// refreshInbox は INBOX を Sync して、見ている接続に新着を知らせる（POP3 の配送の後）。
func (u *user) refreshInbox() { u.refreshMailboxes([]string{maildir.Inbox}) }

// refreshMailboxes は名前のメールボックスを Sync する（POP3 で配送したとき。振り分けで INBOX
// 以外にも入る）。
func (u *user) refreshMailboxes(names []string) {
	for _, n := range names {
		if mb, err := u.mailbox(n); err == nil {
			mb.refresh()
		}
	}
}

// syncOpen は SELECT されているメールボックスを Sync する（定期実行）。
func (u *user) syncOpen() {
	u.mu.Lock()
	var l []*mailbox
	for _, mb := range u.mailboxes {
		l = append(l, mb)
	}
	u.mu.Unlock()
	for _, mb := range l {
		mb.mu.Lock()
		if mb.views > 0 {
			mb.refreshLocked()
		}
		mb.mu.Unlock()
	}
}

func (u *user) create(name string) error {
	name = normName(name)
	u.mu.Lock()
	defer u.mu.Unlock()
	if name == maildir.Inbox {
		return imapErr(maildir.ErrExists)
	}
	_, err := u.store.Create(name)
	return imapErr(err)
}

func (u *user) delete(name string) error {
	name = normName(name)
	if name == maildir.Inbox {
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeCannot, Text: "INBOX cannot be deleted"}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if err := u.store.Delete(name); err != nil {
		return imapErr(err)
	}
	if mb := u.mailboxes[name]; mb != nil {
		mb.mu.Lock()
		mb.deleted = true
		mb.cache.drop()
		mb.mu.Unlock()
		delete(u.mailboxes, name)
	}
	return nil
}

// rename はメールボックスと子を改名する。購読も付け替える（Dovecot と同じ）。
func (u *user) rename(oldName, newName string) error {
	oldName, newName = normName(oldName), normName(newName)
	if oldName == maildir.Inbox {
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeCannot, Text: "renaming INBOX is not supported"}
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if err := u.store.Rename(oldName, newName); err != nil {
		return imapErr(err)
	}
	renamed := func(n string) (string, bool) {
		if n == oldName {
			return newName, true
		}
		if strings.HasPrefix(n, oldName+string(delim)) {
			return newName + n[len(oldName):], true
		}
		return "", false
	}
	for n, mb := range u.mailboxes {
		nn, ok := renamed(n)
		if !ok {
			continue
		}
		delete(u.mailboxes, n)
		if md, err := u.store.Mailbox(nn); err == nil {
			mb.mu.Lock()
			mb.md = md
			mb.stamp = nil
			mb.cache.drop() // ファイルの名前がメールボックスの名前なので作り直す
			mb.cache = u.openCache(nn, mb.uidValidity)
			mb.mu.Unlock()
			u.mailboxes[nn] = mb
		}
	}
	subs, err := maildir.ReadSubscriptions(u.store.Root)
	if err != nil {
		return nil // 改名はできている
	}
	for _, s := range subs {
		if nn, ok := renamed(s); ok {
			maildir.SetSubscribed(u.store.Root, s, false)
			maildir.SetSubscribed(u.store.Root, nn, true)
		}
	}
	return nil
}

func (u *user) subscribe(name string, on bool) error {
	name = normName(name)
	if on {
		if _, err := u.store.Mailbox(name); err != nil {
			return imapErr(err)
		}
	}
	return imapErr(maildir.SetSubscribed(u.store.Root, name, on))
}

// specialUse はよく使う名前のメールボックスに RFC 6154 の属性を付ける。
var specialUse = map[string]imap.MailboxAttr{
	"Drafts":  imap.MailboxAttrDrafts,
	"Sent":    imap.MailboxAttrSent,
	"Trash":   imap.MailboxAttrTrash,
	"Junk":    imap.MailboxAttrJunk,
	"Archive": imap.MailboxAttrArchive,
}

func (u *user) list(w *imapserver.ListWriter, ref string, patterns []string, options *imap.ListOptions) error {
	if len(patterns) == 0 || (len(patterns) == 1 && patterns[0] == "" && !options.SelectSubscribed) {
		return w.WriteList(&imap.ListData{Attrs: []imap.MailboxAttr{imap.MailboxAttrNoSelect}, Delim: delim})
	}
	all, err := u.store.Mailboxes()
	if err != nil {
		return imapErr(err)
	}
	exists := map[string]bool{}
	var names []string
	for _, md := range all {
		exists[md.Name] = true
		names = append(names, md.Name)
	}
	subs, _ := maildir.ReadSubscriptions(u.store.Root)
	subscribed := map[string]bool{}
	for _, s := range subs {
		subscribed[normName(s)] = true
	}
	if options.SelectSubscribed {
		names = nil
		for s := range subscribed {
			names = append(names, s)
		}
		sort.Strings(names)
	}
	hasChildren := func(n string) bool {
		for _, x := range all {
			if strings.HasPrefix(x.Name, n+string(delim)) {
				return true
			}
		}
		return false
	}
	for _, n := range names {
		match := false
		for _, p := range patterns {
			if imapserver.MatchList(n, delim, ref, p) {
				match = true
				break
			}
		}
		if !match {
			continue
		}
		data := imap.ListData{Mailbox: n, Delim: delim}
		if !exists[n] {
			data.Attrs = append(data.Attrs, imap.MailboxAttrNonExistent)
		} else if hasChildren(n) {
			data.Attrs = append(data.Attrs, imap.MailboxAttrHasChildren)
		} else {
			data.Attrs = append(data.Attrs, imap.MailboxAttrHasNoChildren)
		}
		if subscribed[n] && (options.SelectSubscribed || options.ReturnSubscribed) {
			data.Attrs = append(data.Attrs, imap.MailboxAttrSubscribed)
		}
		if a, ok := specialUse[n]; ok && exists[n] {
			data.Attrs = append(data.Attrs, a)
		} else if options.SelectSpecialUse {
			continue
		}
		if options.ReturnStatus != nil && exists[n] {
			if mb, err := u.mailbox(n); err == nil {
				mb.mu.Lock()
				mb.refreshLocked()
				data.Status = mb.statusLocked(options.ReturnStatus)
				mb.mu.Unlock()
			}
		}
		if err := w.WriteList(&data); err != nil {
			return err
		}
	}
	return nil
}

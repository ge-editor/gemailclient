package core

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/ge-editor/gemailclient/i18n"
	"github.com/ge-editor/gemailclient/mailcore"
)

func (a *account) toMailbox(id mailcore.MailboxID, m mailcore.BackendMailbox) mailcore.Mailbox {
	return mailcore.Mailbox{ID: id, Account: a.cfg.ID, Path: a.path(m.Name), Use: m.Use,
		Subscribed: m.Subscribed, Selectable: m.Selectable, HasChildren: m.HasChildren}
}

// Mailboxes はメールボックスの一覧（INBOX が先頭、その他は名前順）。接続できなければ、
// 前に取れた一覧を返す（アカウントは Offline になる）。
func (c *Core) Mailboxes(ctx context.Context, acct mailcore.AccountID, opt mailcore.MailboxListOptions) ([]mailcore.Mailbox, error) {
	a, err := c.account(acct)
	if err != nil {
		return nil, err
	}
	refresh := a.refresh
	if werr := a.waitingRetry(); werr != nil {
		// 再接続を待っている間は接続を試さない（応答しないサーバーで呼び出し側を待たせない）
		refresh = func(context.Context) error { return werr }
	}
	if err := refresh(ctx); err != nil {
		a.mu.Lock()
		listed := a.listed
		a.mu.Unlock()
		if !listed || mailcore.KindOf(err) != mailcore.KindUnavailable {
			return nil, opErr("Mailboxes", acct, "", err)
		}
	}
	var out []mailcore.Mailbox
	for _, m := range a.sortedBoxes() {
		if opt.SubscribedOnly && !m.Subscribed && m.Name != "INBOX" {
			continue
		}
		id := m.id
		mb := a.toMailbox(id, m.BackendMailbox)
		if opt.WithStatus && m.Selectable {
			if st, err := a.b.Status(ctx, m.Name); err == nil {
				a.checkUV(id, st.UIDValidity)
				mb.Status = toStatus(st)
			} else if mailcore.KindOf(err) == mailcore.KindCanceled {
				return nil, opErr("Mailboxes", acct, "", err)
			}
		}
		out = append(out, mb)
	}
	return out, nil
}

func (c *Core) Mailbox(ctx context.Context, id mailcore.MailboxID) (mailcore.Mailbox, error) {
	a, _, m, err := c.mailbox(ctx, id)
	if err != nil {
		return mailcore.Mailbox{}, opErr("Mailbox", accountOf(id), id, err)
	}
	return a.toMailbox(id, *m), nil
}

func (c *Core) Status(ctx context.Context, id mailcore.MailboxID) (mailcore.MailboxStatus, error) {
	a, name, _, err := c.mailbox(ctx, id)
	if err != nil {
		return mailcore.MailboxStatus{}, opErr("Status", accountOf(id), id, err)
	}
	st, err := a.b.Status(ctx, name)
	a.noteErr(err)
	if err != nil {
		return mailcore.MailboxStatus{}, opErr("Status", a.cfg.ID, id, err)
	}
	a.checkUV(id, st.UIDValidity)
	return *toStatus(st), nil
}

func (a *account) delimiter() rune {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.delim
}

func checkName(name string, delim rune) error {
	if name == "" || strings.ContainsAny(name, "\r\n\x00*%") || (delim != 0 && strings.ContainsRune(name, delim)) {
		return &mailcore.Error{Kind: mailcore.KindInvalid, Err: fmt.Errorf("invalid mailbox name %q", name)}
	}
	return nil
}

func (c *Core) CreateMailbox(ctx context.Context, acct mailcore.AccountID, parent mailcore.MailboxID, name string) (mailcore.MailboxID, error) {
	a, err := c.account(acct)
	if err != nil {
		return "", err
	}
	if err := a.refresh(ctx); err != nil {
		return "", opErr("CreateMailbox", acct, "", err)
	}
	if err := checkName(name, a.delimiter()); err != nil {
		return "", opErr("CreateMailbox", acct, "", err)
	}
	full := mailcore.MailboxName(name)
	if parent != "" {
		pname, _, err := a.resolve(ctx, parent)
		if err != nil {
			return "", opErr("CreateMailbox", acct, parent, err)
		}
		full = pname + mailcore.MailboxName(a.delimiter()) + full
	}
	if err := a.b.CreateMailbox(ctx, full); err != nil {
		a.noteErr(err)
		return "", opErr("CreateMailbox", acct, "", err)
	}
	a.outdateLists()
	if err := a.refresh(ctx); err != nil {
		return "", opErr("CreateMailbox", acct, "", err)
	}
	id, ok := a.idOf(full)
	if !ok {
		return "", opErr("CreateMailbox", acct, "", fmt.Errorf("created mailbox %q is not listed", full))
	}
	c.publish(mailcore.Event{Kind: mailcore.EventMailboxesChanged, Account: acct})
	return id, nil
}

func (c *Core) DeleteMailbox(ctx context.Context, id mailcore.MailboxID) error {
	a, name, _, err := c.mailbox(ctx, id)
	if err != nil {
		return opErr("DeleteMailbox", accountOf(id), id, err)
	}
	if name == "INBOX" {
		return opErr("DeleteMailbox", a.cfg.ID, id, &mailcore.Error{Kind: mailcore.KindInvalid, Err: fmt.Errorf("cannot delete INBOX")})
	}
	if err := a.b.DeleteMailbox(ctx, name); err != nil {
		a.noteErr(err)
		return opErr("DeleteMailbox", a.cfg.ID, id, err)
	}
	a.outdateLists()
	a.refresh(ctx)
	c.publish(mailcore.Event{Kind: mailcore.EventMailboxInvalidated, Account: a.cfg.ID, Mailbox: id})
	c.publish(mailcore.Event{Kind: mailcore.EventMailboxesChanged, Account: a.cfg.ID})
	return nil
}

// RenameMailbox は同じ親の下で名前を変える。対応表の ID は書き換えて保つ（子も）。
func (c *Core) RenameMailbox(ctx context.Context, id mailcore.MailboxID, newName string) error {
	a, name, _, err := c.mailbox(ctx, id)
	if err != nil {
		return opErr("RenameMailbox", accountOf(id), id, err)
	}
	d := a.delimiter()
	if err := checkName(newName, d); err != nil {
		return opErr("RenameMailbox", a.cfg.ID, id, err)
	}
	if name == "INBOX" {
		return opErr("RenameMailbox", a.cfg.ID, id, &mailcore.Error{Kind: mailcore.KindInvalid, Err: fmt.Errorf("cannot rename INBOX")})
	}
	to := mailcore.MailboxName(newName)
	if i := strings.LastIndex(string(name), string(d)); d != 0 && i >= 0 {
		to = name[:i+1] + to
	}
	return c.renameTo(ctx, "RenameMailbox", a, id, name, to)
}

// MoveMailbox は名前を変えずに、子ごと parent の下（空なら最上位）へ移す。
func (c *Core) MoveMailbox(ctx context.Context, id, parent mailcore.MailboxID) error {
	const op = "MoveMailbox"
	a, name, _, err := c.mailbox(ctx, id)
	if err != nil {
		return opErr(op, accountOf(id), id, err)
	}
	invalid := func(format string, args ...any) error {
		return opErr(op, a.cfg.ID, id, &mailcore.Error{Kind: mailcore.KindInvalid, Err: fmt.Errorf(format, args...)})
	}
	if name == "INBOX" {
		return invalid("cannot move INBOX")
	}
	d := string(a.delimiter())
	if a.delimiter() == 0 {
		return invalid("the server has no mailbox hierarchy")
	}
	to := name[strings.LastIndex(string(name), d)+1:]
	if parent != "" {
		if accountOf(parent) != a.cfg.ID {
			return invalid("cannot move a mailbox to another account")
		}
		pname, _, err := a.resolve(ctx, parent)
		if err != nil {
			return opErr(op, a.cfg.ID, parent, err)
		}
		if strings.HasPrefix(string(pname)+d, string(name)+d) {
			return invalid("cannot move %q under itself", name)
		}
		to = pname + mailcore.MailboxName(d) + to
	}
	if to == name {
		return nil // もうそこにある
	}
	return c.renameTo(ctx, op, a, id, name, to)
}

// renameTo はサーバーの名前を name から to に（子ごと）変え、対応表の ID を新しい名前に移す。
func (c *Core) renameTo(ctx context.Context, op string, a *account, id mailcore.MailboxID, name, to mailcore.MailboxName) error {
	d := a.delimiter()
	if err := a.b.RenameMailbox(ctx, name, to); err != nil {
		a.noteErr(err)
		return opErr(op, a.cfg.ID, id, err)
	}
	// 対応表を新しい名前に移す（子は区切り文字の後ろが同じもの）
	a.mu.Lock()
	a.listStale = a.listSeq // 改名の前に始めた LIST の結果で対応表を戻さない
	moved := map[mailcore.MailboxName]string{}
	for n, v := range a.table {
		switch {
		case n == name:
			moved[to] = v
			delete(a.table, n)
		case d != 0 && strings.HasPrefix(string(n), string(name)+string(d)):
			moved[to+n[len(name):]] = v
			delete(a.table, n)
		}
	}
	for n, v := range moved {
		a.table[n] = v
	}
	if len(moved) > 0 {
		if err := a.saveTableLocked(); err != nil {
			c.logger.Printf("%s: saving mailbox table: %v", a.cfg.ID, err)
		}
	}
	a.mu.Unlock()
	a.refresh(ctx)
	c.publish(mailcore.Event{Kind: mailcore.EventMailboxRenamed, Account: a.cfg.ID, Mailbox: id})
	c.publish(mailcore.Event{Kind: mailcore.EventMailboxesChanged, Account: a.cfg.ID})
	return nil
}

func (c *Core) SetSubscribed(ctx context.Context, id mailcore.MailboxID, subscribed bool) error {
	a, name, _, err := c.mailbox(ctx, id)
	if err != nil {
		return opErr("SetSubscribed", accountOf(id), id, err)
	}
	if err := a.b.SetSubscribed(ctx, name, subscribed); err != nil {
		a.noteErr(err)
		return opErr("SetSubscribed", a.cfg.ID, id, err)
	}
	a.outdateLists()
	a.refresh(ctx)
	c.publish(mailcore.Event{Kind: mailcore.EventMailboxesChanged, Account: a.cfg.ID})
	return nil
}

// よくある名前（SPECIAL-USE が無いサーバー用）。言語ごとに、主なメールソフト・サーバーが作る名前。
// 探す順は画面の言語（i18n.Current）の名前、英語の名前、ほかの言語の名前（specialNameOrder）。
var specialNames = map[string]map[mailcore.SpecialUse][]string{
	"en": {
		mailcore.UseTrash:   {"Trash", "Deleted Items", "Deleted Messages", "Deleted"},
		mailcore.UseSent:    {"Sent", "Sent Items", "Sent Messages", "Sent Mail"},
		mailcore.UseDrafts:  {"Drafts", "Draft"},
		mailcore.UseJunk:    {"Junk", "Spam", "Junk E-mail", "Junk Email", "Bulk Mail"},
		mailcore.UseArchive: {"Archive", "Archives"},
	},
	"ja": {
		mailcore.UseTrash:   {"ゴミ箱", "ごみ箱", "削除済みアイテム", "削除済みメール"},
		mailcore.UseSent:    {"送信済み", "送信済みアイテム", "送信済みメール", "送信箱"},
		mailcore.UseDrafts:  {"下書き"},
		mailcore.UseJunk:    {"迷惑メール", "迷惑メールフォルダ"},
		mailcore.UseArchive: {"アーカイブ"},
	},
	"de": {
		mailcore.UseTrash:   {"Papierkorb", "Gelöschte Elemente", "Gelöschte Objekte"},
		mailcore.UseSent:    {"Gesendet", "Gesendete Elemente", "Gesendete Objekte"},
		mailcore.UseDrafts:  {"Entwürfe"},
		mailcore.UseJunk:    {"Junk-E-Mail", "Spam"},
		mailcore.UseArchive: {"Archiv"},
	},
	"fr": {
		mailcore.UseTrash:   {"Corbeille", "Éléments supprimés"},
		mailcore.UseSent:    {"Éléments envoyés", "Envoyés", "Messages envoyés"},
		mailcore.UseDrafts:  {"Brouillons"},
		mailcore.UseJunk:    {"Courrier indésirable", "Indésirables"},
		mailcore.UseArchive: {"Archives"},
	},
	"es": {
		mailcore.UseTrash:   {"Papelera", "Elementos eliminados"},
		mailcore.UseSent:    {"Enviados", "Elementos enviados"},
		mailcore.UseDrafts:  {"Borradores"},
		mailcore.UseJunk:    {"Correo no deseado"},
		mailcore.UseArchive: {"Archivo"},
	},
	"zh": {
		mailcore.UseTrash:   {"已删除", "已删除邮件", "垃圾桶"},
		mailcore.UseSent:    {"已发送", "已发送邮件", "寄件備份"},
		mailcore.UseDrafts:  {"草稿", "草稿箱"},
		mailcore.UseJunk:    {"垃圾邮件"},
		mailcore.UseArchive: {"归档"},
	},
}

// specialNameOrder は探す言語の順：画面の言語、英語、ほかの言語（名前の順）。
func specialNameOrder() []string {
	cur := string(i18n.Current())
	order := []string{cur}
	if cur != "en" {
		order = append(order, "en")
	}
	var rest []string
	for l := range specialNames {
		if l != cur && l != "en" {
			rest = append(rest, l)
		}
	}
	sort.Strings(rest)
	return append(order, rest...)
}

// SpecialMailbox は役割（SPECIAL-USE、無ければよくある名前）でメールボックスを探す。
func (c *Core) SpecialMailbox(ctx context.Context, acct mailcore.AccountID, use mailcore.SpecialUse) (mailcore.MailboxID, error) {
	a, err := c.account(acct)
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	listed := a.listed
	a.mu.Unlock()
	if !listed {
		if err := a.refresh(ctx); err != nil {
			return "", opErr("SpecialMailbox", acct, "", err)
		}
	}
	if id, ok := a.special(use); ok {
		return id, nil
	}
	return "", &mailcore.Error{Kind: mailcore.KindNotFound, Op: "SpecialMailbox", Account: acct, Err: fmt.Errorf("no %s mailbox", use)}
}

func (a *account) special(use mailcore.SpecialUse) (mailcore.MailboxID, bool) {
	boxes := a.sortedBoxes()
	for _, m := range boxes {
		if m.Use == use && m.Selectable {
			return m.id, true
		}
	}
	for _, lang := range specialNameOrder() {
		for _, n := range specialNames[lang][use] {
			for _, m := range boxes {
				last := a.path(m.Name)
				if m.Selectable && len(last) == 1 && strings.EqualFold(last[0], n) {
					return m.id, true
				}
			}
		}
	}
	return "", false
}

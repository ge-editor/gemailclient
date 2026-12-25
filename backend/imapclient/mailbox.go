package imapclient

import (
	"context"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/ge-editor/gemailclient/mailcore"
)

// ListMailboxes は LIST（購読だけなら LSUB 相当の LIST (SUBSCRIBED)）。OBJECTID が使えれば
// MAILBOXID も取る（LIST-STATUS があれば LIST RETURN (STATUS (MAILBOXID))、無ければ STATUS）。
func (b *Backend) ListMailboxes(ctx context.Context, subscribedOnly bool) ([]mailcore.BackendMailbox, error) {
	var out []mailcore.BackendMailbox
	err := b.do(ctx, "ListMailboxes", true, func(c *imapclient.Client) error {
		out = nil
		opts := &imap.ListOptions{ReturnSubscribed: true, ReturnChildren: true}
		if subscribedOnly {
			opts.SelectSubscribed = true
		}
		if b.has(imap.CapSpecialUse) {
			opts.ReturnSpecialUse = true
		}
		objID := b.has(imap.CapObjectID)
		listStatus := b.has(imap.CapListStatus) || b.has(imap.CapIMAP4rev2)
		if objID && listStatus {
			opts.ReturnStatus = &imap.StatusOptions{MailboxID: true}
		}
		l, err := c.List("", "*", opts).Collect()
		if err != nil {
			return err
		}
		for _, d := range l {
			if d.Delim != 0 {
				b.delim = d.Delim
			}
			m := mailcore.BackendMailbox{
				Name:        mailcore.MailboxName(d.Mailbox),
				Selectable:  true,
				HasChildren: false,
			}
			if strings.EqualFold(d.Mailbox, "INBOX") {
				m.Name, m.Use = "INBOX", mailcore.UseInbox
			}
			for _, a := range d.Attrs {
				switch strings.ToLower(string(a)) {
				case `\noselect`, `\nonexistent`:
					m.Selectable = false
				case `\haschildren`:
					m.HasChildren = true
				case `\subscribed`:
					m.Subscribed = true
				case `\sent`, `\drafts`, `\trash`, `\junk`, `\archive`:
					if m.Use == mailcore.UseNone {
						m.Use = mailcore.SpecialUse(`\` + strings.ToUpper(string(a)[1:2]) + strings.ToLower(string(a)[2:]))
					}
				}
			}
			if d.ChildInfo != nil && d.ChildInfo.Subscribed {
				m.HasChildren = true
			}
			if subscribedOnly {
				m.Subscribed = true
			}
			if d.Status != nil {
				m.ObjectID = d.Status.MailboxID
			}
			out = append(out, m)
		}
		if objID && !listStatus {
			for i := range out {
				if !out[i].Selectable {
					continue
				}
				if st, err := c.Status(string(out[i].Name), &imap.StatusOptions{MailboxID: true}).Wait(); err == nil {
					out[i].ObjectID = st.MailboxID
				}
			}
		}
		return nil
	})
	return out, err
}

func (b *Backend) CreateMailbox(ctx context.Context, name mailcore.MailboxName) error {
	return b.do(ctx, "CreateMailbox", false, func(c *imapclient.Client) error {
		return c.Create(string(name), nil).Wait()
	})
}

func (b *Backend) DeleteMailbox(ctx context.Context, name mailcore.MailboxName) error {
	return b.do(ctx, "DeleteMailbox", false, func(c *imapclient.Client) error {
		if b.selected == string(name) {
			// 選択中のものは消せないサーバーがある
			c.Unselect().Wait()
			b.selected, b.selUV = "", 0
		}
		return c.Delete(string(name)).Wait()
	})
}

func (b *Backend) RenameMailbox(ctx context.Context, from, to mailcore.MailboxName) error {
	return b.do(ctx, "RenameMailbox", false, func(c *imapclient.Client) error {
		if strings.HasPrefix(b.selected, string(from)) {
			c.Unselect().Wait()
			b.selected, b.selUV = "", 0
		}
		return c.Rename(string(from), string(to), nil).Wait()
	})
}

func (b *Backend) SetSubscribed(ctx context.Context, name mailcore.MailboxName, subscribed bool) error {
	return b.do(ctx, "SetSubscribed", false, func(c *imapclient.Client) error {
		if subscribed {
			return c.Subscribe(string(name)).Wait()
		}
		return c.Unsubscribe(string(name)).Wait()
	})
}

// Status は STATUS（選択中のメールボックスでも STATUS を使う。件数が最新になる）。
func (b *Backend) Status(ctx context.Context, name mailcore.MailboxName) (mailcore.BackendStatus, error) {
	var st mailcore.BackendStatus
	err := b.do(ctx, "Status", true, func(c *imapclient.Client) error {
		var err error
		st, err = b.status(c, name)
		return err
	})
	return st, err
}

func (b *Backend) status(c *imapclient.Client, name mailcore.MailboxName) (mailcore.BackendStatus, error) {
	opts := &imap.StatusOptions{NumMessages: true, UIDNext: true, UIDValidity: true, NumUnseen: true}
	if b.has(imap.CapCondStore) {
		opts.HighestModSeq = true
	}
	d, err := c.Status(string(name), opts).Wait()
	if err != nil {
		return mailcore.BackendStatus{}, err
	}
	st := mailcore.BackendStatus{UIDValidity: d.UIDValidity, UIDNext: mailcore.UID(d.UIDNext), HighestMod: d.HighestModSeq}
	if d.NumMessages != nil {
		st.Messages = int(*d.NumMessages)
	}
	if d.NumUnseen != nil {
		st.Unseen = int(*d.NumUnseen)
	}
	return st, nil
}

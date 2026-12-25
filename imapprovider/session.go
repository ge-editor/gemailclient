package imapprovider

import (
	"crypto/subtle"
	"os"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"golang.org/x/crypto/bcrypt"
)

// session は 1 接続分の状態。imapserver の Session を実装する。
type session struct {
	p    *Provider
	conn *imapserver.Conn
	user *user
	view *view // SELECT 中のメールボックス。nil なら未選択
}

type view struct {
	mb        *mailbox
	tracker   *imapserver.SessionTracker
	readOnly  bool
	searchRes imap.UIDSet
}

var (
	_ imapserver.Session          = (*session)(nil)
	_ imapserver.SessionMove      = (*session)(nil)
	_ imapserver.SessionNamespace = (*session)(nil)
	_ imapserver.SessionMailboxID = (*session)(nil)
)

var errReadOnly = &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeCannot, Text: "Mailbox is read-only (EXAMINE)"}

func (s *session) Close() error {
	defer s.p.removeSession(s)
	if s.view != nil {
		s.closeView()
	}
	return nil
}

// dummyHash は存在しない利用者でも bcrypt と同じ時間をかけるためのもの。
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("x"), bcrypt.DefaultCost)

func (s *session) Login(username, password string) error {
	u := s.p.users[username]
	hash := dummyHash
	if u != nil {
		hash = []byte(u.cfg.PasswordHash)
	}
	err := bcrypt.CompareHashAndPassword(hash, []byte(password))
	if u == nil || err != nil || subtle.ConstantTimeCompare([]byte(username), []byte(u.cfg.Name)) != 1 {
		return imapserver.ErrAuthFailed
	}
	s.user = u
	return nil
}

func (s *session) Namespace() (*imap.NamespaceData, error) {
	return &imap.NamespaceData{Personal: []imap.NamespaceDescriptor{{Prefix: "", Delim: delim}}}, nil
}

func (s *session) MailboxID(name string) (string, error) {
	mb, err := s.user.mailbox(name)
	if err != nil {
		return "", err
	}
	return mb.guid, nil
}

// ---- メールボックスの操作 ----

func (s *session) Create(name string, _ *imap.CreateOptions) error { return s.user.create(name) }
func (s *session) Delete(name string) error                        { return s.user.delete(name) }
func (s *session) Rename(oldName, newName string, _ *imap.RenameOptions) error {
	return s.user.rename(oldName, newName)
}
func (s *session) Subscribe(name string) error   { return s.user.subscribe(name, true) }
func (s *session) Unsubscribe(name string) error { return s.user.subscribe(name, false) }

func (s *session) List(w *imapserver.ListWriter, ref string, patterns []string, options *imap.ListOptions) error {
	return s.user.list(w, ref, patterns, options)
}

func (s *session) Status(name string, options *imap.StatusOptions) (*imap.StatusData, error) {
	mb, err := s.user.mailbox(name)
	if err != nil {
		return nil, err
	}
	mb.mu.Lock()
	defer mb.mu.Unlock()
	if err := mb.refreshLocked(); err != nil {
		return nil, imapErr(err)
	}
	return mb.statusLocked(options), nil
}

func (s *session) Append(name string, r imap.LiteralReader, options *imap.AppendOptions) (*imap.AppendData, error) {
	mb, err := s.user.mailbox(name)
	if err != nil {
		return nil, &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeTryCreate, Text: "No such mailbox"}
	}
	var flags []imap.Flag
	for _, f := range options.Flags {
		if f = canonicalFlag(f); f != flagRecent && !hasFlag(flags, f) {
			flags = append(flags, f)
		}
	}
	letters, kws := splitFlags(flags, "")
	mb.mu.Lock()
	defer mb.mu.Unlock()
	if mb.deleted {
		return nil, imapErr(os.ErrNotExist)
	}
	x, err := mb.md.Deliver(r, letters)
	if err != nil {
		return nil, imapErr(err)
	}
	uid := x.UID
	if len(kws) > 0 {
		if x, err = mb.md.SetFlags(x.Name.Base, letters, kws); err != nil {
			return nil, imapErr(err)
		}
	}
	if !options.Time.IsZero() {
		os.Chtimes(x.Path, options.Time, options.Time)
	}
	if err := mb.refreshLocked(); err != nil {
		return nil, imapErr(err)
	}
	return &imap.AppendData{UID: imap.UID(uid), UIDValidity: mb.uidValidity}, nil
}

func (s *session) Poll(w *imapserver.UpdateWriter, allowExpunge bool) error {
	if s.view == nil {
		return nil
	}
	// 外部配送を早めに見つけるため、前回の Sync から 1 秒以上たっていれば Sync する
	mb := s.view.mb
	mb.mu.Lock()
	if time.Since(mb.lastSync) > time.Second {
		mb.refreshLocked()
	}
	mb.mu.Unlock()
	return s.view.tracker.Poll(w, allowExpunge)
}

func (s *session) Idle(w *imapserver.UpdateWriter, stop <-chan struct{}) error {
	if s.view == nil {
		<-stop
		return nil
	}
	return s.view.tracker.Idle(w, stop)
}

// ---- 選択 ----

func (s *session) Select(name string, options *imap.SelectOptions) (*imap.SelectData, error) {
	mb, err := s.user.mailbox(name)
	if err != nil {
		return nil, err
	}
	if s.view != nil {
		s.closeView()
	}
	mb.mu.Lock()
	defer mb.mu.Unlock()
	if err := mb.refreshLocked(); err != nil {
		return nil, imapErr(err)
	}
	s.view = &view{mb: mb, tracker: mb.tracker.NewSession(), readOnly: options.ReadOnly}
	mb.views++
	flags := mb.mailboxFlagsLocked()
	perm := append(append([]imap.Flag(nil), flags...), imap.FlagWildcard)
	var firstUnseen uint32
	for i, m := range mb.msgs {
		if !hasFlag(m.flags, imap.FlagSeen) {
			firstUnseen = uint32(i + 1)
			break
		}
	}
	return &imap.SelectData{
		Flags:             flags,
		PermanentFlags:    perm,
		NumMessages:       uint32(len(mb.msgs)),
		FirstUnseenSeqNum: firstUnseen,
		UIDNext:           mb.uidNext,
		UIDValidity:       mb.uidValidity,
		MailboxID:         mb.guid,
		ReadOnly:          options.ReadOnly,
	}, nil
}

func (s *session) closeView() {
	mb := s.view.mb
	s.view.tracker.Close()
	mb.mu.Lock()
	mb.views--
	mb.mu.Unlock()
	s.view = nil
}

func (s *session) Unselect() error {
	if s.view != nil {
		s.closeView()
	}
	return nil
}

// staticNumSet は "*" と "$"（SEARCHRES）を具体的な番号にする。mb.mu を持って呼ぶ。
func (v *view) staticNumSet(numSet imap.NumSet) imap.NumSet {
	if imap.IsSearchRes(numSet) {
		return v.searchRes
	}
	mb := v.mb
	switch ns := numSet.(type) {
	case imap.SeqSet:
		max := uint32(len(mb.msgs))
		out := make(imap.SeqSet, len(ns))
		copy(out, ns)
		for i := range out {
			staticRange(&out[i].Start, &out[i].Stop, max)
		}
		return out
	case imap.UIDSet:
		var max uint32
		if n := len(mb.msgs); n > 0 {
			max = uint32(mb.msgs[n-1].uid)
		}
		out := make(imap.UIDSet, len(ns))
		copy(out, ns)
		for i := range out {
			staticRange((*uint32)(&out[i].Start), (*uint32)(&out[i].Stop), max)
		}
		return out
	}
	return numSet
}

func staticRange(start, stop *uint32, max uint32) {
	dyn := false
	if *start == 0 {
		*start, dyn = max, true
	}
	if *stop == 0 {
		*stop, dyn = max, true
	}
	if dyn && *start > *stop {
		*start, *stop = *stop, *start
	}
}

// forEachLocked は numSet に入る各メールについて f(サーバー側の 0 起点の添字, クライアント側の通し番号) を呼ぶ。
func (v *view) forEachLocked(numSet imap.NumSet, f func(i int, seqNum uint32) error) error {
	numSet = v.staticNumSet(numSet)
	for i, m := range v.mb.msgs {
		seqNum := v.tracker.EncodeSeqNum(uint32(i + 1))
		var ok bool
		switch ns := numSet.(type) {
		case imap.SeqSet:
			ok = seqNum != 0 && ns.Contains(seqNum)
		case imap.UIDSet:
			ok = ns.Contains(m.uid)
		}
		if !ok {
			continue
		}
		if err := f(i, seqNum); err != nil {
			return err
		}
	}
	return nil
}

func (s *session) Fetch(w *imapserver.FetchWriter, numSet imap.NumSet, options *imap.FetchOptions) error {
	v := s.view
	mb := v.mb
	markSeen := false
	if !v.readOnly {
		for _, bs := range options.BodySection {
			if !bs.Peek {
				markSeen = true
			}
		}
		for _, bs := range options.BinarySection {
			if !bs.Peek {
				markSeen = true
			}
		}
	}
	mb.mu.Lock()
	defer mb.mu.Unlock()
	return v.forEachLocked(numSet, func(i int, seqNum uint32) error {
		m := mb.msgs[i]
		if markSeen && !hasFlag(m.flags, imap.FlagSeen) {
			nf := append(append([]imap.Flag(nil), m.flags...), imap.FlagSeen)
			sortFlags(nf)
			if err := mb.setFlagsLocked(i, nf, v.tracker); err != nil {
				return imapErr(err)
			}
			// RFC 3501：\Seen が付いたことを FETCH の応答で返す
			opts := *options
			opts.Flags = true
			options = &opts
		}
		return mb.fetchLocked(m, w.CreateMessage(seqNum), options)
	})
}

func (s *session) Store(w *imapserver.FetchWriter, numSet imap.NumSet, flags *imap.StoreFlags, _ *imap.StoreOptions) error {
	v := s.view
	if v.readOnly {
		return errReadOnly
	}
	mb := v.mb
	mb.mu.Lock()
	defer mb.mu.Unlock()
	return v.forEachLocked(numSet, func(i int, seqNum uint32) error {
		m := mb.msgs[i]
		if err := mb.setFlagsLocked(i, applyStore(m.flags, flags), v.tracker); err != nil {
			return imapErr(err)
		}
		if flags.Silent {
			return nil
		}
		return mb.fetchLocked(m, w.CreateMessage(seqNum), &imap.FetchOptions{Flags: true})
	})
}

func (s *session) Expunge(_ *imapserver.ExpungeWriter, uids *imap.UIDSet) error {
	v := s.view
	if v.readOnly {
		return errReadOnly
	}
	mb := v.mb
	mb.mu.Lock()
	defer mb.mu.Unlock()
	// EXPUNGE は tracker 経由で自分にも届く（コマンドの後の Poll で書かれる）
	for i := len(mb.msgs) - 1; i >= 0; i-- {
		m := mb.msgs[i]
		if !hasFlag(m.flags, imap.FlagDeleted) || (uids != nil && !uids.Contains(m.uid)) {
			continue
		}
		if err := mb.md.Expunge(m.name.Base); err != nil {
			return imapErr(err)
		}
		mb.removeLocked(i)
	}
	return nil
}

func (s *session) Search(kind imapserver.NumKind, criteria *imap.SearchCriteria, options *imap.SearchOptions) (*imap.SearchData, error) {
	v := s.view
	mb := v.mb
	mb.mu.Lock()
	defer mb.mu.Unlock()
	v.staticCriteria(criteria)
	var (
		data   imap.SearchData
		seqSet imap.SeqSet
		uidSet imap.UIDSet
	)
	for i, m := range mb.msgs {
		seqNum := v.tracker.EncodeSeqNum(uint32(i + 1))
		sc := &searchCtx{mb: mb, m: m}
		if !sc.match(seqNum, criteria) {
			continue
		}
		uidSet.AddNum(m.uid)
		var num uint32
		switch kind {
		case imapserver.NumKindSeq:
			if seqNum == 0 {
				continue
			}
			seqSet.AddNum(seqNum)
			num = seqNum
		case imapserver.NumKindUID:
			num = uint32(m.uid)
		}
		if data.Min == 0 || num < data.Min {
			data.Min = num
		}
		if num > data.Max {
			data.Max = num
		}
		data.Count++
	}
	if kind == imapserver.NumKindSeq {
		data.All = seqSet
	} else {
		data.All = uidSet
	}
	if options.ReturnSave {
		v.searchRes = uidSet
	}
	return &data, nil
}

func (v *view) staticCriteria(c *imap.SearchCriteria) {
	var seq []imap.SeqSet
	for _, s := range c.SeqNum {
		switch ns := v.staticNumSet(s).(type) {
		case imap.SeqSet:
			seq = append(seq, ns)
		case imap.UIDSet: // "$"
			c.UID = append(c.UID, ns)
		}
	}
	c.SeqNum = seq
	for i, u := range c.UID {
		c.UID[i] = v.staticNumSet(u).(imap.UIDSet)
	}
	for i := range c.Not {
		v.staticCriteria(&c.Not[i])
	}
	for i := range c.Or {
		v.staticCriteria(&c.Or[i][0])
		v.staticCriteria(&c.Or[i][1])
	}
}

// ---- COPY / MOVE ----

func (s *session) destination(name string) (*mailbox, error) {
	dst, err := s.user.mailbox(name)
	if err != nil {
		return nil, &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeTryCreate, Text: "No such mailbox"}
	}
	return dst, nil
}

func (s *session) Copy(numSet imap.NumSet, dest string) (*imap.CopyData, error) {
	dst, err := s.destination(dest)
	if err != nil {
		return nil, err
	}
	v := s.view
	mb := v.mb
	var srcUIDs, dstUIDs imap.UIDSet
	dst.mu.Lock() // dst.md を読むだけ（2 つの mailbox.mu を同時に持たない）
	dstMD := dst.md
	dst.mu.Unlock()
	mb.mu.Lock()
	err = v.forEachLocked(numSet, func(i int, _ uint32) error {
		m := mb.msgs[i]
		uid, err := mb.md.CopyTo(m.name.Base, dstMD)
		if err != nil {
			return imapErr(err)
		}
		srcUIDs.AddNum(m.uid)
		dstUIDs.AddNum(imap.UID(uid))
		return nil
	})
	mb.mu.Unlock()
	dst.refresh() // コピー先を見ている接続に EXISTS を知らせる
	if err != nil {
		return nil, err
	}
	return &imap.CopyData{UIDValidity: dst.uidValidity, SourceUIDs: srcUIDs, DestUIDs: dstUIDs}, nil
}

func (s *session) Move(w *imapserver.MoveWriter, numSet imap.NumSet, dest string) error {
	v := s.view
	if v.readOnly {
		return errReadOnly
	}
	dst, err := s.destination(dest)
	if err != nil {
		return err
	}
	mb := v.mb
	if dst == mb {
		return &imap.Error{Type: imap.StatusResponseTypeNo, Code: imap.ResponseCodeCannot, Text: "Source and destination mailboxes are identical"}
	}
	dst.mu.Lock()
	dstMD := dst.md
	dst.mu.Unlock()

	var srcUIDs, dstUIDs imap.UIDSet
	var moved []int
	mb.mu.Lock()
	err = v.forEachLocked(numSet, func(i int, _ uint32) error {
		m := mb.msgs[i]
		uid, err := mb.md.MoveTo(m.name.Base, dstMD)
		if err != nil {
			return imapErr(err)
		}
		srcUIDs.AddNum(m.uid)
		dstUIDs.AddNum(imap.UID(uid))
		moved = append(moved, i)
		return nil
	})
	// 動かせたものだけ EXPUNGE する（後ろから）。自分には Poll で届く
	for j := len(moved) - 1; j >= 0; j-- {
		mb.removeLocked(moved[j])
	}
	mb.mu.Unlock()
	dst.refresh()
	if len(moved) > 0 {
		if werr := w.WriteCopyData(&imap.CopyData{UIDValidity: dst.uidValidity, SourceUIDs: srcUIDs, DestUIDs: dstUIDs}); werr != nil && err == nil {
			err = werr
		}
	}
	return err
}

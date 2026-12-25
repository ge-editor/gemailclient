package spam

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"modernc.org/sqlite" // cgo の要らない SQLite
	sqlite3 "modernc.org/sqlite/lib"
)

const schemaVersion = "1"

const (
	sweepEvery = 7   // 古い語を整理する間隔（日）
	sweepAge   = 180 // 1 通にしか出ていない語を、学んでから何日で消すか
)

// ErrVersion は、学習データが今の版と違う切り方・形で作られていること。混ぜると判定が狂うので使わない。
var ErrVersion = errors.New("spam: the learned data was made by a different version")

// store は学習データ（SQLite）。gemail と IMAP Provider の 2 つのプロセスが同時に開く。
type store struct {
	db   *sql.DB
	path string
}

func openStore(ctx context.Context, path string) (_ *store, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// メールに出た語がそのまま入るので、先に 0600 で作る（-wal と -shm は SQLite が同じ権限で作る）
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	q := url.Values{"_txlock": {"immediate"}, "_pragma": {"busy_timeout(5000)", "journal_mode(WAL)", "synchronous(NORMAL)"}}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}).String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // 同じプロセスの中では順番に使う
	s := &store{db: db, path: path}
	defer func() {
		if err != nil {
			db.Close()
		}
	}()
	// 2 つのプロセスが同時に初めて開くと、WAL への切り替えは busy_timeout を待たずに SQLITE_BUSY になる
	for deadline := time.Now().Add(5 * time.Second); ; {
		if err = s.init(ctx); !busy(err) || time.Now().After(deadline) || ctx.Err() != nil {
			return s, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func busy(err error) bool {
	var e *sqlite.Error
	return errors.As(err, &e) && e.Code()&0xff == sqlite3.SQLITE_BUSY
}

func (s *store) init(ctx context.Context) error {
	return s.tx(ctx, func(tx *sql.Tx) error {
		for _, q := range []string{
			`CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID`,
			`CREATE TABLE IF NOT EXISTS token (token TEXT PRIMARY KEY, spam INTEGER NOT NULL DEFAULT 0,
				ham INTEGER NOT NULL DEFAULT 0, day INTEGER NOT NULL) WITHOUT ROWID`,
			`CREATE TABLE IF NOT EXISTS learned (msg BLOB PRIMARY KEY, class INTEGER NOT NULL, at INTEGER NOT NULL) WITHOUT ROWID`,
		} {
			if _, err := tx.ExecContext(ctx, q); err != nil {
				return err
			}
		}
		for k, v := range map[string]string{"schema": schemaVersion, "tokenizer": tokenizerVersion, "swept": strconv.Itoa(today())} {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO meta VALUES (?, ?)`, k, v); err != nil {
				return err
			}
		}
		for k, want := range map[string]string{"schema": schemaVersion, "tokenizer": tokenizerVersion} {
			var got string
			if err := tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, k).Scan(&got); err != nil {
				return err
			}
			if got != want {
				return fmt.Errorf("%w (%s %s, want %s); remove %s and train again", ErrVersion, k, got, want, s.path)
			}
		}
		return nil
	})
}

func (s *store) close() error { return s.db.Close() }

func (s *store) tx(ctx context.Context, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := f(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func today() int { return int(time.Now().Unix() / 86400) }

// noClass は、まだ学んでいないこと（learned に行が無い）。
const noClass = -1

// learn は 1 通を学ぶ。もう同じ分類で学んでいれば何もせず false。逆の分類で学んでいれば、それを取り消してから学ぶ。
// prev は学ぶ前の分類（noClass・0 正常・1 迷惑）。
func (s *store) learn(ctx context.Context, m message, isSpam bool) (changed bool, prev int, err error) {
	class := 0
	add := count{ham: 1}
	if isSpam {
		class, add = 1, count{spam: 1}
	}
	err = s.tx(ctx, func(tx *sql.Tx) error {
		changed, prev = false, noClass
		var old int
		switch err := tx.QueryRowContext(ctx, `SELECT class FROM learned WHERE msg = ?`, m.id[:]).Scan(&old); {
		case err == nil && old == class:
			return nil
		case err == nil:
			// 逆に学んでいた：その分を引く
			prev = old
			if isSpam {
				add.ham = -1
			} else {
				add.spam = -1
			}
		case !errors.Is(err, sql.ErrNoRows):
			return err
		}
		day := today()
		if err := addTokens(ctx, tx, m.tokens, add, day); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO learned VALUES (?, ?, ?)`, m.id[:], class, time.Now().Unix()); err != nil {
			return err
		}
		changed = true
		return sweep(ctx, tx, day)
	})
	return changed && err == nil, prev, err
}

// addTokens は語の数に add を足す。
func addTokens(ctx context.Context, tx *sql.Tx, tokens []string, add count, day int) error {
	st, err := tx.PrepareContext(ctx, `INSERT INTO token VALUES (?1, MAX(0, ?2), MAX(0, ?3), ?4)
		ON CONFLICT (token) DO UPDATE SET spam = MAX(0, spam + ?2), ham = MAX(0, ham + ?3), day = ?4`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, t := range tokens {
		if _, err := st.ExecContext(ctx, t, add.spam, add.ham, day); err != nil {
			return err
		}
	}
	return nil
}

// unlearn は class として学んだ 1 通を、その前の分類 prev に戻す。今の分類が class でなければ
// （その後に学び直した、もう取り消した）何もせず false。
func (s *store) unlearn(ctx context.Context, m message, class, prev int) (changed bool, err error) {
	err = s.tx(ctx, func(tx *sql.Tx) error {
		changed = false
		var cur int
		switch err := tx.QueryRowContext(ctx, `SELECT class FROM learned WHERE msg = ?`, m.id[:]).Scan(&cur); {
		case errors.Is(err, sql.ErrNoRows) || err == nil && cur != class:
			return nil
		case err != nil:
			return err
		}
		var add count
		for c, n := range map[int]int{class: -1, prev: 1} {
			switch c {
			case 0:
				add.ham = n
			case 1:
				add.spam = n
			}
		}
		if err := addTokens(ctx, tx, m.tokens, add, today()); err != nil {
			return err
		}
		if prev == noClass {
			st, err := tx.PrepareContext(ctx, `DELETE FROM token WHERE token = ? AND spam = 0 AND ham = 0`)
			if err != nil {
				return err
			}
			defer st.Close()
			for _, t := range m.tokens {
				if _, err := st.ExecContext(ctx, t); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM learned WHERE msg = ?`, m.id[:]); err != nil {
				return err
			}
		} else if _, err := tx.ExecContext(ctx, `UPDATE learned SET class = ? WHERE msg = ?`, prev, m.id[:]); err != nil {
			return err
		}
		changed = true
		return nil
	})
	return changed && err == nil, err
}

// sweep は 1 通にしか出ていない古い語を、ときどき消す（大きさを抑える）。
func sweep(ctx context.Context, tx *sql.Tx, day int) error {
	r, err := tx.ExecContext(ctx, `UPDATE meta SET value = ?1 WHERE key = 'swept' AND CAST(value AS INTEGER) <= ?1 - ?2`, day, sweepEvery)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n == 0 {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM token WHERE spam + ham <= 1 AND day < ?`, day-sweepAge)
	return err
}

// totals は学んだメールの数。learned を数えるので、語の数とずれない。
func (s *store) totals(ctx context.Context) (count, error) {
	var c count
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(class = 1), 0), COALESCE(SUM(class = 0), 0) FROM learned`).Scan(&c.spam, &c.ham)
	return c, err
}

// counts は学んだことのある語の数。
func (s *store) counts(ctx context.Context, tokens []string) (map[string]count, error) {
	out := map[string]count{}
	for len(tokens) > 0 {
		n := min(len(tokens), 500)
		args := make([]any, n)
		for i, t := range tokens[:n] {
			args[i] = t
		}
		tokens = tokens[n:]
		rows, err := s.db.QueryContext(ctx, `SELECT token, spam, ham FROM token WHERE token IN (?`+strings.Repeat(",?", n-1)+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var t string
			var c count
			if err := rows.Scan(&t, &c.spam, &c.ham); err != nil {
				rows.Close()
				return nil, err
			}
			out[t] = c
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		rows.Close()
	}
	return out, nil
}

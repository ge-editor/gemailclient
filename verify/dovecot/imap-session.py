#!/usr/bin/env python3
"""IMAP を生ソケットで手打ちする代わりに、コマンドを 1 行ずつ送って応答をそのまま記録する。
使い方: python3 imap-session.py > imap-session.log"""
import socket, sys
CMDS = [
 'a01 LOGIN testuser testpass',
 'a02 CAPABILITY',
 'a03 LIST "" "*"',
 'a04 LSUB "" "*"',
 'a05 SUBSCRIBE Archive',
 'a06 LSUB "" "*"',
 'a07 SELECT INBOX',
 'a08 UID FETCH 1:* (UID FLAGS RFC822.SIZE BODY.PEEK[HEADER.FIELDS (SUBJECT FROM)])',
 'a09 UID STORE 1 +FLAGS (\\Seen)',
 'a10 UID STORE 2 +FLAGS (\\Flagged)',
 'a11 UID STORE 4 +FLAGS (\\Seen $Important gemail_todo)',
 'a12 UID FETCH 1:* (UID FLAGS)',
 'a13 UID MOVE 3 Archive',
 'a14 UID STORE 2 +FLAGS (\\Deleted)',
 'a15 EXPUNGE',
 'a16 UID FETCH 1:* (UID FLAGS)',
 'a17 STATUS Archive (MESSAGES UIDNEXT UIDVALIDITY UNSEEN)',
 'a18 SELECT Archive',
 'a19 UID FETCH 1:* (UID FLAGS BODY.PEEK[HEADER.FIELDS (SUBJECT)])',
 'a20 LOGOUT',
]
s = socket.create_connection(('127.0.0.1', 10143)); f = s.makefile('rb')
def read_until(tag):
    while True:
        line = f.readline()
        if not line: return
        sys.stdout.write('S: ' + line.decode('utf-8', 'replace'))
        if tag is None or line.startswith((tag + ' ').encode()): return
read_until(None)
for c in CMDS:
    sys.stdout.write('C: ' + c + '\n'); s.sendall((c + '\r\n').encode()); read_until(c.split()[0])

#!/usr/bin/env python3
"""引数の IMAP コマンドを順に送り、生の応答を表示する（LOGIN/LOGOUT は自動）。
例: python3 imap.py 'SELECT INBOX' 'UID FETCH 1:* (UID FLAGS)'"""
import socket, sys
s = socket.create_connection(('127.0.0.1', 10143)); f = s.makefile('rb')
def run(tag, cmd):
    if cmd is not None:
        print(f'C: {tag} {cmd}'); s.sendall(f'{tag} {cmd}\r\n'.encode())
    while True:
        line = f.readline()
        if not line: return
        print('S: ' + line.decode('utf-8', 'replace').rstrip('\r\n'))
        if cmd is None or line.startswith(f'{tag} '.encode()): return
run(None, None)
cmds = ['LOGIN testuser testpass'] + sys.argv[1:] + ['LOGOUT']
for i, c in enumerate(cmds, 1):
    run(f'a{i:02d}', c)

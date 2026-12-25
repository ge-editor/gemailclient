// Package imapclient は mailcore.Backend の IMAP クライアント実装。
//
// 方式 A（gemailclient の IMAP Provider）と方式 B（外部 IMAP サーバー）の両方に使う。
// ge のプロセスから Maildir を直接触らないので、Backend 実装はこれ 1 つにする。
//
//   - 接続：IMAPS（tls）・STARTTLS・平文（loopback のサーバーだけ）。証明書は常に検証する。
//   - 認証：LOGIN、AUTHENTICATE PLAIN、XOAUTH2 / OAUTHBEARER（トークンは TokenSource から。
//     OAuth のフローそのものは持たない）。
//   - CAPABILITY から mailcore.BackendCaps を作る（MOVE、UIDPLUS、OBJECTID、SORT、CONDSTORE、
//     SPECIAL-USE）。Config.DisableCaps で個別に使わないようにできる。
//   - MOVE が無ければ COPY → STORE +\Deleted → UID EXPUNGE（UIDPLUS も無ければ、他の
//     \Deleted を一時的に外して EXPUNGE）。
//   - 更新通知は Watch が専用の接続で IDLE（無ければ NOOP のポーリング）を行う。
//   - メールボックス名は UTF-8 で受け渡し、修正 UTF-7 への変換は go-imap が行う。
//   - 一覧用の情報は (名前, UIDVALIDITY, UID) をキーにメモリにキャッシュする。
package imapclient

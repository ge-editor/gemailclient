// Package smtp は mailcore.Sender の SMTP 実装（ge のプロセス側）。
//
//   - SMTPS（tls）・STARTTLS・平文（none、loopback のサーバーだけ）。証明書は常に検証する。
//     AUTH は PLAIN と LOGIN（go-smtp と go-sasl）。
//   - BuildMessage が下書きからメッセージを作る（To / Cc / Reply-To、Bcc はヘッダから除き、
//     送信済みに保存する写しにだけ SentCopy で足す、
//     件名・名前は RFC 2047、添付は multipart/mixed で日本語のファイル名は RFC 2231 と
//     RFC 2047、ヘッダに入る値の CR・LF・NUL は ErrHeaderInjection）。
//   - 送信は永続化したジョブで、送信と送信済み保存を別の状態として持つ（Sender を参照）。
//     送信済み保存は SentSaver（mailcore.Backend の Append を使う BackendSentSaver）を通す。
package smtp

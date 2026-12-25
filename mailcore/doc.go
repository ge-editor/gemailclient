// Package mailcore は ge Mail Client のメール機能の中心（設計案。型と interface のみ）。
//
// 層の構成:
//
//	Leaf（maildirleaf / maillistleaf / mailpreviewleaf / mailcomposeleaf）
//	   │  識別子（AccountID / MailboxID / MessageID）だけを持つ。
//	   │  Leaf 間は tree.DispatchLeafRequest(…, data any) に requests.go の値を渡す。
//	   ▼
//	Core（core.go） … Leaf が使う唯一の API。識別子 ⇔ (メールボックス名, UIDVALIDITY, UID) の対応、
//	   │               キャッシュ、ソート・ページング、MIME 解析、変更通知の配信を受け持つ。
//	   ▼
//	Backend（backend.go） … アカウント 1 つ分の接続。IMAP の意味論（名前・UID・UIDVALIDITY）で話す。
//	   └─ backend/imapclient: 方式 B の外部 IMAP サーバー、方式 A の IMAP Provider（別プロセス）の両方
//
//	Sender / DraftStore（compose.go） … 送信と下書き保存。Core とは別の interface。
//
// スレッド: Core と Backend のメソッドはどのゴルーチンから呼んでもよいが、ネットワークや
// ディスクを待つので、ge の UI ゴルーチン（uiMu を持って描画・キー処理をしている間）から
// 直接呼んではならない。Leaf は自分のゴルーチンで呼び、結果を screen.Post などで UI に戻す。
// 変更通知（events.go）も Core のゴルーチンから届く。
//
// このパッケージは gecore に依存しない（仕様書 2.2・22 章）。gecore にもメールの型を足さない。
package mailcore

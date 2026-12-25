// Package leaf は ge に依存するメール Leaf をまとめる別モジュール。
//
// ge（github.com/ge-editor/gecore）に依存してよいのはこのモジュールだけ。
// ルートモジュール（mailcore、backend、maildir など）は ge に依存しない。
// ge-dev はローカルの go.work で参照する（scripts/gen-gowork.sh、README 参照）。
package leaf

import (
	"github.com/ge-editor/gecore/tree"

	"github.com/ge-editor/gemailclient/mailcore"
)

// 依存の確認用。Leaf 間の要求は mailcore の値を tree.DispatchLeafRequest の data に渡す。
var (
	_ tree.OpenerFlag             = tree.ActiveOrFirstLeaf
	_ mailcore.ShowMailboxRequest = mailcore.ShowMailboxRequest{}
)

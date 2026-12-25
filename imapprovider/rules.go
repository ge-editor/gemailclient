package imapprovider

import (
	"log"

	"github.com/ge-editor/gemailclient/rules"
)

// newRulesFile は振り分けの規則のファイル（読み直したときと、壊れていたときにログに出す）。
func newRulesFile(path string, logger *log.Logger) *rules.Source {
	return &rules.Source{Path: path, OnLoad: func(r *rules.Rules, err error) {
		if err != nil {
			logger.Printf("rules: %v (keeping the previous rules)", err)
			return
		}
		logger.Printf("rules: loaded %d rules from %s", r.Len(), path)
	}}
}

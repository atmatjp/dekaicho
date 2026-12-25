// Package syncer は書き出し済みギャラリーを Immich の共有リンクの状態に合わせる。
package syncer

import (
	"fmt"
	"os"
	"strings"
	"time"

	"dekaicho/internal/gallery"
	"dekaicho/internal/immich"
	"dekaicho/internal/logx"
)

// Cleanup は期限を過ぎたディレクトリを削除する。
func Cleanup() {
	removed := 0
	for _, e := range gallery.IterExported() {
		m, err := gallery.ReadManifest(e.Dir)
		if err != nil {
			continue
		}
		exp := immich.ParseExpires(m.ExpiresAt)
		if exp != nil && !exp.After(time.Now()) {
			os.RemoveAll(e.Dir)
			removed++
			fmt.Printf("[cleanup] 期限切れを削除: %s/%s(%s)\n", e.Kind, e.Name, *m.ExpiresAt)
		}
	}
	fmt.Printf("[cleanup] %d 件削除\n", removed)
}

// Sync は有効なリンクを書き出し、期限切れ・削除済みのディレクトリを消す。
func Sync() {
	active, err := immich.ActiveLinks()
	if err != nil { // DB に届かないときは期限ベースの削除だけ行う(誤って全消ししない)
		logx.Errorf("[sync] DB 取得失敗、cleanup のみ実行: %v", err)
		Cleanup()
		return
	}
	if err := immich.PurgeExpiredLinks(); err != nil {
		logx.Errorf("[sync] 期限切れリンクの削除に失敗: %v", err)
	}
	existing := map[immich.LinkID]gallery.Exported{}
	for _, e := range gallery.IterExported() {
		existing[immich.LinkID{Kind: e.Kind, Name: e.Name}] = e
	}
	for id, e := range existing {
		if _, ok := active[id]; !ok {
			os.RemoveAll(e.Dir)
			fmt.Printf("[sync] 無効/期限切れのため削除: %s/%s\n", id.Kind, id.Name)
		}
	}
	for id, exp := range active {
		if id.Name == "" || strings.Contains(id.Name, "/") || strings.HasPrefix(id.Name, ".") {
			logx.Errorf("[sync] 不正な名前をスキップ: %q", id.Name)
			continue
		}
		if e, ok := existing[id]; ok {
			m, err := gallery.ReadManifest(e.Dir)
			if err == nil && immich.SameExpiry(m.ExpiresAt, exp) {
				continue
			}
			fmt.Printf("[sync] 期限変更を検知、再書き出し: %s/%s\n", id.Kind, id.Name)
		} else {
			fmt.Printf("[sync] 新規書き出し: %s/%s\n", id.Kind, id.Name)
		}
		gallery.ExportLink(id.Name, id.Kind)
	}
}

// Refresh は書き出し済みの全リンクを再取得する。
func Refresh() {
	items := gallery.IterExported()
	if len(items) == 0 {
		fmt.Println("再取得対象がありません。")
		return
	}
	for _, e := range items {
		gallery.ExportLink(e.Name, e.Kind)
	}
}

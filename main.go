// dekaicho: Immich の共有リンクを、nginx などで配信する静的ギャラリーとして書き出す。
// Immich / Google フォト風の justified グリッド + ライトボックス UI を生成する。
//
// 使い方:
//
//	dekaicho <slug> [<slug> ...]    # 指定した slug を /s/<slug>/ に書き出す
//	dekaicho --cleanup              # expiresAt を過ぎたディレクトリを削除
//	dekaicho --refresh              # 既に書き出し済みの全リンクを再取得
//	dekaicho --sync                 # Immich DB の有効なリンクを自動書き出し + 期限切れ/削除済みを削除
//
// API キーは不要(Immich の共有ページ自身が使う slug / key 認証をそのまま利用する)。
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"dekaicho/internal/gallery"
	"dekaicho/internal/syncer"
)

func main() {
	doCleanup := flag.Bool("cleanup", false, "期限切れディレクトリを削除")
	doRefresh := flag.Bool("refresh", false, "書き出し済みの全リンクを再取得")
	doSync := flag.Bool("sync", false, "DB の有効なリンクを書き出し、無効なものを削除")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Immich 共有リンクを静的ギャラリーに書き出す\n\n使い方: %s [--cleanup|--refresh|--sync] [slug ...]\n", filepath.Base(os.Args[0]))
		flag.PrintDefaults()
	}
	flag.Parse()
	gallery.Init()
	switch {
	case *doCleanup:
		syncer.Cleanup()
	case *doRefresh:
		syncer.Refresh()
	case *doSync:
		syncer.Sync()
	case flag.NArg() == 0:
		flag.Usage()
		os.Exit(1)
	default:
		ok := true
		for _, s := range flag.Args() {
			ok = gallery.ExportLink(s, "s") && ok
		}
		if !ok {
			os.Exit(1)
		}
	}
}

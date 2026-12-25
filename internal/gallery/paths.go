// Package gallery は共有リンクを静的ギャラリーとしてディスクに書き出す。
package gallery

import (
	"os"
	"path/filepath"

	"dekaicho/internal/logx"
)

var (
	siteRoot   string
	shareRoot  string // slug リンク: /s/<slug>/
	keyRoot    string // slug なしリンク: /share/<key>/
	assetsRoot string
)

// Init は書き出し先を決め、slug リンク用のディレクトリを作る。
func Init() {
	exe, err := os.Executable()
	if err != nil {
		logx.Fatalf("実行ファイルの場所を取得できません: %v", err)
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	siteRoot = filepath.Join(filepath.Dir(exe), "site")
	if v := os.Getenv("DEKAICHO_SITE_ROOT"); v != "" {
		siteRoot = v
	}
	shareRoot = filepath.Join(siteRoot, "s")
	keyRoot = filepath.Join(siteRoot, "share")
	assetsRoot = filepath.Join(siteRoot, "_assets")
	if err := os.MkdirAll(shareRoot, 0o755); err != nil {
		logx.Fatalf("%v", err)
	}
}

func rootFor(kind string) string {
	if kind == "s" {
		return shareRoot
	}
	return keyRoot
}

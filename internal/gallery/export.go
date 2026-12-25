package gallery

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	"dekaicho/internal/immich"
	"dekaicho/internal/logx"
)

// 写真・動画を同時に取得する数
const fetchWorkers = 6

// kind="s": slug リンクを /s/<slug>/ に、kind="share": key リンクを /share/<key>/ に書き出す。
func ExportLink(name, kind string) bool {
	auth := url.Values{"slug": {name}}
	if kind != "s" {
		auth = url.Values{"key": {name}}
	}
	root := rootFor(kind)
	if err := os.MkdirAll(root, 0o755); err != nil {
		logx.Errorf("[%s] ディレクトリ作成失敗: %v", name, err)
		return false
	}
	l, err := immich.FetchSharedLink(auth)
	if err != nil {
		var he *immich.HTTPError
		if errors.As(err, &he) {
			logx.Errorf("[%s] 取得失敗: HTTP %d(slug が無効/期限切れの可能性)", name, he.Code)
		} else {
			logx.Errorf("[%s] Immich に接続できません: %v", name, err)
		}
		return false
	}
	if e := immich.ParseExpires(l.ExpiresAt); e != nil && !e.After(time.Now()) {
		logx.Errorf("[%s] 既に期限切れ(%s)。スキップ。", name, e.Format(time.RFC3339))
		return false
	}
	if l.Password != nil && *l.Password != "" {
		logx.Errorf("[%s] 注意: パスワード保護されたリンクです。静的コピーにはパスワードは引き継がれません。", name)
	}
	if err := writeSharedAssets(); err != nil {
		logx.Errorf("[%s] 共通アセット書き出し失敗: %v", name, err)
		return false
	}
	assets, err := immich.LinkAssets(l)
	if err != nil {
		logx.Errorf("[%s] アルバム取得失敗: %v", name, err)
		return false
	}

	// 公開中のディレクトリを消さずに一時ディレクトリへ書き出し、完成後に差し替える
	// (書き換え中のアクセスが 404 になり、それを Cloudflare がキャッシュするのを防ぐ)
	finalDir := filepath.Join(root, name)
	outDir := filepath.Join(root, ".tmp-"+name)
	os.RemoveAll(outDir)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		logx.Errorf("[%s] 一時ディレクトリ作成失敗: %v", name, err)
		return false
	}

	// 写真・動画を並列取得。並び順は元の index を保つ
	results := make([]*photo, len(assets))
	jobs := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < fetchWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				results[i] = fetchOne(name, outDir, i, assets[i], auth)
			}
		}()
	}
	for i, a := range assets {
		if a.Type == "IMAGE" || a.Type == "VIDEO" {
			jobs <- i
		}
	}
	close(jobs)
	wg.Wait()
	photos := make([]photo, 0, len(assets))
	for _, p := range results {
		if p != nil {
			photos = append(photos, *p)
		}
	}

	page, err := renderHTML(name, l, photos, kind)
	if err == nil {
		err = os.WriteFile(filepath.Join(outDir, "index.html"), []byte(page), 0o644)
	}
	if err == nil {
		m := Manifest{name, kind, l.ID, l.Description, l.ExpiresAt, l.AllowDownload,
			time.Now().UTC().Format(time.RFC3339Nano), len(photos)}
		var b []byte
		b, err = json.MarshalIndent(m, "", "  ")
		if err == nil {
			err = os.WriteFile(filepath.Join(outDir, "manifest.json"), b, 0o644)
		}
	}
	if err != nil {
		logx.Errorf("[%s] 書き出し失敗: %v", name, err)
		return false
	}

	oldDir := filepath.Join(root, ".old-"+name)
	os.RemoveAll(oldDir)
	if _, err := os.Stat(finalDir); err == nil {
		if err := os.Rename(finalDir, oldDir); err != nil {
			logx.Errorf("[%s] 差し替え失敗: %v", name, err)
			return false
		}
	}
	if err := os.Rename(outDir, finalDir); err != nil {
		logx.Errorf("[%s] 差し替え失敗: %v", name, err)
		return false
	}
	os.RemoveAll(oldDir)

	expStr := "無期限"
	if e := immich.ParseExpires(l.ExpiresAt); e != nil {
		expStr = e.Local().Format("2006-01-02 15:04")
	}
	fmt.Printf("[%s] 完了: 画像 %d 枚 / 期限 %s -> %s\n", name, len(photos), expStr, finalDir)
	return true
}

func fetchOne(name, outDir string, i int, a immich.Asset, auth url.Values) *photo {
	thumbName := fmt.Sprintf("%04d_t.webp", i)
	w, h := immich.AssetDimensions(a)
	thumb, err := immich.FetchImage(a.ID, auth, immich.ThumbSize)
	var viewName string
	var view []byte
	if err == nil {
		if a.Type == "VIDEO" {
			viewName = fmt.Sprintf("%04d.mp4", i)
			view, err = immich.FetchVideo(a.ID, auth)
		} else {
			viewName = fmt.Sprintf("%04d.jpg", i)
			view, err = immich.FetchImage(a.ID, auth, immich.ViewSize)
		}
	}
	if err != nil {
		logx.Errorf("[%s] %s の取得失敗: %v", name, a.ID, err)
		return nil
	}
	if err := os.WriteFile(filepath.Join(outDir, thumbName), thumb, 0o644); err != nil {
		logx.Errorf("[%s] %s の保存失敗: %v", name, a.ID, err)
		return nil
	}
	if err := os.WriteFile(filepath.Join(outDir, viewName), view, 0o644); err != nil {
		logx.Errorf("[%s] %s の保存失敗: %v", name, a.ID, err)
		return nil
	}
	n := a.OriginalFileName
	if n == "" {
		n = viewName
	}
	t := a.LocalDateTime
	if t == "" {
		t = a.FileCreatedAt
	}
	return &photo{thumbName, viewName, n, w, h, a.Type == "VIDEO", t}
}

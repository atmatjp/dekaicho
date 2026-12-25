package gallery

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
	"time"

	"dekaicho/assets"
	"dekaicho/internal/immich"
)

type photo struct {
	Thumb string `json:"thumb"`
	View  string `json:"view"`
	Name  string `json:"name"`
	W     int    `json:"w"`
	H     int    `json:"h"`
	Video bool   `json:"video"`
	Time  string `json:"time"` // 撮影ローカル時刻(表示・日付グルーピング用)
}

func shortHash(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])[:8]
}

func writeSharedAssets() error {
	if err := os.MkdirAll(assetsRoot, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(assetsRoot, "gallery.css"), []byte(assets.CSS), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(assetsRoot, "gallery.js"), []byte(assets.JS), 0o644)
}

func jsonNoEscape(v any) (string, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

func renderHTML(name string, l *immich.SharedLink, photos []photo, kind string) (string, error) {
	// アルバム共有はアルバム名を、個別共有は説明文をタイトルにする
	title := name
	if l.Album != nil && l.Album.AlbumName != "" {
		title = l.Album.AlbumName
	} else if l.Description != nil && *l.Description != "" {
		title = *l.Description
	}
	// 自動生成パス(slug なしの /share/<key>)では h1 に何も出さない
	h1Title, pageTitle := title, title
	if kind != "s" {
		h1Title, pageTitle = "", "共有写真"
	}
	expNote := ""
	if e := immich.ParseExpires(l.ExpiresAt); e != nil {
		expNote = "公開期限 " + e.Local().Format("2006-01-02 15:04")
	}
	// 書き出しごとにクエリを変え、Cloudflare/ブラウザに残った古い応答(404 含む)を回避
	ver := time.Now().UTC().Format("060102150405")
	vp := make([]photo, len(photos))
	for i, p := range photos {
		p.Thumb += "?v=" + ver
		p.View += "?v=" + ver
		vp[i] = p
	}
	data := struct {
		Title         string  `json:"title"`
		AllowDownload bool    `json:"allowDownload"`
		ExpiresAt     *string `json:"expiresAt"`
		Photos        []photo `json:"photos"`
	}{title, l.AllowDownload, l.ExpiresAt, vp}
	dataJSON, err := jsonNoEscape(data)
	if err != nil {
		return "", err
	}
	// HTML 埋め込み時に </script> で閉じられないようにエスケープ
	dataJSON = strings.ReplaceAll(dataJSON, "</", `<\/`)
	esc := func(s string) string {
		return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
	}
	// Cloudflare が _assets を長時間キャッシュするため、内容ハッシュを
	// クエリに付けて更新時だけキャッシュを無効化する(index.html は非キャッシュ)
	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="ja">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="robots" content="noindex, nofollow">
<meta name="theme-color" content="#000000">
<title>%s</title>
<link rel="stylesheet" href="/_assets/gallery.css?v=%s">
</head>
<body>
<header class="g-header">
  <h1>%s</h1>
  <div id="g-countdown" class="g-countdown" hidden></div>
  <div class="g-sub"><span>%d 枚</span><span>%s</span></div>
</header>
<main id="g-grid" class="g-grid" aria-label="写真グリッド"></main>
<script>window.GALLERY = %s;</script>
<script src="/_assets/gallery.js?v=%s" defer></script>
</body>
</html>
`, esc(pageTitle), shortHash(assets.CSS), esc(h1Title), len(photos), html.EscapeString(expNote),
		dataJSON, shortHash(assets.JS)), nil
}

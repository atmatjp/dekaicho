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
	"bytes"
	"context"
	"crypto/md5"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	immichBase  = "http://localhost:2283"
	thumbSize   = "thumbnail" // グリッド用の小さいサムネ(WebP)
	viewSize    = "preview"   // ライトボックス用の大きめプレビュー(JPEG)
	httpTimeout = 30 * time.Second
	// 写真・動画を同時に取得する数
	fetchWorkers = 6
)

//go:embed assets/gallery.css
var galleryCSS string

//go:embed assets/gallery.js
var galleryJS string

var (
	siteRoot   string
	shareRoot  string // slug リンク: /s/<slug>/
	keyRoot    string // slug なしリンク: /share/<key>/
	assetsRoot string
	httpClient = &http.Client{Timeout: httpTimeout}
)

func initPaths() {
	exe, err := os.Executable()
	if err != nil {
		fatalf("実行ファイルの場所を取得できません: %v", err)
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
}

func fatalf(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	os.Exit(1)
}

func errf(format string, a ...any) { fmt.Fprintf(os.Stderr, format+"\n", a...) }

/* ---------------- Immich API ---------------- */

type httpError struct{ code int }

func (e *httpError) Error() string { return fmt.Sprintf("HTTP %d", e.code) }

func apiGet(path string, params url.Values) ([]byte, error) {
	req, err := http.NewRequest("GET", immichBase+path+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	return apiDo(req)
}

func apiPost(path string, params url.Values, body any) ([]byte, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest("POST", immichBase+path+"?"+params.Encode(), bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return apiDo(req)
}

func apiDo(req *http.Request) ([]byte, error) {
	req.Header.Set("Accept", "*/*")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		io.Copy(io.Discard, resp.Body)
		return nil, &httpError{resp.StatusCode}
	}
	return io.ReadAll(resp.Body)
}

type exifInfo struct {
	W float64 `json:"exifImageWidth"`
	H float64 `json:"exifImageHeight"`
}

type asset struct {
	ID               string    `json:"id"`
	Type             string    `json:"type"`
	Width            float64   `json:"width"`
	Height           float64   `json:"height"`
	ExifInfo         *exifInfo `json:"exifInfo"`
	OriginalFileName string    `json:"originalFileName"`
	LocalDateTime    string    `json:"localDateTime"`
	FileCreatedAt    string    `json:"fileCreatedAt"`
}

type sharedLink struct {
	ID            string  `json:"id"`
	Key           string  `json:"key"`
	Type          string  `json:"type"`
	Description   *string `json:"description"`
	ExpiresAt     *string `json:"expiresAt"`
	AllowDownload bool    `json:"allowDownload"`
	Password      *string `json:"password"`
	Assets        []asset `json:"assets"`
	Album         *struct {
		ID        string `json:"id"`
		AlbumName string `json:"albumName"`
	} `json:"album"`
}

func fetchSharedLink(auth url.Values) (*sharedLink, error) {
	raw, err := apiGet("/api/shared-links/me", auth)
	if err != nil {
		return nil, err
	}
	var l sharedLink
	return &l, json.Unmarshal(raw, &l)
}

func withParam(v url.Values, k, val string) url.Values {
	n := url.Values{}
	for kk, vv := range v {
		n[kk] = vv
	}
	n.Set(k, val)
	return n
}

func fetchImage(id string, auth url.Values, size string) ([]byte, error) {
	return apiGet("/api/assets/"+id+"/thumbnail", withParam(auth, "size", size))
}

func fetchVideo(id string, auth url.Values) ([]byte, error) {
	return apiGet("/api/assets/"+id+"/video/playback", auth)
}

// 共有リンクの種類に応じて写真・動画の一覧を返す。
// INDIVIDUAL は top-level の assets、ALBUM はアルバムを別途取得して展開する。
func linkAssets(l *sharedLink) ([]asset, error) {
	if l.Type == "ALBUM" && l.Album != nil {
		raw, err := apiGet("/api/albums/"+l.Album.ID, url.Values{"key": {l.Key}})
		if err != nil {
			return nil, err
		}
		var album struct {
			Assets     []asset `json:"assets"`
			AssetCount int     `json:"assetCount"`
			Order      string  `json:"order"`
		}
		if err := json.Unmarshal(raw, &album); err != nil {
			return nil, err
		}
		if len(album.Assets) > 0 || album.AssetCount == 0 { // Immich v2 まで
			return album.Assets, nil
		}
		return searchAlbumAssets(l, album.Order)
	}
	return l.Assets, nil
}

// Immich v3 以降はアルバムの応答に写真一覧が含まれないため、検索 API から取得する。
func searchAlbumAssets(l *sharedLink, order string) ([]asset, error) {
	if order == "" {
		order = "desc"
	}
	var all []asset
	body := map[string]any{"albumIds": []string{l.Album.ID}, "order": order, "size": 1000, "withExif": true}
	for {
		raw, err := apiPost("/api/search/metadata", url.Values{"key": {l.Key}}, body)
		if err != nil {
			return nil, err
		}
		var res struct {
			Assets struct {
				Items      []asset `json:"items"`
				NextPage   *string `json:"nextPage"`
				NextCursor *string `json:"nextCursor"`
			} `json:"assets"`
		}
		if err := json.Unmarshal(raw, &res); err != nil {
			return nil, err
		}
		all = append(all, res.Assets.Items...)
		if len(res.Assets.Items) == 0 {
			return all, nil
		}
		if c := res.Assets.NextCursor; c != nil && *c != "" { // v4 以降
			body["cursor"] = *c
		} else if p := res.Assets.NextPage; p != nil && *p != "" { // v3
			n, err := strconv.Atoi(*p)
			if err != nil {
				return nil, err
			}
			body["page"] = n
		} else {
			return all, nil
		}
	}
}

func parseExpires(s *string) *time.Time {
	if s == nil || *s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, *s)
	if err != nil {
		return nil
	}
	return &t
}

func sameExpiry(a, b *string) bool {
	ta, tb := parseExpires(a), parseExpires(b)
	if ta == nil || tb == nil {
		return ta == nil && tb == nil
	}
	return ta.Equal(*tb)
}

// 表示向きの幅・高さ。トップレベル width/height を優先し、EXIF を fallback。
func assetDimensions(a asset) (int, int) {
	w, h := a.Width, a.Height
	if w == 0 || h == 0 {
		if a.ExifInfo != nil {
			w, h = a.ExifInfo.W, a.ExifInfo.H
		}
	}
	if w == 0 || h == 0 {
		return 3, 2
	}
	return int(w), int(h)
}

/* ---------------- 書き出し ---------------- */

type photo struct {
	Thumb string `json:"thumb"`
	View  string `json:"view"`
	Name  string `json:"name"`
	W     int    `json:"w"`
	H     int    `json:"h"`
	Video bool   `json:"video"`
	Time  string `json:"time"` // 撮影ローカル時刻(表示・日付グルーピング用)
}

type manifest struct {
	Slug          string  `json:"slug"`
	Kind          string  `json:"kind"`
	ID            string  `json:"id"`
	Description   *string `json:"description"`
	ExpiresAt     *string `json:"expiresAt"`
	AllowDownload bool    `json:"allowDownload"`
	ExportedAt    string  `json:"exportedAt"`
	ImageCount    int     `json:"imageCount"`
}

func shortHash(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])[:8]
}

func writeSharedAssets() error {
	if err := os.MkdirAll(assetsRoot, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(assetsRoot, "gallery.css"), []byte(galleryCSS), 0o644); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(assetsRoot, "gallery.js"), []byte(galleryJS), 0o644)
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

func renderHTML(name string, l *sharedLink, photos []photo, kind string) (string, error) {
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
	if e := parseExpires(l.ExpiresAt); e != nil {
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
`, esc(pageTitle), shortHash(galleryCSS), esc(h1Title), len(photos), html.EscapeString(expNote),
		dataJSON, shortHash(galleryJS)), nil
}

func rootFor(kind string) string {
	if kind == "s" {
		return shareRoot
	}
	return keyRoot
}

// kind="s": slug リンクを /s/<slug>/ に、kind="share": key リンクを /share/<key>/ に書き出す。
func exportLink(name, kind string) bool {
	auth := url.Values{"slug": {name}}
	if kind != "s" {
		auth = url.Values{"key": {name}}
	}
	root := rootFor(kind)
	if err := os.MkdirAll(root, 0o755); err != nil {
		errf("[%s] ディレクトリ作成失敗: %v", name, err)
		return false
	}
	l, err := fetchSharedLink(auth)
	if err != nil {
		var he *httpError
		if errors.As(err, &he) {
			errf("[%s] 取得失敗: HTTP %d(slug が無効/期限切れの可能性)", name, he.code)
		} else {
			errf("[%s] Immich に接続できません: %v", name, err)
		}
		return false
	}
	if e := parseExpires(l.ExpiresAt); e != nil && !e.After(time.Now()) {
		errf("[%s] 既に期限切れ(%s)。スキップ。", name, e.Format(time.RFC3339))
		return false
	}
	if l.Password != nil && *l.Password != "" {
		errf("[%s] 注意: パスワード保護されたリンクです。静的コピーにはパスワードは引き継がれません。", name)
	}
	if err := writeSharedAssets(); err != nil {
		errf("[%s] 共通アセット書き出し失敗: %v", name, err)
		return false
	}
	assets, err := linkAssets(l)
	if err != nil {
		errf("[%s] アルバム取得失敗: %v", name, err)
		return false
	}

	// 公開中のディレクトリを消さずに一時ディレクトリへ書き出し、完成後に差し替える
	// (書き換え中のアクセスが 404 になり、それを Cloudflare がキャッシュするのを防ぐ)
	finalDir := filepath.Join(root, name)
	outDir := filepath.Join(root, ".tmp-"+name)
	os.RemoveAll(outDir)
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		errf("[%s] 一時ディレクトリ作成失敗: %v", name, err)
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
		m := manifest{name, kind, l.ID, l.Description, l.ExpiresAt, l.AllowDownload,
			time.Now().UTC().Format(time.RFC3339Nano), len(photos)}
		var b []byte
		b, err = json.MarshalIndent(m, "", "  ")
		if err == nil {
			err = os.WriteFile(filepath.Join(outDir, "manifest.json"), b, 0o644)
		}
	}
	if err != nil {
		errf("[%s] 書き出し失敗: %v", name, err)
		return false
	}

	oldDir := filepath.Join(root, ".old-"+name)
	os.RemoveAll(oldDir)
	if _, err := os.Stat(finalDir); err == nil {
		if err := os.Rename(finalDir, oldDir); err != nil {
			errf("[%s] 差し替え失敗: %v", name, err)
			return false
		}
	}
	if err := os.Rename(outDir, finalDir); err != nil {
		errf("[%s] 差し替え失敗: %v", name, err)
		return false
	}
	os.RemoveAll(oldDir)

	expStr := "無期限"
	if e := parseExpires(l.ExpiresAt); e != nil {
		expStr = e.Local().Format("2006-01-02 15:04")
	}
	fmt.Printf("[%s] 完了: 画像 %d 枚 / 期限 %s -> %s\n", name, len(photos), expStr, finalDir)
	return true
}

func fetchOne(name, outDir string, i int, a asset, auth url.Values) *photo {
	thumbName := fmt.Sprintf("%04d_t.webp", i)
	w, h := assetDimensions(a)
	thumb, err := fetchImage(a.ID, auth, thumbSize)
	var viewName string
	var view []byte
	if err == nil {
		if a.Type == "VIDEO" {
			viewName = fmt.Sprintf("%04d.mp4", i)
			view, err = fetchVideo(a.ID, auth)
		} else {
			viewName = fmt.Sprintf("%04d.jpg", i)
			view, err = fetchImage(a.ID, auth, viewSize)
		}
	}
	if err != nil {
		errf("[%s] %s の取得失敗: %v", name, a.ID, err)
		return nil
	}
	if err := os.WriteFile(filepath.Join(outDir, thumbName), thumb, 0o644); err != nil {
		errf("[%s] %s の保存失敗: %v", name, a.ID, err)
		return nil
	}
	if err := os.WriteFile(filepath.Join(outDir, viewName), view, 0o644); err != nil {
		errf("[%s] %s の保存失敗: %v", name, a.ID, err)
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

/* ---------------- 同期・削除 ---------------- */

type exported struct {
	kind, name, dir string
}

// 書き出し済みディレクトリを列挙する。
func iterExported(kinds ...string) []exported {
	if len(kinds) == 0 {
		kinds = []string{"s", "share"}
	}
	var out []exported
	for _, k := range kinds {
		entries, err := os.ReadDir(rootFor(k))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			d := filepath.Join(rootFor(k), e.Name())
			if _, err := os.Stat(filepath.Join(d, "manifest.json")); err == nil {
				out = append(out, exported{k, e.Name(), d})
			}
		}
	}
	return out
}

func readManifest(dir string) (*manifest, error) {
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, err
	}
	var m manifest
	return &m, json.Unmarshal(b, &m)
}

func cleanup() {
	removed := 0
	for _, e := range iterExported() {
		m, err := readManifest(e.dir)
		if err != nil {
			continue
		}
		exp := parseExpires(m.ExpiresAt)
		if exp != nil && !exp.After(time.Now()) {
			os.RemoveAll(e.dir)
			removed++
			fmt.Printf("[cleanup] 期限切れを削除: %s/%s(%s)\n", e.kind, e.name, *m.ExpiresAt)
		}
	}
	fmt.Printf("[cleanup] %d 件削除\n", removed)
}

func psql(sql string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "docker", "exec", "immich_postgres", "psql", "-U", "postgres", "-d", "immich",
		"-At", "-F", "\t", "-c", sql)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

// Immich の URL と同じ base64url 形式の key
const keySQL = `rtrim(translate(replace(encode(key, 'base64'), E'\n', ''), '+/', '-_'), '=')`

// 公開対象の条件。slug 付きリンクは常に対象。
// slug なしリンクは、環境変数 DEKAICHO_KEY_LINKS_SINCE(RFC 3339)を指定するとその時刻以降に
// 作成されたものだけを対象にする(導入前からある古いリンクを勝手に公開しないため)。未指定なら全て対象。
func targetSQL() string {
	since := strings.TrimSpace(os.Getenv("DEKAICHO_KEY_LINKS_SINCE"))
	if since == "" {
		return "true"
	}
	t, err := time.Parse(time.RFC3339, since)
	if err != nil {
		fatalf("DEKAICHO_KEY_LINKS_SINCE の形式が不正です(例: 2026-01-01T00:00:00Z): %v", err)
	}
	return `((slug is not null and slug <> '') or "createdAt" >= '` + t.UTC().Format(time.RFC3339) + `')`
}

type linkID struct{ kind, name string }

// 公開対象の有効な共有リンクを返す。パスワード付きリンクは静的コピーで保護できないため対象外。
func activeLinks() (map[linkID]*string, error) {
	sql := `select case when slug is not null and slug <> '' then 's' else 'share' end, ` +
		`coalesce(nullif(slug, ''), ` + keySQL + `), ` +
		`coalesce(to_char("expiresAt" at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'), '') ` +
		`from shared_link where ` + targetSQL() + ` and (password is null or password = '') ` +
		`and ("expiresAt" is null or "expiresAt" > now())`
	out, err := psql(sql)
	if err != nil {
		return nil, err
	}
	res := map[linkID]*string{}
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		f := strings.SplitN(line, "\t", 3)
		if len(f) != 3 {
			continue
		}
		var exp *string
		if f[2] != "" {
			v := f[2]
			exp = &v
		}
		res[linkID{f[0], f[1]}] = exp
	}
	return res, nil
}

// 期限切れの公開対象リンクを Immich から削除する。
// Immich は期限切れリンクを残し続け、slug の一意制約で同じ slug を再作成できなくなるため。
// (削除されるのはリンクとリンク-写真の対応のみで、写真自体は消えない)
func purgeExpiredLinks() error {
	sql := `delete from shared_link where ` + targetSQL() + ` ` +
		`and "expiresAt" is not null and "expiresAt" <= now() ` +
		`returning coalesce(nullif(slug, ''), 'key:' || left(` + keySQL + `, 8))`
	out, err := psql(sql)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "DELETE") {
			fmt.Printf("[sync] Immich の期限切れリンクを削除: %s\n", line)
		}
	}
	return nil
}

// 有効なリンクを書き出し、期限切れ・削除済みのディレクトリを消す。
func syncAll() {
	active, err := activeLinks()
	if err != nil { // DB に届かないときは期限ベースの削除だけ行う(誤って全消ししない)
		errf("[sync] DB 取得失敗、cleanup のみ実行: %v", err)
		cleanup()
		return
	}
	if err := purgeExpiredLinks(); err != nil {
		errf("[sync] 期限切れリンクの削除に失敗: %v", err)
	}
	existing := map[linkID]exported{}
	for _, e := range iterExported() {
		existing[linkID{e.kind, e.name}] = e
	}
	for id, e := range existing {
		if _, ok := active[id]; !ok {
			os.RemoveAll(e.dir)
			fmt.Printf("[sync] 無効/期限切れのため削除: %s/%s\n", id.kind, id.name)
		}
	}
	for id, exp := range active {
		if id.name == "" || strings.Contains(id.name, "/") || strings.HasPrefix(id.name, ".") {
			errf("[sync] 不正な名前をスキップ: %q", id.name)
			continue
		}
		if e, ok := existing[id]; ok {
			m, err := readManifest(e.dir)
			if err == nil && sameExpiry(m.ExpiresAt, exp) {
				continue
			}
			fmt.Printf("[sync] 期限変更を検知、再書き出し: %s/%s\n", id.kind, id.name)
		} else {
			fmt.Printf("[sync] 新規書き出し: %s/%s\n", id.kind, id.name)
		}
		exportLink(id.name, id.kind)
	}
}

func refresh() {
	items := iterExported()
	if len(items) == 0 {
		fmt.Println("再取得対象がありません。")
		return
	}
	for _, e := range items {
		exportLink(e.name, e.kind)
	}
}

func main() {
	doCleanup := flag.Bool("cleanup", false, "期限切れディレクトリを削除")
	doRefresh := flag.Bool("refresh", false, "書き出し済みの全リンクを再取得")
	doSync := flag.Bool("sync", false, "DB の有効なリンクを書き出し、無効なものを削除")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Immich 共有リンクを静的ギャラリーに書き出す\n\n使い方: %s [--cleanup|--refresh|--sync] [slug ...]\n", filepath.Base(os.Args[0]))
		flag.PrintDefaults()
	}
	flag.Parse()
	initPaths()
	if err := os.MkdirAll(shareRoot, 0o755); err != nil {
		fatalf("%v", err)
	}
	switch {
	case *doCleanup:
		cleanup()
	case *doRefresh:
		refresh()
	case *doSync:
		syncAll()
	case flag.NArg() == 0:
		flag.Usage()
		os.Exit(1)
	default:
		ok := true
		for _, s := range flag.Args() {
			ok = exportLink(s, "s") && ok
		}
		if !ok {
			os.Exit(1)
		}
	}
}

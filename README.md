# dekaicho

Immich の共有リンクを、公開用の静的ギャラリーとして書き出すツール。
Immich 本体を外部に公開せずに、共有したいアルバム・写真だけを公開用ドメイン(以下の例では `https://gallery.example.com`)で見せる。

- slug 付きリンク → `/s/<slug>/`
- slug なしリンク → `/share/<key>/`(h1 は空、タブ名は「共有写真」)
- 期限が切れたら公開ページと Immich 側のリンクを自動削除
- 期限までの秒読みカウントダウン、justified グリッド、ライトボックス(ホイール/ピンチで拡縮)

## 仕組み

```
Immich (API + PostgreSQL)
  │  毎分 `dekaicho --sync`(systemd timer)
  ▼
site/  … HTML / サムネ(WebP) / プレビュー(JPEG) / 動画(MP4) の静的ファイル
  │
  ▼
nginx コンテナ「dekaicho」 → Cloudflare Tunnel など → https://gallery.example.com
```

- API キーは不要。Immich の共有ページ自身が使う slug / key 認証で取得する。
- 公開対象のリンクは Immich の DB を `docker exec immich_postgres psql` で直接読んで探す。
- パスワード付きリンクは静的コピーで保護できないため公開しない。
- slug なしリンクは、環境変数 `DEKAICHO_KEY_LINKS_SINCE`(RFC 3339)を指定するとその時刻以降に作られたものだけ公開する。導入前からある古いリンクを公開したくない場合に使う。
- Immich の「外部ドメイン」(管理 → 設定 → サーバー設定)を公開用ドメインにすると、Immich で表示されるリンクがそのまま公開 URL になる。

## 構成

| パス | 内容 |
|---|---|
| `main.go` | コマンドの入口(Go、標準ライブラリのみ) |
| `internal/immich/` | Immich の API と DB から共有リンク・写真を取得 |
| `internal/gallery/` | HTML と画像の書き出し、書き出し済みの管理 |
| `internal/syncer/` | `--sync` / `--refresh` / `--cleanup` の処理 |
| `internal/logx/` | エラーメッセージの出力 |
| `assets/` | 閲覧 UI(`gallery.css`, `gallery.js`)。`go:embed` でバイナリに埋め込まれる |
| `deploy/compose.yml` | nginx コンテナ定義 |
| `deploy/nginx.conf` | 配信設定(キャッシュ制御・bot 避け・レート制限) |
| `deploy/systemd/` | 毎分 `--sync` を実行する service / timer |

## 使い方

```sh
dekaicho --sync       # 有効なリンクを書き出し、期限切れ・削除済みを消す(timer が毎分実行)
dekaicho --refresh    # 書き出し済みの全リンクを書き出し直す(UI を変えたとき)
dekaicho --cleanup    # 期限切れディレクトリだけ消す
dekaicho <slug> ...   # 指定 slug を書き出す
```

書き出し先は実行ファイルと同じ場所の `site/`。環境変数 `DEKAICHO_SITE_ROOT` で変更できる。

## ビルド

配信サーバー(Linux x86_64)向けの静的バイナリを作る。

```sh
# Go がある環境(Windows の PowerShell なら $env:GOOS="linux"; $env:GOARCH="amd64"; $env:CGO_ENABLED="0")
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o dekaicho .

# サーバー上で Go を入れずにビルドする場合(Docker を使用)
docker run --rm -v $PWD:/src -w /src -e CGO_ENABLED=0 golang:alpine \
  go build -trimpath -ldflags="-s -w" -o dekaicho .
```

## デプロイ

配信サーバー上の配置(`~/dekaicho/`)。以下の `<server>` は SSH の接続先(ホスト名や `user@host`)に置き換える。

```
dekaicho         ← ビルドしたバイナリ
compose.yml      ← deploy/compose.yml
nginx.conf       ← deploy/nginx.conf
site/            ← 書き出し先(自動生成)
```

```sh
scp dekaicho <server>:dekaicho/dekaicho
ssh <server> 'cd ~/dekaicho && ./dekaicho --refresh'   # UI を変えた場合

# nginx 設定を変えた場合
scp deploy/nginx.conf <server>:dekaicho/nginx.conf
ssh <server> 'docker exec dekaicho nginx -t && docker exec dekaicho nginx -s reload'

# systemd(初回のみ)
sudo cp deploy/systemd/dekaicho.* /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now dekaicho.timer
```

## 注意

- Cloudflare は 404 も長時間キャッシュするため、nginx でエラー応答に `no-store` を付けている。
  書き出しは一時ディレクトリ → rename で差し替え、メディア URL には `?v=<書き出し時刻>` を付ける。
- nginx の bot 避けは UA で判定するため、curl で確認するときはブラウザの UA を付けないと 403 になる。

package immich

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"dekaicho/internal/logx"
)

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
		logx.Fatalf("DEKAICHO_KEY_LINKS_SINCE の形式が不正です(例: 2026-01-01T00:00:00Z): %v", err)
	}
	return `((slug is not null and slug <> '') or "createdAt" >= '` + t.UTC().Format(time.RFC3339) + `')`
}

type LinkID struct{ Kind, Name string }

// 公開対象の有効な共有リンクを返す。パスワード付きリンクは静的コピーで保護できないため対象外。
func ActiveLinks() (map[LinkID]*string, error) {
	sql := `select case when slug is not null and slug <> '' then 's' else 'share' end, ` +
		`coalesce(nullif(slug, ''), ` + keySQL + `), ` +
		`coalesce(to_char("expiresAt" at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'), '') ` +
		`from shared_link where ` + targetSQL() + ` and (password is null or password = '') ` +
		`and ("expiresAt" is null or "expiresAt" > now())`
	out, err := psql(sql)
	if err != nil {
		return nil, err
	}
	res := map[LinkID]*string{}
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
		res[LinkID{f[0], f[1]}] = exp
	}
	return res, nil
}

// 期限切れの公開対象リンクを Immich から削除する。
// Immich は期限切れリンクを残し続け、slug の一意制約で同じ slug を再作成できなくなるため。
// (削除されるのはリンクとリンク-写真の対応のみで、写真自体は消えない)
func PurgeExpiredLinks() error {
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

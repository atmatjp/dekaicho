package gallery

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

type Manifest struct {
	Slug          string  `json:"slug"`
	Kind          string  `json:"kind"`
	ID            string  `json:"id"`
	Description   *string `json:"description"`
	ExpiresAt     *string `json:"expiresAt"`
	AllowDownload bool    `json:"allowDownload"`
	ExportedAt    string  `json:"exportedAt"`
	ImageCount    int     `json:"imageCount"`
}

func ReadManifest(dir string) (*Manifest, error) {
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, err
	}
	var m Manifest
	return &m, json.Unmarshal(b, &m)
}

type Exported struct {
	Kind, Name, Dir string
}

// 書き出し済みディレクトリを列挙する。
func IterExported(kinds ...string) []Exported {
	if len(kinds) == 0 {
		kinds = []string{"s", "share"}
	}
	var out []Exported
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
				out = append(out, Exported{k, e.Name(), d})
			}
		}
	}
	return out
}

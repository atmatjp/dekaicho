package immich

import (
	"encoding/json"
	"net/url"
	"strconv"
	"time"
)

type ExifInfo struct {
	W float64 `json:"exifImageWidth"`
	H float64 `json:"exifImageHeight"`
}

type Asset struct {
	ID               string    `json:"id"`
	Type             string    `json:"type"`
	Width            float64   `json:"width"`
	Height           float64   `json:"height"`
	ExifInfo         *ExifInfo `json:"exifInfo"`
	OriginalFileName string    `json:"originalFileName"`
	LocalDateTime    string    `json:"localDateTime"`
	FileCreatedAt    string    `json:"fileCreatedAt"`
}

type SharedLink struct {
	ID            string  `json:"id"`
	Key           string  `json:"key"`
	Type          string  `json:"type"`
	Description   *string `json:"description"`
	ExpiresAt     *string `json:"expiresAt"`
	AllowDownload bool    `json:"allowDownload"`
	Password      *string `json:"password"`
	Assets        []Asset `json:"assets"`
	Album         *struct {
		ID        string `json:"id"`
		AlbumName string `json:"albumName"`
	} `json:"album"`
}

func FetchSharedLink(auth url.Values) (*SharedLink, error) {
	raw, err := apiGet("/api/shared-links/me", auth)
	if err != nil {
		return nil, err
	}
	var l SharedLink
	return &l, json.Unmarshal(raw, &l)
}

// 共有リンクの種類に応じて写真・動画の一覧を返す。
// INDIVIDUAL は top-level の assets、ALBUM はアルバムを別途取得して展開する。
func LinkAssets(l *SharedLink) ([]Asset, error) {
	if l.Type == "ALBUM" && l.Album != nil {
		raw, err := apiGet("/api/albums/"+l.Album.ID, url.Values{"key": {l.Key}})
		if err != nil {
			return nil, err
		}
		var album struct {
			Assets     []Asset `json:"assets"`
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
func searchAlbumAssets(l *SharedLink, order string) ([]Asset, error) {
	if order == "" {
		order = "desc"
	}
	var all []Asset
	body := map[string]any{"albumIds": []string{l.Album.ID}, "order": order, "size": 1000, "withExif": true}
	for {
		raw, err := apiPost("/api/search/metadata", url.Values{"key": {l.Key}}, body)
		if err != nil {
			return nil, err
		}
		var res struct {
			Assets struct {
				Items      []Asset `json:"items"`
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

func ParseExpires(s *string) *time.Time {
	if s == nil || *s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, *s)
	if err != nil {
		return nil
	}
	return &t
}

func SameExpiry(a, b *string) bool {
	ta, tb := ParseExpires(a), ParseExpires(b)
	if ta == nil || tb == nil {
		return ta == nil && tb == nil
	}
	return ta.Equal(*tb)
}

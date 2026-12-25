package immich

import "net/url"

const (
	ThumbSize = "thumbnail" // グリッド用の小さいサムネ(WebP)
	ViewSize  = "preview"   // ライトボックス用の大きめプレビュー(JPEG)
)

func FetchImage(id string, auth url.Values, size string) ([]byte, error) {
	return apiGet("/api/assets/"+id+"/thumbnail", withParam(auth, "size", size))
}

func FetchVideo(id string, auth url.Values) ([]byte, error) {
	return apiGet("/api/assets/"+id+"/video/playback", auth)
}

// 表示向きの幅・高さ。トップレベル width/height を優先し、EXIF を fallback。
func AssetDimensions(a Asset) (int, int) {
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

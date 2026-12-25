// Package immich は Immich の API と DB から共有リンクの情報を取得する。
package immich

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
	baseURL     = "http://localhost:2283"
	httpTimeout = 30 * time.Second
)

var httpClient = &http.Client{Timeout: httpTimeout}

type HTTPError struct{ Code int }

func (e *HTTPError) Error() string { return fmt.Sprintf("HTTP %d", e.Code) }

func apiGet(path string, params url.Values) ([]byte, error) {
	req, err := http.NewRequest("GET", baseURL+path+"?"+params.Encode(), nil)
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
	req, err := http.NewRequest("POST", baseURL+path+"?"+params.Encode(), bytes.NewReader(b))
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
		return nil, &HTTPError{resp.StatusCode}
	}
	return io.ReadAll(resp.Body)
}

func withParam(v url.Values, k, val string) url.Values {
	n := url.Values{}
	for kk, vv := range v {
		n[kk] = vv
	}
	n.Set(k, val)
	return n
}

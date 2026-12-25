// Package assets はギャラリーページ用の CSS / JS をバイナリに埋め込む。
package assets

import _ "embed"

//go:embed gallery.css
var CSS string

//go:embed gallery.js
var JS string

// Package assets は、生成する HTML に埋め込むブラウザ側のファイル（CSS と JavaScript）を持つ。
package assets

import _ "embed"

//go:embed style.css
var StyleCSS string

//go:embed client.js
var ClientJS string

//go:embed review.js
var ReviewJS string

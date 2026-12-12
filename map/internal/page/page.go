// Package page holds the map's page as embedded files, so the server is one binary and loads
// nothing from anywhere else.
package page

import "embed"

// Files are index.html, map.css, layout.js, live.js and map.js.
//
//go:embed index.html map.css layout.js live.js map.js
var Files embed.FS

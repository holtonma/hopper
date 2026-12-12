// Package page holds the map's page as embedded files, so the server is one binary and loads
// nothing from anywhere else.
package page

import "embed"

// Files are index.html, map.css and map.js.
//
//go:embed index.html map.css map.js
var Files embed.FS

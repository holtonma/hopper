// Package page holds the map's two pages as embedded files, so the server is one binary and they load
// nothing from anywhere else.
package page

import "embed"

// Files are index.html with layout.js, live.js and map.js, reports.html with report.js and reports.js, and what
// both use: map.css and dom.js.
//
//go:embed index.html reports.html map.css dom.js layout.js live.js map.js report.js reports.js
var Files embed.FS

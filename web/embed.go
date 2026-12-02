// Package web holds the UI files. cupboard serve embeds them, so the page needs no network.
package web

import "embed"

//go:embed index.html app.js style.css
var Files embed.FS

// Package assets holds the icon that cupboard install-shortcut gives the Windows shortcut.
package assets

import _ "embed"

// Icon is logo.ico, made from logo.png at 16 to 256 pixels.
//
//go:embed logo.ico
var Icon []byte

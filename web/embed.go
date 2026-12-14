// Package web holds the inspector's single-file UI, embedded in the binary.
package web

import _ "embed"

// IndexHTML is the inspector page served by `ob serve` at /.
//
//go:embed index.html
var IndexHTML []byte

// ChatHTML is the plain chat page served at /chat.
//
//go:embed chat.html
var ChatHTML []byte

// UICSS and UIJS are the design system both pages share, served under /assets/.
//
//go:embed ui.css
var UICSS []byte

//go:embed ui.js
var UIJS []byte

// Package ui embeds the zero-dependency Kenya Tax Compliance Studio web interface.
package ui

import "embed"

//go:embed index.html
var Files embed.FS

// Package web embeds the built SPA. dist/ holds only a tracked .gitkeep on a fresh
// clone so this compiles; `npm run build` (or the Docker web stage) fills it.
package web

import "embed"

//go:embed all:dist
var Dist embed.FS

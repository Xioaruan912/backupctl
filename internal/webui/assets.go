package webui

import "embed"

// Assets are compiled into the Go binary; Node is only a build dependency.
//
//go:embed dist
var Assets embed.FS

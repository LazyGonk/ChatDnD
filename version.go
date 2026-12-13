package main

import "strings"

// version is the application version. Override it at build time with:
//
//	go build -ldflags "-X main.version=1.2.3" .
//
// Tags build with the tag name in CI; the source default is the current
// release version.
var version = "0.0.1"

func versionLabel() string {
	v := strings.TrimSpace(version)
	if v == "" {
		v = "dev"
	}
	return "ChatDnD v" + v
}

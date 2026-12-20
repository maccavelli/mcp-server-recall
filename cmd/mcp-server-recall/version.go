// Package main provides functionality for the main subsystem.
package main

import (
	"strings"

	"github.com/maccavelli/go-selfupdate-lib/buildinfo"
)

// Version is the binary's version without its optional leading v. It is the
// version the release build stamps into the go-selfupdate-lib buildinfo
// package; a binary built outside the release pipeline reports whatever
// buildinfo resolves to ("dev" or the module's version), so a local build can
// never be mistaken for a release.
var Version = strings.TrimPrefix(buildinfo.Identity().Current(), "v")

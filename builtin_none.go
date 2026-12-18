//go:build !builtin

package main

import "io/fs"

// Without -tags builtin no pack is compiled in; see findPack.
func builtinPack() fs.FS { return nil }

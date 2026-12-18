//go:build builtin

package main

import (
	"embed"
	"io/fs"
)

// Built with -tags builtin, the pack in sprites/ is compiled into the
// program, which then needs no files beside it. The art itself is not in
// the repository, so this only builds where sprites/ has been filled in.
//
//go:embed sprites
var builtinFiles embed.FS

func builtinPack() fs.FS {
	sub, err := fs.Sub(builtinFiles, "sprites")
	if err != nil {
		panic(err) // cannot happen: the embed above guarantees the folder
	}
	return sub
}

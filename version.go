package main

import "runtime/debug"

// version can be set at build time with -ldflags "-X main.version=v1.2.3".
// Otherwise it comes from the build info: the module version for
// go install ...@vX.Y.Z, or the tagged commit for go build in a checkout.
var version string

func versionString() string {
	if version != "" {
		return version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	if v := info.Main.Version; v != "" && v != "(devel)" {
		return v
	}
	var rev, dirty string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				dirty = "+dirty"
			}
		}
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if rev != "" {
		return "devel " + rev + dirty
	}
	return "devel"
}

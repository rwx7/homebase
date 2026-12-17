package cmd

import "runtime/debug"

// version is the module version the Go toolchain stamps into the binary: builds
// from a tagged commit carry e.g. v0.1.0 — CI releases and local tagged builds
// alike — and untagged ones report "(devel)". Cobra prints it via --version;
// `homebase info` shows it for bug reports.
var version = resolveVersion()

func resolveVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return "(devel)"
	}
	return info.Main.Version
}

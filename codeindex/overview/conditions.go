package overview

import (
	"path"
	"strings"
)

// FilenamePlatformVersion pins recognition independently of the indexing host.
// These names match Go 1.26 internal/syslist KnownOS/KnownArch, including retired
// targets because their filename constraints remain meaningful. They are names,
// not a claim that this indexer or the installed compiler supports those targets.
const FilenamePlatformVersion = "go1.26-known-platforms-v1"
const knownOS = " aix android darwin dragonfly freebsd hurd illumos ios js linux nacl netbsd openbsd plan9 solaris wasip1 windows zos "
const knownArch = " 386 amd64 amd64p32 arm armbe arm64 arm64be loong64 mips mipsle mips64 mips64le mips64p32 mips64p32le ppc ppc64 ppc64le riscv riscv64 s390 s390x sparc sparc64 wasm "

// filenameBuildTags follows Go's suffix recognition, without evaluating tags or
// consulting GOOS/GOARCH. For example linux is a tag, not GOOS equality: Android
// builds can also satisfy it. Unknown suffixes such as unix are not platforms.
func filenameBuildTags(filename string) string {
	base := path.Base(filename)
	if !strings.HasSuffix(base, ".go") || strings.HasPrefix(base, ".") || strings.HasPrefix(base, "_") {
		return ""
	}
	name, _, _ := strings.Cut(base, ".")
	_, suffix, ok := strings.Cut(name, "_")
	if !ok {
		return ""
	}
	parts := strings.Split(suffix, "_")
	if parts[len(parts)-1] == "test" {
		parts = parts[:len(parts)-1]
	}
	n := len(parts)
	if n == 0 {
		return ""
	}
	isOS := func(s string) bool { return s != "" && strings.Contains(knownOS, " "+s+" ") }
	isArch := func(s string) bool { return s != "" && strings.Contains(knownArch, " "+s+" ") }
	if n >= 2 && isOS(parts[n-2]) && isArch(parts[n-1]) {
		return parts[n-2] + " && " + parts[n-1]
	}
	if isOS(parts[n-1]) || isArch(parts[n-1]) {
		return parts[n-1]
	}
	return ""
}

// entryRole is explicitly a path heuristic. Unrecognized paths never imply a
// primary/product role. Test helpers take precedence over example directories.
func entryRole(filename string) string {
	p := "/" + filename + "/"
	if strings.HasSuffix(filename, "_test.go") || strings.Contains(p, "/e2e/fixtures/") || strings.Contains(p, "/tests/") || strings.Contains(p, "/test/") {
		return "test-helper"
	}
	if strings.Contains(p, "/examples/") || strings.Contains(p, "/example/") {
		return "example"
	}
	return "unknown"
}
func joinConditions(parts ...string) string {
	var nonempty []string
	for _, s := range parts {
		if s != "" {
			nonempty = append(nonempty, s)
		}
	}
	return strings.Join(nonempty, "; ")
}

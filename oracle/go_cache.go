package oracle

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var (
	missingGoArtifact = regexp.MustCompile(`[/\\][0-9a-f]{2}[/\\][0-9a-f]{64}-[ad]: (no such file or directory|The system cannot find the file specified)`)
	missingGoPackage  = regexp.MustCompile(`package ([a-zA-Z0-9_./]+) is not in std \(([^)\n]+)\)`)
)

// IsGoCacheFailure recognizes a disappearing Go cache entry, including
// diagnostics saved in a work checkpoint. An unknown import, a missing
// toolchain or an ordinary compiler error needs a different response.
func IsGoCacheFailure(message string) bool {
	if strings.Contains(message, "open ") && missingGoArtifact.MatchString(message) {
		return true
	}
	if !strings.Contains(message, " is not in std (") || runtime.GOROOT() == "" {
		return false
	}
	for _, match := range missingGoPackage.FindAllStringSubmatch(message, -1) {
		pkg := filepath.FromSlash(match[1])
		if !filepath.IsLocal(pkg) || filepath.Clean(pkg) != pkg {
			continue
		}
		// A concurrent cache cleanup can make go list report an installed
		// standard package as missing. Only check our own toolchain tree.
		dir := filepath.Join(runtime.GOROOT(), "src", pkg)
		if match[2] == dir {
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				return true
			}
		}
	}
	return false
}

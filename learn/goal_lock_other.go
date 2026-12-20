//go:build !darwin && !linux && !dragonfly && !freebsd && !netbsd && !openbsd

package learn

import "github.com/wallyqs/boundaries.dev/manifest"

func WorkerActive(*manifest.Manifest) (active, known bool) { return false, false }

func lockProjectFile(*manifest.Manifest, string) (func(), error) {
	return func() {}, nil
}

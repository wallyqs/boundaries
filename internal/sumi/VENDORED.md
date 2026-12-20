# Vendored sumi.go

The Sumi terminal runtime and UI come from [sumi.dev](https://github.com/wallyqs/sumi.dev)
`packages/go` at commit `982ad5a193d82cb3abbfafdb0400a24f9c2b2f5e` (2026-12-19).

Boundaries includes the root and `ui/` Go sources and the upstream
license. Tests, examples, other subpackages and module files are excluded.
Imports rooted at `github.com/wallyqs/sumi.go` are rewritten to
`github.com/wallyqs/boundaries.dev/internal/sumi`.

Make changes upstream and run `task vendor:sumi` from Boundaries.
The default checkout is `repos/sumi.dev`. Override it with `SUMI=/path/to/sumi.dev`.

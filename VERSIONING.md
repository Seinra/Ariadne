# Versioning — Ariadne (strict SemVer, 0.x track)

`MAJOR.MINOR.PATCH`. While `MAJOR` is `0`, anything MAY change, and this
project still versions strictly — by owner-declared scope lines:

- **MINOR**: opens a new scope line (e.g. `0.1` = MVP 1-3-6-7 + superficie
  completa + S5-exec dispatch + E2E parity + JSON bridge + docs públicas +
  report leg). New backwards-compatible functionality that falls *outside*
  every open line's declared scope opens a new MINOR.
- **PATCH**: everything landing inside the open line's declared scope:
  fixes, hardening, tests, docs, internal refactors — and functionality
  the line already declared, even if it lands after an earlier patch tag
  of the same line (the line scope is owner-declared, never inferred
  per flag).
- **MAJOR**: stays `0` until the 1.0 gate (loop Definition of Done fully
  green + audit closed). The 1.0 decision and its date are recorded here
  when taken.

Pre-releases (`-rc.N`, `-conduit.N`) may be cut for validation; a
validation-only tag never becomes the stable pointer without a green
counting re-smoke.

## Release process

1. `main` must equal the reviewed SHA (no extra commits between verdict
   and push — the 1:1 rule).
2. Tag `vX.Y.Z` on that SHA, push the tag.
3. GitHub release with notes derived from `CHANGELOG.md` (library, no
   binary — `CGO_ENABLED=0 go build ./...` green is the artifact gate);
   read the notes back before announcing.
4. Announce URL+sha to Conduit for pinning (Conduit pins URL+sha,
   never semver ranges — but the number still has to tell the truth).

## Standing record (2026-12-11)

The `0.1` line scope = MVP 1 memoria + 3 prevuelo + 6 budget + 7 trace +
superficie completa (T17) + S5-exec dispatch (T18) + E2E parity (T19) +
JSON bridge exact-or-refuse (T20) + docs públicas (T21) + report leg
ghAuth (T22). Pending release = **v0.1.0** on `ff53f6c`.
Stamp authority: `internal/ary/ary.go` `LangVersion = "0.1.0"`.

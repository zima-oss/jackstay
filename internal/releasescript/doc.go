// Package releasescript holds the tests of jackstay's own release workflow
// (.github/workflows/release.yml) and the script it creates the release with
// (.github/scripts/release-request.sh): a release candidate's tag, vX.Y.Z-rc.N (W-152), makes a
// prerelease that is never the latest release and publishes no site; a release's tag makes the
// request where GitHub picks the latest release, and the site follows it; both carry the description
// internal/releasenotes composes. The tests run the script with bash and jq and
// are integration tests. Adopters' `jst release` (internal/release) is another path and makes
// releases only.
package releasescript

#!/usr/bin/env bash
# release-request.sh TAG prints the JSON body of the request by which .github/workflows/release.yml
# creates the draft release of TAG. A tag with a pre-release, vX.Y.Z-rc.N (W-152), makes a GitHub
# prerelease that is never the latest release; a plain vX.Y.Z makes the request it always made,
# where GitHub picks the latest release by its own rule. internal/releasescript tests it.
set -euo pipefail

tag=${1:?usage: release-request.sh TAG}
case $tag in
  v*-*)
    jq -n --arg tag "$tag" '{tag_name: $tag, name: $tag, body: "", draft: true, prerelease: true, make_latest: "false"}'
    ;;
  v*)
    jq -n --arg tag "$tag" '{tag_name: $tag, name: $tag, body: "", draft: true}'
    ;;
  *)
    echo "release-request.sh: $tag is not a version tag" >&2
    exit 1
    ;;
esac

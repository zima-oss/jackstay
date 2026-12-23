#!/usr/bin/env bash
# release-request.sh TAG NOTES prints the JSON body of the request by which
# .github/workflows/release.yml creates the draft release of TAG, described by the text of the file
# NOTES, which must hold some. A tag with a pre-release, vX.Y.Z-rc.N (W-152), makes a GitHub
# prerelease that is never the latest release; for a plain vX.Y.Z GitHub picks the latest release by
# its own rule. internal/releasescript tests it.
set -euo pipefail

tag=${1:?usage: release-request.sh TAG NOTES}
notes=${2:?usage: release-request.sh TAG NOTES}
grep -q '[^[:space:]]' "$notes" || { echo "release-request.sh: $notes holds no description of $tag" >&2; exit 1; }
case $tag in
  v*-*)
    jq -n --arg tag "$tag" --rawfile notes "$notes" '{tag_name: $tag, name: $tag, body: $notes, draft: true, prerelease: true, make_latest: "false"}'
    ;;
  v*)
    jq -n --arg tag "$tag" --rawfile notes "$notes" '{tag_name: $tag, name: $tag, body: $notes, draft: true}'
    ;;
  *)
    echo "release-request.sh: $tag is not a version tag" >&2
    exit 1
    ;;
esac

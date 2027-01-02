#!/usr/bin/env bash
# Checks that a version tag may be published: vX.Y.Z, a release commit of main, with a LICENSE and with its own version
# in the example settings. Called by container-image.sh and publish-source.sh, so that Docker Hub and GitHub get the
# same versions, and by hand between creating and pushing a tag: until then it can still be deleted. Tags up to
# v0.7.1 do not pass any more, they preset "latest".
#
# Usage: check-release-tag.sh refs/tags/vX.Y.Z
# Needs the full history and refs/remotes/origin/main (checkout with fetch-depth: 0).
set -euo pipefail

# Print a message on stderr and abort with exit 1.
fail() {
  echo "error: $*" >&2
  exit 1
}

[[ $# -eq 1 ]] || fail "usage: check-release-tag.sh refs/tags/vX.Y.Z"
[[ "$1" =~ ^refs/tags/v[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "$1 is not published (only tags vX.Y.Z)"
tag="${1#refs/tags/}"

[[ "$(git rev-parse --is-shallow-repository)" == "false" ]] || fail "the history is incomplete, check out with fetch-depth: 0"
commit="$(git rev-parse --verify --quiet "$1^{commit}")" || fail "tag ${tag} not found"
# Only the line of main itself: main contains every old commit of develop as well, through the merges.
git rev-list --first-parent refs/remotes/origin/main | grep -x -F -e "$commit" >/dev/null || fail "tag ${tag} is not on main"
git cat-file -e "${commit}:LICENSE" 2>/dev/null || fail "tag ${tag} contains no LICENSE"

# Whoever installs from the example files gets the version named there. An older one would come with all its known gaps.
example_settings="$(git show "${commit}:deploy/.env.example" 2>/dev/null)" || fail "tag ${tag} contains no deploy/.env.example"
preset_version="$(grep '^RESPAWN_VERSION=' <<<"$example_settings" || true)"
[[ -n "$preset_version" && "$preset_version" != *$'\n'* ]] || fail "deploy/.env.example in tag ${tag} must set RESPAWN_VERSION once"
[[ "$preset_version" == "RESPAWN_VERSION=${tag#v}" ]] || fail "deploy/.env.example in tag ${tag} installs ${preset_version}, not ${tag#v}"

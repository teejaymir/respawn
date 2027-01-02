#!/usr/bin/env bash
# Prints the highest version tag above the given one that may be published (check-release-tag.sh), or nothing if there is none.
# A tag set by mistake on develop does not count. Decides which version :latest belongs to, in container-image.sh when pushing and in
# check-published.sh when comparing.
#
# Usage: newer-release.sh vX.Y.Z
# Exit code 1 only if the search failed: whoever calls it must not take that for "there is none".
set -euo pipefail

if [[ $# -ne 1 || ! "$1" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "error: usage: newer-release.sh vX.Y.Z" >&2
  exit 1
fi
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
tags="$(git tag --list 'v*' | sort -rV)"
while IFS= read -r tag; do
  # From the highest one down to the own one. Empty: no tag at all.
  [[ -n "$tag" && "$(printf '%s\n%s\n' "$1" "$tag" | sort -V | tail -n 1)" != "$1" ]] || break
  if bash "$script_dir/check-release-tag.sh" "refs/tags/${tag}" 2>/dev/null; then
    echo "$tag"
    break
  fi
done <<<"$tags"

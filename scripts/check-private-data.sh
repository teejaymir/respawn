#!/usr/bin/env bash
# Stops a publication if the files still name private data: the host of the own Gitea (homelab), its
# domain, or a mail address from the commits. Called by container-image.sh and publish-source.sh
# before anything is pushed.
#
# The searched values come from the environment and from Git, so they stand nowhere in the code.
#
# Usage: check-private-data.sh <commit> [<public commit>]
#   <commit>         its files are searched, the mail addresses come from it and its history
#   <public commit>  the commit made for GitHub with the same files: author, committer and message are searched too
# Input (environment variable):
#   HOMELAB_REPOSITORY  host of the own Gitea, without scheme and path
#
# Exit 1 on every hit and on every error. Not seen: compressed parts of a file (zipped texts in a PNG), UTF-16,
# targets of symbolic links.
set -euo pipefail
export LC_ALL=C

# Print a message on stderr and abort with exit 1.
fail() {
  echo "error: $*" >&2
  exit 1
}

# ---------- 1. What to search for ----------
[[ $# -ge 1 && $# -le 2 ]] || fail "usage: check-private-data.sh <commit> [<public commit>]"
commit="$(git rev-parse --verify --quiet "$1^{commit}")" || fail "commit $1 not found"
public_commit=""
if [[ $# -eq 2 ]]; then
  public_commit="$(git rev-parse --verify --quiet "$2^{commit}")" || fail "commit $2 not found"
fi

host="${HOMELAB_REPOSITORY:-}"
[[ -n "$host" ]] || fail "HOMELAB_REPOSITORY missing – create the variable in the repo under Settings → Actions → Variables (only the host)"
host="$(printf '%s' "$host" | tr '[:upper:]' '[:lower:]')"
host="${host%%:*}" # the port would hide a mention without it; "https://…" ends up without a dot and is refused
[[ "$host" =~ ^[a-z0-9-]+(\.[a-z0-9-]+)+$ ]] || fail "HOMELAB_REPOSITORY must be only a host such as git.example.org"

labels=("address of the own Gitea")
needles=("$host")
# git.example.org → example.org, which finds every other host of the homelab too. Not for an IP address,
# and not for example.org itself: "org" is everywhere.
if [[ "$host" == *.*.* && ! "$host" =~ ^[0-9.]+$ ]]; then
  needles=("${host#*.}")
fi
# The addresses GitHub makes up for its users are meant to be public; one without @ ("root") names nobody.
addresses="$(git log --format='%ae%n%ce' "$commit" && git for-each-ref --points-at "$commit" --format='%(taggeremail:trim)' refs/tags)"
while IFS= read -r address; do
  [[ "$address" == *@* && "$address" != *@users.noreply.github.com && "$address" != noreply@github.com ]] || continue
  labels+=("mail address from the commits")
  needles+=("$address")
done < <(sort -u <<<"$addresses")

# ---------- 2. Search ----------
hits=0

# report prints one hit per line of $2. The value itself stays out of the log, unless a file is named after it.
report() {
  local line
  while IFS= read -r line; do
    [[ -n "$line" ]] || continue
    echo "private data: $1 in $line" >&2
    hits=$((hits + 1))
  done <<<"$2"
}

# matching_lines filters stdin; finding nothing is no error, a failing grep is.
matching_lines() {
  local status=0
  grep -a -i -F -e "$1" || status=$?
  ((status <= 1))
}

cd "$(git rev-parse --show-toplevel)" # git grep only searches below the current folder
for index in "${!needles[@]}"; do
  label="${labels[$index]}"
  needle="${needles[$index]}"
  status=0
  files="$(git grep -a -i -F -l -e "$needle" "$commit" --)" || status=$?
  ((status <= 1)) || fail "searching the files failed"
  report "$label" "${files//"$commit:"/}"
  names="$(git ls-tree -r --name-only "$commit" | matching_lines "$needle" | sed 's/^/a file name: /')" || fail "searching the file names failed"
  report "$label" "$names"
  if [[ -n "$public_commit" ]]; then
    metadata="$(git cat-file commit "$public_commit" | matching_lines "$needle")" || fail "searching the commit failed"
    report "$label" "${metadata:+author, committer or message of the public commit}"
  fi
done

((hits == 0)) || fail "$hits place(s) with private data – remove them, nothing was published"
echo "no private data in ${commit:0:7}"

#!/usr/bin/env bash
# Publishes a release on GitHub: one commit with the files of the version tag, on top of the last
# release there. The history of this repository stays private. Called by the workflow
# .gitea/workflows/publish-source.yaml.
#
# Never push a tag of this repository, never use --tags or --follow-tags: the whole private history
# hangs on every tag and would be public for good.
#
# Inputs (environment variables):
#   GIT_REF               required, refs/tags/vX.Y.Z
#   HOMELAB_REPOSITORY    required, see check-private-data.sh
#   PUBLISH_URL           required, https address of the public repository (tests: a local path)
#   PUBLISH_TOKEN         token with write access to it, required for https
#   PUBLISH_AUTHOR_NAME   required, author of the public commits
#   PUBLISH_AUTHOR_EMAIL  required, public address of the author
#   DRY_RUN               true = do everything except the push
#
# Needs the full history and refs/remotes/origin/main (checkout with fetch-depth: 0). Running it
# again for a published version changes nothing.
set -euo pipefail

# Print a message on stderr and abort with exit 1.
fail() {
  echo "error: $*" >&2
  exit 1
}

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

# ---------- 1. Validate inputs ----------
# Older versions ignore GIT_CONFIG_COUNT below without a word, the login would be missing.
git_version="$(git version | cut -d ' ' -f 3)"
[[ "$(printf '2.31\n%s\n' "$git_version" | sort -V | head -n 1)" == "2.31" ]] || fail "git ${git_version} is too old, 2.31 or newer is needed"
: "${GIT_REF:?GIT_REF missing (e.g. refs/tags/v0.7.0)}"
: "${PUBLISH_URL:?PUBLISH_URL missing (address of the public repository)}"
: "${PUBLISH_AUTHOR_NAME:?PUBLISH_AUTHOR_NAME missing}"
: "${PUBLISH_AUTHOR_EMAIL:?PUBLISH_AUTHOR_EMAIL missing}"
DRY_RUN="${DRY_RUN:-false}"

bash "$script_dir/check-release-tag.sh" "$GIT_REF"
tag="${GIT_REF#refs/tags/}"
version="${tag#v}"
release_commit="$(git rev-parse "${GIT_REF}^{commit}")"
release_tree="$(git rev-parse "${GIT_REF}^{tree}")"
bash "$script_dir/check-private-data.sh" "$release_commit"

# The token travels as a header in the environment: neither the address nor the process list nor the
# log shows it. No redirect may take it to another host.
export GIT_TERMINAL_PROMPT=0
git_settings=("http.followRedirects=false")
case "$PUBLISH_URL" in
  https://*@*) fail "PUBLISH_URL must not contain login data, use PUBLISH_TOKEN" ;;
  https://*)
    [[ -n "${PUBLISH_TOKEN:-}" ]] || fail "PUBLISH_TOKEN missing – create the secret PUBLISH_GITHUB_TOKEN in the repo under Settings → Actions → Secrets"
    login="$(printf 'x-access-token:%s' "$PUBLISH_TOKEN" | base64 | tr -d '\n')"
    git_settings+=("http.${PUBLISH_URL}.extraHeader=Authorization: Basic ${login}")
    ;;
  /*) ;;
  *) fail "PUBLISH_URL must begin with https://" ;;
esac
export GIT_CONFIG_COUNT="${#git_settings[@]}"
for index in "${!git_settings[@]}"; do
  export "GIT_CONFIG_KEY_${index}=${git_settings[$index]%%=*}" "GIT_CONFIG_VALUE_${index}=${git_settings[$index]#*=}"
done

# ---------- 2. What is public already ----------
# An error here must never count as "empty": the next push would start a second history.
remote_refs="$(git ls-remote "$PUBLISH_URL")" || fail "public repository not reachable or login refused"

# Own namespace: v0.7.0 is another commit there than here.
git for-each-ref --format='delete %(refname)' refs/github/ | git update-ref --stdin
public_main=""
public_count=0
if [[ -n "$remote_refs" ]]; then
  grep -q $'\trefs/heads/main$' <<<"$remote_refs" || fail "the public repository is not empty but has no branch main"
  git fetch --quiet --no-tags "$PUBLISH_URL" "+refs/heads/*:refs/github/heads/*" "+refs/tags/*:refs/github/tags/*" ||
    fail "fetching from the public repository failed"
  public_main="$(git rev-parse --verify --quiet 'refs/github/heads/main^{commit}')" || fail "the public main is no commit"
  public_count="$(git rev-list --count "$public_main")"

  # Every commit on main or at a tag is a release. Another one means that somebody changed the public repository
  # directly, or that private history was pushed there by hand; no release may build on either. Of the other
  # branches only the first commit counts: one made on the website begins with a release, one pushed from here does not.
  public_commits="$(git rev-list "$public_main" --glob='refs/github/tags/*' && git rev-list --max-parents=0 --glob='refs/github/*')"
  while IFS= read -r commit; do
    [[ -n "$(git for-each-ref --points-at "$commit" 'refs/github/tags/v[0-9]*')" ]] ||
      fail "commit ${commit} in the public repository is no release – see docs/entwicklung/quellcode-veroeffentlichen.md"
  done <<<"$public_commits"

  if published_tree="$(git rev-parse --verify --quiet "refs/github/tags/${tag}^{tree}")"; then
    [[ "$published_tree" == "$release_tree" ]] || fail "${tag} is public with other files – published versions never change, release a new one"
    echo "${tag} is already public, nothing to do"
    exit 0
  fi

  # Repeating an old run must not set main back.
  latest="$(git for-each-ref --format='%(refname:lstrip=3)' 'refs/github/tags/v*' | { grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' || true; } | sort -V | tail -n 1)"
  [[ "$(printf '%s\n%s\n' "$latest" "$tag" | sort -V | tail -n 1)" == "$tag" ]] || fail "${tag} is older than the public ${latest}"
fi

# ---------- 3. The public commit ----------
# Date of the tag, so that repeating the run gives the same commit.
release_date="$(git for-each-ref --format='%(creatordate:unix)' "$GIT_REF") +0000"
parent_arguments=()
[[ -z "$public_main" ]] || parent_arguments=(-p "$public_main")
public_commit="$(
  GIT_AUTHOR_NAME="$PUBLISH_AUTHOR_NAME" GIT_AUTHOR_EMAIL="$PUBLISH_AUTHOR_EMAIL" GIT_AUTHOR_DATE="$release_date" \
    GIT_COMMITTER_NAME="$PUBLISH_AUTHOR_NAME" GIT_COMMITTER_EMAIL="$PUBLISH_AUTHOR_EMAIL" GIT_COMMITTER_DATE="$release_date" \
    git commit-tree "$release_tree" "${parent_arguments[@]}" -m "Release ${version}"
)"

# ---------- 4. Last checks before it is public ----------
bash "$script_dir/check-private-data.sh" "$release_commit" "$public_commit"
commit_count="$(git rev-list --count "$public_commit")"
((commit_count == public_count + 1)) || fail "${commit_count} commits would be public, expected $((public_count + 1)) – the private history must stay here"

echo "release:  ${tag} (${release_commit:0:7})"
echo "commit:   ${public_commit}, number ${commit_count} on the public main"
echo "target:   ${PUBLISH_URL}"
if [[ "$DRY_RUN" == "true" ]]; then
  echo "dry-run: nothing pushed"
  exit 0
fi

# Without force: if main moved in the meantime, the push is refused. Both or neither (--atomic).
if ! git push --atomic "$PUBLISH_URL" "${public_commit}:refs/heads/main" "${public_commit}:refs/tags/${tag}"; then
  # The connection can break after the push was accepted, so only the other side knows what is public now.
  published_refs="$(git ls-remote "$PUBLISH_URL" refs/heads/main "refs/tags/${tag}")" ||
    fail "push failed and the public repository does not answer – look there whether ${tag} exists, then repeat the run"
  expected_refs="$(printf '%s\trefs/heads/main\n%s\trefs/tags/%s' "$public_commit" "$public_commit" "$tag")"
  [[ "$published_refs" == "$expected_refs" ]] || fail "push failed, ${tag} is not public so far – the reason is above, look there before repeating the run"
fi
echo "published: ${tag}"

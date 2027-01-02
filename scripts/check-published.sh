#!/usr/bin/env bash
# Compares a published release with its source: builds the image again from the files of the version tag and compares it
# with the one on Docker Hub, file by file. So a manipulated image shows up, whether it was changed on Docker Hub or by
# the runner that built it. Belongs to every release (docs/entwicklung/container-image.md), works at any time later,
# and also for anybody with a clone from GitHub.
#
# Usage: bash scripts/check-published.sh [--latest] 0.8.0
#   --latest  compare :latest with this version although there is a higher one, e.g. after the image of that one was removed
# Exit code 0 if everything is the same, 1 if something differs or could not be checked.
#
# Needs git, GNU tar and Podman without root on x86-64, access to the internet, and the version tag in this repository. Only
# reads from Docker Hub and GitHub. All images go into storages of their own that are deleted at the end: a server running
# Respawn must not get a manipulated image under its usual name just because somebody checked it.
#
# Not found: a version number that somebody else published. Look at the list of tags on Docker Hub for that.
#
# Inputs (environment variables, for the tests):
#   CONTAINER_CLI      default podman
#   PUBLIC_IMAGE       name without tag, default docker.io/teejaymir/respawn
#   PUBLIC_REPOSITORY  default https://github.com/teejaymir/respawn.git
set -euo pipefail

# Print a message on stderr and abort with exit 1.
fail() {
  echo "error: $*" >&2
  exit 1
}

CONTAINER_CLI="${CONTAINER_CLI:-podman}"
PUBLIC_IMAGE="${PUBLIC_IMAGE:-docker.io/teejaymir/respawn}"
PUBLIC_REPOSITORY="${PUBLIC_REPOSITORY:-https://github.com/teejaymir/respawn.git}"
source_url=https://github.com/teejaymir/respawn # label of the image, set by the workflow

# ---------- 1. Validate inputs ----------
is_latest_requested=false
if [[ "${1:-}" == "--latest" ]]; then
  is_latest_requested=true
  shift
fi
[[ $# -eq 1 && "$1" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "usage: check-published.sh [--latest] X.Y.Z"
version=$1
tag="v${version}"
[[ "$(uname -m)" == "x86_64" ]] || fail "the image is built for x86-64, compare it on such a computer"
[[ "$(id -u)" != "0" ]] || fail "run it as a normal user, not as root"
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$(git rev-parse --show-toplevel)"
tag_commit="$(git rev-parse --verify --quiet "refs/tags/${tag}^{commit}")" || fail "tag ${tag} not found, run: git fetch --tags"
# From 0.8.0 on the Dockerfile names the base images by digest. Before that the build gets whatever is behind the tag today.
if ! git show "${tag}:Dockerfile" | grep -q '^FROM .*@sha256:'; then
  echo "note: ${tag} does not pin its base images. If they were updated since, the files differ without anybody having changed them."
fi

work_dir="$(mktemp -d /var/tmp/respawn-check.XXXXXX)"
# unshare: the files in the storage belong to other user IDs.
trap '"$CONTAINER_CLI" unshare rm -rf "$work_dir"' EXIT
# container <arguments…>: the container program with its own storage, named by $storage.
storage=version
container() {
  "$CONTAINER_CLI" --root "$work_dir/$storage" --runroot "$work_dir/$storage-run" "$@"
}
# label <image> <name>: one label of our workflow.
label() {
  container image inspect --format "{{index .Labels \"org.opencontainers.image.$2\"}}" "$1"
}

differences=0
unchecked=0
# same <what> / different <what> / not_checked <what>: report one result. What could not be loaded is no manipulation.
same() {
  echo "same:      $*"
}
different() {
  echo "DIFFERENT: $*"
  differences=$((differences + 1))
}
not_checked() {
  echo "NOT CHECKED: $*"
  unchecked=$((unchecked + 1))
}

# load_single_image <tag>: loads an image into the storage and sets $digest to its digest on Docker Hub. Our workflow publishes a single image.
# In a list, Podman and Docker can pick different ones for the same computer, and only one of them would be compared here.
load_single_image() {
  local image="${PUBLIC_IMAGE}:$1" digests
  container pull --quiet "$image" >/dev/null || return 1
  digests="$(container image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' "$image" | sed -n 's/.*@//p')" || return 1
  [[ -n "$digests" ]] || return 1
  digest="${digests//$'\n'/ and }"
  [[ "$digest" == "$digests" ]] || different "several images behind :$1 (${digest}), our workflow publishes a single one. Only the one Podman picks is compared"
}

newer_release="$(bash "$script_dir/newer-release.sh" "$tag")"

# ---------- 2. Source on GitHub ----------
# fetch_public <ref>: loads a branch or tag from GitHub as FETCH_HEAD.
fetch_public() {
  GIT_TERMINAL_PROMPT=0 git fetch --quiet --no-tags "$PUBLIC_REPOSITORY" "$1"
}
tag_files="$(git rev-parse "refs/tags/${tag}^{tree}")"
if fetch_public "refs/tags/${tag}"; then
  public_commit="$(git rev-parse 'FETCH_HEAD^{commit}')"
  if [[ "$(git rev-parse 'FETCH_HEAD^{tree}')" == "$tag_files" ]]; then
    same "files of ${tag} on GitHub"
  else
    different "files of ${tag} on GitHub, see: git diff ${tag} ${public_commit}"
  fi
else
  public_commit=""
  not_checked "${tag} on GitHub is missing or not reachable, the reason is above"
fi
# New installations load compose.yaml and .env from main, and those name the image. A release brings main and its tag together:
# without the tag, main still belongs to the version before.
if [[ -z "$newer_release" ]]; then
  if [[ -z "$public_commit" ]]; then
    not_checked "main on GitHub, only together with ${tag}"
  elif ! fetch_public refs/heads/main; then
    not_checked "main on GitHub is missing or not reachable, the reason is above"
  elif [[ "$(git rev-parse 'FETCH_HEAD^{tree}')" == "$tag_files" ]]; then
    same "files on main on GitHub"
  else
    different "files on main on GitHub, see: git diff ${tag} $(git rev-parse 'FETCH_HEAD^{commit}')"
  fi
fi

# ---------- 3. Image on Docker Hub ----------
public_image="${PUBLIC_IMAGE}:${version}"
echo "loading ${public_image} …"
load_single_image "$version" || fail "cannot load ${public_image}, the reason is above"
echo "digest on Docker Hub: ${digest}"
image_id="$(container image inspect --format '{{.Id}}' "$public_image")"
revision="$(label "$public_image" revision)"
created="$(label "$public_image" created)"
# Both are shown below. With control characters in them a manipulated image could write its own result into the terminal.
[[ "$revision" =~ ^[0-9a-f]{40}$ && "$created" =~ ^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:]{8}Z$ ]] ||
  fail "${public_image} does not come from our workflow: its labels for commit and date have another form"

# The commit is only known in the private repository, on GitHub the release has another one.
if [[ "$revision" == "$tag_commit" ]]; then
  same "commit in the image, ${revision}"
elif [[ "$tag_commit" == "$public_commit" ]]; then
  echo "note: the image names commit ${revision} of the private repository, that cannot be checked here"
elif [[ -z "$public_commit" ]]; then
  not_checked "commit in the image is ${revision}, ${tag} is ${tag_commit}. Without GitHub it is not clear whether both have to be the same"
else
  different "commit in the image is ${revision}, ${tag} is ${tag_commit}"
fi

# :latest gets a storage of its own, so that its digests do not mix with those of the version.
if [[ -z "$newer_release" || "$is_latest_requested" == "true" ]]; then
  storage=latest
  if ! load_single_image latest; then
    not_checked ":latest is missing or not reachable, the reason is above"
  elif [[ "$(container image inspect --format '{{.Id}}' "${PUBLIC_IMAGE}:latest")" == "$image_id" ]]; then
    same ":latest"
  else
    # Only shown if it looks like a version, for the same reason as above.
    named_version="$(label "${PUBLIC_IMAGE}:latest" version)"
    [[ "$named_version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] && named_version="calls itself ${named_version}" || named_version="names no version"
    different ":latest is another image, ${digest}. It ${named_version}. Is there a newer version (git fetch --tags)?"
  fi
  storage=version
fi

# ---------- 4. Build again ----------
# Rights and line ends as in the runner, whatever this computer uses for new files.
echo "building ${tag} again, this takes a few minutes …"
mkdir "$work_dir/source"
(
  umask 022
  git -c tar.umask=022 -c core.autocrlf=false archive "refs/tags/${tag}" | tar -x -C "$work_dir/source"
)
rebuilt_image="localhost/respawn-check:${version}"
# The two values that cannot be known here come from the image. They are only shown, never run.
container build --quiet --target prod --identity-label=false \
  --build-arg "IMAGE_VERSION=${version}" \
  --build-arg "IMAGE_REVISION=${revision}" \
  --build-arg "IMAGE_SOURCE=${source_url}" \
  --build-arg "IMAGE_CREATED=${created}" \
  -t "$rebuilt_image" "$work_dir/source" >/dev/null || fail "the build failed, the reason is above"

# ---------- 5. Compare ----------
# list_files <image>: every entry with type, rights, owner, size and target of a link, then the checksum of every file. Without
# times, they differ with every build.
list_files() {
  local archive container_id
  archive="$(mktemp "$work_dir/files.XXXXXX")"
  container_id="$(container create "$1")"
  container export "$container_id" >"$archive"
  {
    tar --list --verbose --numeric-owner --file "$archive" | awk '{ $4 = $5 = ""; print }'
    # shellcheck disable=SC2016 # tar runs this for every file
    tar --extract --file "$archive" --to-command='printf "%s %s\n" "$(sha256sum | cut -d " " -f 1)" "$TAR_FILENAME"'
  } | LC_ALL=C sort
}
# list_settings <image>: start command, user, variables, ports, labels and what else Podman shows, one per line. It does not show a
# health check, but that could only start a file of the image, and those are all compared.
list_settings() {
  container image inspect --format '{{.Os}}/{{.Architecture}},{{json .Config}}' "$1" | sed 's/,/,\n/g'
}

list_files "$public_image" >"$work_dir/files-published"
list_files "$rebuilt_image" >"$work_dir/files-rebuilt"
list_settings "$public_image" >"$work_dir/settings-published"
list_settings "$rebuilt_image" >"$work_dir/settings-rebuilt"
[[ -s "$work_dir/files-published" && -s "$work_dir/settings-published" ]] || fail "found nothing to compare in ${public_image}"

for part in files settings; do
  if diff "$work_dir/${part}-published" "$work_dir/${part}-rebuilt" >"$work_dir/${part}-diff"; then
    same "${part} of the image, $(wc -l <"$work_dir/${part}-published") lines"
  else
    different "${part} of the image (< published, > built again), the first lines:"
    head -n 20 "$work_dir/${part}-diff" | cat -v # file names can contain control characters too
  fi
done

if ((differences + unchecked > 0)); then
  echo "error: ${differences} difference(s), ${unchecked} part(s) not checked, see docs/entwicklung/container-image.md" >&2
  exit 1
fi
if [[ -z "$newer_release" ]]; then
  echo "${version} is what its source says"
elif [[ "$is_latest_requested" == "true" ]]; then
  echo "${version} is what its source says. Not compared: main on GitHub, it belongs to ${newer_release}"
else
  echo "${version} is what its source says. Not compared: :latest and main on GitHub, they belong to ${newer_release}"
fi

#!/usr/bin/env bash
# Builds the production image (Dockerfile, stage prod) and pushes it on request
# to Gitea's container registry, a release to Docker Hub as well. Called by the workflow
# .gitea/workflows/container-image.yaml and locally via `make image`.
#
# Inputs (environment variables):
#   GIT_REF        required, e.g. refs/heads/develop or refs/tags/v0.2.0
#   GIT_SHA        required, full commit SHA
#   REGISTRY       registry host without scheme (required unless IMAGE_NAME is set)
#   IMAGE_OWNER    owner, also the user name for login (required unless IMAGE_NAME is set)
#   IMAGE_NAME     full name without tag, overrides REGISTRY/IMAGE_OWNER/respawn
#   IMAGE_TAG      replaces all tags from the ref with this one (then no abort for an unknown ref)
#   SOURCE_URL     repo URL for the source label (empty allowed)
#   PUSH           true = log in and push (default false)
#   DRY_RUN        true = only print the image name and labels, build nothing
#   CONTAINER_CLI  default docker; podman locally
#   REGISTRY_TOKEN token for login, required when PUSH=true
#   DOCKERHUB_IMAGE     public name without tag, e.g. docker.io/teejaymir/respawn; only a version
#                       tag goes there, never develop and never IMAGE_TAG (empty = no Docker Hub)
#   DOCKERHUB_USERNAME  login for it, required when a release is pushed
#   DOCKERHUB_TOKEN     token for it, required when a release is pushed
#
# Docker Hub only gets a tag that check-release-tag.sh allows, like GitHub. There a published version
# cannot be overwritten (setting "immutable tags"): repeating its run ends with a refused push, before :latest.
# Before a push, check-private-data.sh searches the files for the registry's host and the mail
# addresses from the commits: the image and the source become public with a release.
#
# Only simple CLI commands (build, login, push, logout), no buildx – so the
# script runs with Docker as well as with Podman, also via a Podman socket in the runner.
set -euo pipefail

# Print a message on stderr and abort with exit 1.
fail() {
  echo "error: $*" >&2
  exit 1
}

# ---------- 1. Validate inputs ----------
: "${GIT_REF:?GIT_REF missing (e.g. refs/heads/develop)}"
: "${GIT_SHA:?GIT_SHA missing (full commit SHA)}"
IMAGE_NAME="${IMAGE_NAME:-}"
IMAGE_TAG="${IMAGE_TAG:-}"
SOURCE_URL="${SOURCE_URL:-}"
PUSH="${PUSH:-false}"
DRY_RUN="${DRY_RUN:-false}"
CONTAINER_CLI="${CONTAINER_CLI:-docker}"
DOCKERHUB_IMAGE="${DOCKERHUB_IMAGE:-}"
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

if [[ -z "$IMAGE_NAME" ]]; then
  [[ -n "${REGISTRY:-}" ]] || fail "REGISTRY missing – in the workflow it comes from the variable HOMELAB_REPOSITORY (Settings → Actions → Variables, only the host); locally IMAGE_NAME is enough"
  [[ -n "${IMAGE_OWNER:-}" ]] || fail "IMAGE_OWNER missing (or set IMAGE_NAME)"
  IMAGE_NAME="${REGISTRY}/${IMAGE_OWNER}/respawn"
fi

# Check before building: a missing secret should not show up only after a
# build that takes minutes.
if [[ "$PUSH" == "true" ]]; then
  [[ -n "${REGISTRY_TOKEN:-}" ]] || fail "REGISTRY_TOKEN missing – create a secret REGISTRY_TOKEN (access token with write:package) in the repo under Settings → Actions → Secrets"
  [[ -n "${REGISTRY:-}" && -n "${IMAGE_OWNER:-}" ]] || fail "PUSH=true requires REGISTRY and IMAGE_OWNER"
fi

# ---------- 2. Ref → tags and version ----------
# develop gets a label from the branch and short SHA, so that one can see the exact
# state. A version tag vX.Y.Z is pushed as :X.Y.Z and at the same time as :latest
# – one image, so the same digest and label version=X.Y.Z. :latest stays on the highest
# version: repeating the run of an older one does not set it back.
#
# main deliberately builds no image: every merge to main is a release and is
# tagged right after. An own main build would occupy :latest until the tag with
# a state without version (main-<sha>) and could, if it finished after the
# tag build, overwrite :latest again.

short_sha="${GIT_SHA:0:7}"
ref_name="${GIT_REF##*/}"
image_version="${ref_name}-${short_sha}"
ref_tags=()
is_release=false
if [[ "$GIT_REF" == "refs/heads/develop" ]]; then
  ref_tags=(develop)
elif [[ "$GIT_REF" =~ ^refs/tags/v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  image_version="${GIT_REF#refs/tags/v}"
  ref_tags=("$image_version")
  newer_release="$(bash "$script_dir/newer-release.sh" "v${image_version}")"
  if [[ -n "$newer_release" ]]; then
    echo "${newer_release} is newer, :latest stays there"
  else
    ref_tags+=(latest)
  fi
  is_release=true
fi

# IMAGE_TAG replaces all tags from the ref, e.g. `make image` → only :dev.
if [[ -n "$IMAGE_TAG" ]]; then
  image_tags=("$IMAGE_TAG")
else
  image_tags=("${ref_tags[@]}")
fi
(( ${#image_tags[@]} > 0 )) || fail "no image is built for ref ${GIT_REF} (only develop and tags vX.Y.Z)"

# Registries require lowercase letters in the name (the owner may be called "Teeja").
image_name="$(printf '%s' "$IMAGE_NAME" | tr '[:upper:]' '[:lower:]')"
images=()
for image_tag in "${image_tags[@]}"; do
  images+=("${image_name}:${image_tag}")
done

# Docker Hub only gets releases, with the same tags. Missing login data stops the run here, not after
# the build and the push to Gitea.
public_images=()
if [[ "$is_release" == "true" && -z "$IMAGE_TAG" && -n "$DOCKERHUB_IMAGE" ]]; then
  [[ "$DOCKERHUB_IMAGE" =~ ^docker\.io/[a-z0-9]+/[a-z0-9._-]+$ ]] || fail "DOCKERHUB_IMAGE must look like docker.io/<user>/<name>"
  if [[ "$PUSH" == "true" ]]; then
    [[ -n "${DOCKERHUB_USERNAME:-}" ]] || fail "DOCKERHUB_USERNAME missing – create the secret in the repo under Settings → Actions → Secrets"
    [[ -n "${DOCKERHUB_TOKEN:-}" ]] || fail "DOCKERHUB_TOKEN missing – create the secret in the repo under Settings → Actions → Secrets"
  fi
  for image_tag in "${image_tags[@]}"; do
    public_images+=("${DOCKERHUB_IMAGE}:${image_tag}")
  done
fi

if [[ "$PUSH" == "true" && ${#public_images[@]} -gt 0 ]]; then
  bash "$script_dir/check-release-tag.sh" "$GIT_REF"
fi
# develop is checked too: a new mention shows up right after the merge, not only at the release.
if [[ "$PUSH" == "true" ]]; then
  HOMELAB_REPOSITORY="$REGISTRY" bash "$script_dir/check-private-data.sh" "$GIT_SHA"
fi
image_created="$(date -u +%Y-%m-%dT%H:%M:%SZ)"

# ---------- 3. Build ----------
echo "images:   ${images[*]} ${public_images[*]}"
echo "version:  $image_version"
echo "revision: $GIT_SHA"
echo "source:   $SOURCE_URL"
echo "created:  $image_created"
if [[ "$DRY_RUN" == "true" ]]; then
  echo "dry-run: nothing built"
  exit 0
fi

# One build with all tags (-t per tag), so that :X.Y.Z and :latest point to the same
# image in both registries and two builds with different created labels do not arise.
# Without the attestation Docker adds by itself: it can name the address of the private repository.
export BUILDX_NO_DEFAULT_ATTESTATIONS=1
tag_arguments=()
for image in "${images[@]}" "${public_images[@]}"; do
  tag_arguments+=(-t "$image")
done
"$CONTAINER_CLI" build --target prod \
  --build-arg "IMAGE_VERSION=$image_version" \
  --build-arg "IMAGE_REVISION=$GIT_SHA" \
  --build-arg "IMAGE_SOURCE=$SOURCE_URL" \
  --build-arg "IMAGE_CREATED=$image_created" \
  "${tag_arguments[@]}" .

if [[ "$PUSH" != "true" ]]; then
  echo "image built: ${images[*]}"
  exit 0
fi

# ---------- 4. Log in and push ----------
# Logout via trap, so that no login data stays behind in the runner, even after a failed push. Docker
# stores the login of Docker Hub under an address of its own, so both spellings are logged out.
log_out() {
  "$CONTAINER_CLI" logout "$REGISTRY" >/dev/null 2>&1 || true
  if ((${#public_images[@]} > 0)); then
    "$CONTAINER_CLI" logout docker.io >/dev/null 2>&1 || true
    "$CONTAINER_CLI" logout https://index.docker.io/v1/ >/dev/null 2>&1 || true
  fi
}
trap log_out EXIT

# push_images <registry> <user> <token> <image…>: the token goes via stdin, so that it appears neither
# in the process list nor in the log.
push_images() {
  local registry=$1 user=$2 token=$3 image
  shift 3
  printf '%s' "$token" | "$CONTAINER_CLI" login "$registry" -u "$user" --password-stdin
  for image in "$@"; do
    "$CONTAINER_CLI" push "$image"
    echo "image pushed: $image"
  done
}

push_images "$REGISTRY" "$IMAGE_OWNER" "$REGISTRY_TOKEN" "${images[@]}"
if ((${#public_images[@]} > 0)); then
  push_images docker.io "$DOCKERHUB_USERNAME" "$DOCKERHUB_TOKEN" "${public_images[@]}"
fi

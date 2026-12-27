ARG GO_VERSION=1.27

# ---------- Base: Go toolchain + module cache ----------
FROM docker.io/library/golang:${GO_VERSION}-alpine AS base
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

# ---------- Development: hot reload with air ----------
# The source code is mounted into /src via a volume (see compose.dev.yaml).
FROM base AS dev
RUN go install github.com/air-verse/air@v1.61.7
ENV APP_ENV=development \
    GOFLAGS=-buildvcs=false
EXPOSE 8080
CMD ["air", "-c", ".air.toml"]

# ---------- Build: static binary ----------
FROM base AS build
COPY . .
# The version shows in Admin → Übersicht (internal/buildinfo). The same build argument as in the prod
# stage below; without it ("dev") a local build says so. Declared here and not further up, so that
# a new version does not invalidate the cached layers before the source is copied.
ARG IMAGE_VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath \
      -ldflags="-s -w -X respawn/internal/buildinfo.version=${IMAGE_VERSION}" \
      -o /out/respawn ./cmd/server \
 && mkdir -p /out/data/media

# ---------- Production: minimal image ----------
FROM gcr.io/distroless/static-debian12:nonroot AS prod
# OCI labels: they show on the finished image (and on the running container)
# which version was built from which commit – without git on the
# server. Set by scripts/container-image.sh; without build args "dev" applies.
ARG IMAGE_VERSION=dev
ARG IMAGE_REVISION=unknown
ARG IMAGE_SOURCE=
ARG IMAGE_CREATED=
LABEL org.opencontainers.image.title="Respawn" \
      org.opencontainers.image.version="${IMAGE_VERSION}" \
      org.opencontainers.image.revision="${IMAGE_REVISION}" \
      org.opencontainers.image.source="${IMAGE_SOURCE}" \
      org.opencontainers.image.created="${IMAGE_CREATED}" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later"
COPY --from=build /out/respawn /respawn
# The licenses demand that their texts travel with every copy of the program: Respawn's own with the
# exception for themes, and those of the components compiled in (make licenses).
COPY LICENSE LICENSE-THEME-EXCEPTION.txt THIRD_PARTY_LICENSES.txt /licenses/
# The media directory belongs to the app user; a new named volume
# takes over these rights on the first mount.
COPY --from=build --chown=65532:65532 /out/data /data
ENV APP_ENV=production \
    MEDIA_DIR=/data/media
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/respawn"]

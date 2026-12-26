# The SnmpLens server in a container: one program that needs nothing installed, the public
# authorities' certificates, and nothing else. There is no shell in it, and nothing to keep up
# to date but itself. From the root of the repository:
#
#   docker build -t snmplens-server -f build/docker/Dockerfile .
#
# compose.yaml beside this file runs it with PostgreSQL.

# Go's version is go.mod's, which internal/cli/docker_test.go holds it to. The digest is what
# "docker buildx imagetools inspect golang:VERSION-alpine" says first.
FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine@sha256:4d2cf55d41880773be5cf6ad35fbdd53d3555d44e476a7892594482eac973bbe AS build
WORKDIR /src
COPY . .
ARG TARGETOS TARGETARCH VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -tags serveronly \
    -ldflags "-s -w -X SnmpLens/pkg/updater.Version=$VERSION" -o /image/usr/local/bin/snmplens .
# What it writes is in /data, which its account owns; SQLite sorts what is large in /tmp.
RUN mkdir -p /image/etc/ssl/certs /image/data /image/tmp \
    && cp /etc/ssl/certs/ca-certificates.crt /image/etc/ssl/certs/ \
    && echo 'snmplens:x:65532:65532:SnmpLens server:/data:/sbin/nologin' > /image/etc/passwd \
    && echo 'snmplens:x:65532:' > /image/etc/group \
    && chown 65532:65532 /image/data && chmod 700 /image/data && chmod 1777 /image/tmp

FROM scratch
ARG VERSION=dev
LABEL org.opencontainers.image.title="SnmpLens server" \
      org.opencontainers.image.description="One SnmpLens for a team: shared targets and maps, one supervision, accounts and roles" \
      org.opencontainers.image.source="https://github.com/SnmpLens/SnmpLens" \
      org.opencontainers.image.licenses="MIT" \
      org.opencontainers.image.version="$VERSION"
COPY --from=build /image /
USER 65532:65532
ENV SNMPLENS_DATA_DIR=/data
VOLUME /data
# Where windows connect, and where devices send their traps.
EXPOSE 7161/tcp 162/udp
HEALTHCHECK --interval=30s --timeout=10s --start-period=1m CMD ["snmplens", "server", "check"]
ENTRYPOINT ["snmplens", "server"]

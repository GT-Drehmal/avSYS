# The workspace runs next to every Minecraft server with its /data volume
# mounted. The avSYS gateway proxies SSH, the web terminal and the file browser
# to the sshd in here.
#
# Built from the repository root, so that the license can be included:
#   docker build -f images/workspace/Dockerfile .
#
# Images are named by digest as well as tag, so that a commit builds from
# the same images each time. Dependabot moves the digests.

# Snapshots are taken from in here, where the server's files are. restic is
# built from source, see images/restic/build.sh, on the machine doing the
# build and cross-compiled for the target, as the panel's programs are.
FROM --platform=$BUILDPLATFORM golang:1.27@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS restic
COPY images/restic/build.sh /build-restic.sh
ARG TARGETOS TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    sh /build-restic.sh /restic

# mc, the server's console in a terminal, is the panel's own Go: built from
# this repository on the machine doing the build, for the target.
FROM --platform=$BUILDPLATFORM golang:1.27@sha256:69a66737734b5ce5a8fd0d5f4a6f2cfa052d4c5771d9617947b0603680551deb AS mc
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd/mc ./cmd/mc
COPY internal/console ./internal/console
COPY internal/mcproto ./internal/mcproto
COPY internal/rcon ./internal/rcon
ARG TARGETOS TARGETARCH
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /mc ./cmd/mc

FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e

LABEL org.opencontainers.image.source="https://github.com/GT-Drehmal/avSYS" \
      org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.description="avSYS workspace: the SSH sidecar next to each Minecraft server"

ARG TARGETARCH
ARG RCON_CLI_VERSION=1.7.10
ARG MICROMAMBA_VERSION=2.3.2-0
# CI sets this to the day's date. The packages are then installed afresh
# each day, with Debian's security fixes, and not kept from an older build.
ARG PACKAGES_DATE

RUN apt-get update \
 && apt-get upgrade -y \
 && apt-get install -y --no-install-recommends \
      openssh-server ca-certificates tini \
      bash-completion curl wget git rsync tar gzip unzip zip libarchive-tools \
      nano vim-tiny less htop jq procps tmux file tree \
      python3 python3-venv \
 && rm -rf /var/lib/apt/lists/* /etc/ssh/ssh_host_* \
 && curl -fsSL "https://github.com/itzg/rcon-cli/releases/download/${RCON_CLI_VERSION}/rcon-cli_${RCON_CLI_VERSION}_linux_${TARGETARCH}.tar.gz" \
      | tar -xz -C /usr/local/bin rcon-cli \
 # What `tools` installs programs into a home with, without root.
 && curl -fsSL -o /usr/local/bin/micromamba "https://github.com/mamba-org/micromamba-releases/releases/download/${MICROMAMBA_VERSION}/micromamba-linux-$([ "$TARGETARCH" = arm64 ] && echo aarch64 || echo 64)" \
 && chmod +x /usr/local/bin/micromamba \
 # Same uid/gid the game runs as, so files are editable from both containers.
 && groupadd -g 1000 mc \
 && useradd -u 1000 -g 1000 -d /data/.workspace -s /usr/local/bin/avsys-shell mc

COPY --from=restic /restic /usr/local/bin/restic
COPY images/workspace/sshd_config /etc/avsys/sshd_config
COPY images/workspace/profile.sh /etc/profile.d/avsys.sh
COPY images/workspace/bashrc /etc/bash.bashrc
COPY images/workspace/entrypoint.sh /usr/local/bin/avsys-workspace
COPY --from=mc /mc /usr/local/bin/mc
COPY images/workspace/hello /usr/local/bin/avsys-hello
COPY images/workspace/tools /usr/local/bin/tools
COPY images/workspace/shell /usr/local/bin/avsys-shell
# Found before the real ones, to say why they will not do and what will.
COPY images/workspace/no-root /usr/local/bin/sudo
RUN for name in su doas apt apt-get; do ln -s sudo /usr/local/bin/$name; done
COPY LICENSE /licenses/LICENSE

USER 1000:1000
WORKDIR /data
EXPOSE 2222
ENTRYPOINT ["tini", "--", "avsys-workspace"]

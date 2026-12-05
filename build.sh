#!/bin/bash
# Build the debian-13-nftgw Qubes template (NAT gateway + nftgw TUI) with qubes-builderv2.
#
#   ./build.sh            # set everything up and build the template RPM
#   ./build.sh setup      # only clone the builder, prepare podman + the container image, add the flavor
#   ./build.sh overlay    # only compile nftgw (src/) and (re)copy flavor/nftgw into builder-debian
#   ./build.sh build      # overlay + build (skips the setup step)
#
# Output: qubes-builderv2/artifacts/templates/rpm/qubes-template-debian-13-nftgw-*.noarch.rpm
#
# With podman (the default), the build runs as root: template builds mount /dev
# and loop devices, and rootless podman refuses that even with --privileged.
# The script re-runs itself with sudo and gives the files back to you at the end.
#
# Environment:
#   ENGINE=podman|docker   container engine (default podman)
#   GO_IMAGE=IMAGE         container used to compile nftgw when go isn't installed
#                          (default docker.io/library/golang:1.24)
#   BUILDER_CONF=FILE      qubes-builderv2 config to use instead of builder.yml
#                          (CI uses a copy with the docker executor)
#   FORCE=1                build even if the free-space check fails
#   CONTAINER_STORAGE=DIR  where root's podman storage goes when / is too small
#                          (default /home/containers-root; bind-mounted over
#                          /var/lib/containers until the next reboot)
set -euo pipefail

TOP="$(cd "$(dirname "$(readlink -f "$0")")" && pwd)"
QB="${TOP}/qubes-builderv2"
CONF="${BUILDER_CONF:-${TOP}/builder.yml}"
TEMPLATE="debian-13-nftgw"
GO_IMAGE="${GO_IMAGE:-docker.io/library/golang:1.24}"
ENGINE="${ENGINE:-podman}"
IMAGE="qubes-builder-fedora:latest"
CONTAINER_STORAGE="${CONTAINER_STORAGE:-/home/containers-root}"
# Peak use: the builder copies the 20G root.img into the container fully
# allocated (podman cp drops sparseness), plus the container image, caches
# and the RPM.
NEED_GB=30

if [ "${ENGINE}" = podman ] && [ "$(id -u)" -ne 0 ]; then
    echo "Re-running as root (template builds need root podman)..."
    exec sudo env ENGINE="${ENGINE}" FORCE="${FORCE:-0}" BUILDER_CONF="${BUILDER_CONF:-}" \
        GO_IMAGE="${GO_IMAGE}" CONTAINER_STORAGE="${CONTAINER_STORAGE}" "$0" "$@"
fi

# Who to give the files back to when running under sudo
OWNER="${SUDO_USER:-}"

free_gb() {
    df -Pk "$1" | awk 'NR==2{print int($4/1024/1024)}'
}

need_space() {
    local avail
    avail=$(free_gb "$1")
    if [ "$avail" -lt "${NEED_GB}" ]; then
        echo "WARNING: only ${avail}G free on $(df -P "$1" | awk 'NR==2{print $6}')." >&2
        echo "         A template build needs ~${NEED_GB}G (20G root image copied into the container," >&2
        echo "         container image, caches, RPM). Make the private volume bigger first:" >&2
        echo "         dom0: qvm-volume extend <qube>:private 60G" >&2
        [ "${FORCE:-0}" = 1 ] || exit 1
    fi
}

restore_owner() {
    if [ -n "${OWNER}" ]; then
        for d in "${QB}" "${TOP}/src" "${TOP}/flavor"; do
            [ -d "$d" ] && chown -R "${OWNER}:" "$d" || true
        done
    fi
}

# Static Go binary for the nftgw flavor, installed as /usr/bin/nftgw.
compile_nftgw() {
    local outdir="${TOP}/flavor/nftgw/rootfs/usr/bin"
    local ver
    ver="$(cat "${TOP}/src/VERSION" 2>/dev/null || echo dev)"
    # shellcheck disable=SC2016  # expanded by the inner shell
    local build='go vet ./... && go test ./... && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VER}" -o "${OUTDIR}/nftgw" .'
    echo "Compiling nftgw ${ver}..."
    mkdir -p "${outdir}"
    if command -v go >/dev/null; then
        (cd "${TOP}/src" && VER="${ver}" OUTDIR="${outdir}" sh -c "${build}")
    else
        "${ENGINE}" run --rm -e VER="${ver}" -e OUTDIR=/out \
            -v "${TOP}/src:/src:Z" -v "${outdir}:/out:Z" \
            -v nftgw-gomod:/go/pkg/mod -w /src "${GO_IMAGE}" sh -c "${build}"
    fi
    file "${outdir}/nftgw" 2>/dev/null || ls -l "${outdir}/nftgw"
}

setup_podman() {
    # The builder talks to podman through its API socket. podman-py looks for
    # it at $XDG_RUNTIME_DIR/podman/podman.sock, which for root is /run.
    systemctl enable --now podman.socket
    export XDG_RUNTIME_DIR=/run

    # In a Qubes AppVM, / is the template's volatile root and usually small.
    # The whole template build happens inside the container's filesystem, so
    # put root's container storage on the private volume instead.
    if ! mountpoint -q /var/lib/containers \
        && [ "$(free_gb /var/lib/containers)" -lt "${NEED_GB}" ]; then
        echo "Moving root's podman storage to ${CONTAINER_STORAGE} (bind mount, until reboot)"
        mkdir -p "${CONTAINER_STORAGE}" /var/lib/containers
        if [ -z "$(ls -A "${CONTAINER_STORAGE}")" ]; then
            cp -a /var/lib/containers/. "${CONTAINER_STORAGE}/"
        fi
        if command -v selinuxenabled >/dev/null && selinuxenabled; then
            chcon -R --reference=/var/lib/containers "${CONTAINER_STORAGE}"
        fi
        mount --bind "${CONTAINER_STORAGE}" /var/lib/containers
    fi
}

setup_builder() {
    if [ ! -d "${QB}/.git" ]; then
        git clone https://github.com/QubesOS/qubes-builderv2.git "${QB}"
    fi
    # Python deps from the builder's dependency list (Fedora host)
    if command -v dnf >/dev/null && ! python3 -c 'import yaml, click, jinja2, dateutil, lxml, pathspec, podman' 2>/dev/null; then
        echo "Installing qubes-builderv2 host dependencies (dnf)..."
        # shellcheck disable=SC2046
        dnf install -y $(cat "${QB}/dependencies-fedora.txt")
    fi
    if [ "${ENGINE}" = podman ]; then
        setup_podman
    fi
    if ! "${ENGINE}" image inspect "${IMAGE}" >/dev/null 2>&1; then
        # Reuse an image built earlier with rootless podman, if there is one
        if [ "${ENGINE}" = podman ] && [ -n "${OWNER}" ] \
            && sudo -u "${OWNER}" podman image inspect "${IMAGE}" >/dev/null 2>&1; then
            echo "Copying ${IMAGE} from ${OWNER}'s podman storage..."
            sudo -u "${OWNER}" podman save "${IMAGE}" | podman load
        else
            (cd "${QB}" && tools/generate-container-image.sh "${ENGINE}")
        fi
    fi
}

overlay_flavor() {
    local src="${QB}/artifacts/sources/builder-debian"
    if [ ! -d "${src}/template_debian" ]; then
        echo "Fetching (and signature-checking) builder-debian..."
        (cd "${QB}" && ./qb --builder-conf "${CONF}" -c builder-debian package fetch)
    fi
    echo "Copying the nftgw flavor into ${src}/template_debian/nftgw"
    rm -rf "${src}/template_debian/nftgw"
    cp -r "${TOP}/flavor/nftgw" "${src}/template_debian/nftgw"
}

build_template() {
    cd "${QB}"
    ./qb --builder-conf "${CONF}" -t "${TEMPLATE}" template fetch prep
    # podman cp wrote root.img out fully allocated (20G); punch the holes back
    # in so the host copy doesn't take 20G while the build stage copies it in.
    local img="${QB}/artifacts/templates/qubeized_images/${TEMPLATE}/root.img"
    if [ -f "${img}" ]; then
        fallocate -d "${img}" || true
    fi
    ./qb --builder-conf "${CONF}" -t "${TEMPLATE}" template build
    echo
    echo "Done. Template RPM(s):"
    find "${QB}/artifacts/templates" -name "qubes-template-${TEMPLATE}-*.rpm" -print
}

trap restore_owner EXIT

prepare_flavor() {
    compile_nftgw
    overlay_flavor
}

case "${1:-all}" in
    setup)   setup_builder; prepare_flavor ;;
    overlay) prepare_flavor ;;
    build)   [ "${ENGINE}" = podman ] && setup_podman
             prepare_flavor; build_template ;;
    all)     need_space "${TOP}"; setup_builder; prepare_flavor; build_template ;;
    *) echo "usage: $0 [all|setup|overlay|build]" >&2; exit 2 ;;
esac

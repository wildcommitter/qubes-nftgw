#!/bin/bash
# Run in dom0. Copies the debian-13-nftgw template RPM in from the build qube,
# installs it, and creates the gateway qube.
#
# Copying files into dom0 is risky. Read this script before you run it.
# Get it into dom0 with:
#   qvm-run --pass-io <build-qube> 'cat /home/user/nftgw/dom0/install-nftgw-gateway.sh' > install-nftgw-gateway.sh
#
# Usage: bash install-nftgw-gateway.sh BUILD_QUBE [GATEWAY_NAME] [UPSTREAM_NETVM]
#   REPO_DIR=/home/user/qubes-nftgw bash install-nftgw-gateway.sh ...   if the repo lives elsewhere
#   RPM_GLOB=/home/user/Downloads/qubes-template-debian-13-nftgw-*.noarch.rpm \
#       bash install-nftgw-gateway.sh <download-qube>                  RPM from a GitHub release
set -euo pipefail

if [ $# -lt 1 ]; then
    echo "usage: $0 BUILD_QUBE [GATEWAY_NAME] [UPSTREAM_NETVM]" >&2
    exit 2
fi
BUILD_QUBE="$1"
GATEWAY="${2:-sys-nftgw}"
UPSTREAM="${3:-sys-firewall}"
TEMPLATE="debian-13-nftgw"
REPO_DIR="${REPO_DIR:-/home/user/nftgw}"
RPM_GLOB="${RPM_GLOB:-${REPO_DIR}/qubes-builderv2/artifacts/templates/rpm/qubes-template-${TEMPLATE}-*.noarch.rpm}"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

echo "==> Copying template RPM from ${BUILD_QUBE}"
rpm_name="$(qvm-run --pass-io "${BUILD_QUBE}" "ls -1t ${RPM_GLOB} | head -n1 | xargs -r basename")"
[ -n "${rpm_name}" ] || { echo "No RPM found in ${BUILD_QUBE}:${RPM_GLOB}"; exit 1; }
qvm-run --pass-io "${BUILD_QUBE}" "cat \$(dirname ${RPM_GLOB})/${rpm_name}" > "${tmp}/${rpm_name}"
rpm -qip "${tmp}/${rpm_name}" | head -n 12

echo "==> Installing template ${TEMPLATE} (unsigned local build)"
if qvm-check -q "${TEMPLATE}" 2>/dev/null; then
    echo "Template ${TEMPLATE} already exists. Remove it first (it must have no qubes based on it):"
    echo "    qvm-shutdown --wait ${GATEWAY}; qvm-prefs ${GATEWAY} template <other>; sudo qvm-template remove ${TEMPLATE}"
    exit 1
fi
sudo qvm-template install --nogpgcheck "${tmp}/${rpm_name}"

echo "==> Creating gateway qube ${GATEWAY} (netvm: ${UPSTREAM})"
if ! qvm-check -q "${GATEWAY}" 2>/dev/null; then
    qvm-create --class AppVM --template "${TEMPLATE}" --label orange "${GATEWAY}"
fi
qvm-prefs "${GATEWAY}" provides_network True
qvm-prefs "${GATEWAY}" netvm "${UPSTREAM}"
qvm-prefs "${GATEWAY}" memory 300
qvm-prefs "${GATEWAY}" maxmem 600
qvm-prefs "${GATEWAY}" autostart True
qvm-features "${GATEWAY}" menu-items "nftgw.desktop qubes-run-terminal.desktop"
# The template itself only needs the updates proxy
qvm-prefs "${TEMPLATE}" netvm ""

cat <<MSG

Done. The default rules allow only DNS and ping from downstream qubes
(policy drop). Open "Gateway Firewall (nftgw)" from ${GATEWAY}'s menu to add rules,
or:  qvm-run ${GATEWAY} 'xterm -e sudo nftgw'

Point qubes at the gateway with:
    qvm-prefs <qube> netvm ${GATEWAY}

Check it with:  qvm-run -p ${GATEWAY} 'sudo nftgw status; systemctl is-active nftgw'
MSG

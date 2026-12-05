#!/bin/bash -e
# vim: set ts=4 sw=4 sts=4 et :
#
# "nftgw" flavor for qubes-builder-debian (qubes-builderv2).
# Runs after the Qubes packages are installed (buildStep 04_install_qubes post).
# Turns the template into a NAT gateway (ProxyVM) whose forwarded traffic is
# filtered by nftables rules managed with the nftgw TUI.
#
# build.sh compiles nftgw (Go, static) into rootfs/usr/bin/nftgw before the build.

if [ "${VERBOSE:-0}" -ge 2 ] || [ "${DEBUG:-0}" == "1" ]; then
    set -x
fi

# shellcheck source=/dev/null
source "${TEMPLATE_CONTENT_DIR}/vars.sh"
# shellcheck source=/dev/null
source "${TEMPLATE_CONTENT_DIR}/distribution.sh"

FLAVOR_DIR="$(dirname "$(readlink -f "$0")")"

exitOnNoFile "${INSTALL_DIR}/${TMPDIR}/.prepared_qubes" "prepared_qubes installation has not completed!... Exiting"
exitOnNoFile "${FLAVOR_DIR}/rootfs/usr/bin/nftgw" "nftgw binary missing: run ./build.sh (it compiles it) instead of qb directly"

if [ -f "${INSTALL_DIR}/${TMPDIR}/.prepared_nftgw" ]; then
    info ' nftgw flavor already applied, skipping'
    exit 0
fi

trap cleanup ERR
trap cleanup EXIT

prepareChroot
mount --bind /dev "${INSTALL_DIR}/dev"

#### '----------------------------------------------------------------------
info ' nftgw: installing Qubes networking agent + tools'
#### '----------------------------------------------------------------------
installQubesRepo
aptUpdate

# Qubes side: NAT, qubes-firewall, DNS redirection for downstream qubes.
# The GUI agent + xterm let the TUI open as a normal Qubes window.
aptInstall \
    qubes-core-agent-networking \
    qubes-core-agent-passwordless-root \
    qubes-gui-agent

uninstallQubesRepo
aptUpdate

# nft for the rules, conntrack for the Connections tab, xterm + a font for
# the menu entry. (journalctl, used by the Log tab, comes with systemd.)
# yad draws the tray icon (XEmbed, forwarded by the Qubes GUI agent);
# librsvg2-common lets GTK load the SVG icons.
aptInstall nftables conntrack xterm yad librsvg2-common
aptInstall --no-install-recommends fonts-dejavu-core || true

#### '----------------------------------------------------------------------
info ' nftgw: installing gateway configuration'
#### '----------------------------------------------------------------------
(
    cd "${FLAVOR_DIR}/rootfs"
    find . -type f -print0 | while IFS= read -r -d '' f; do
        mode=0644
        [ -x "$f" ] && mode=0755
        install -D -o root -g root -m "$mode" "$f" "${INSTALL_DIR}/${f#./}"
    done
)
chmod 0755 "${INSTALL_DIR}/usr/bin/nftgw"

# Fail the build early if the shipped rules don't render.
chroot_cmd /usr/bin/nftgw render >/dev/null

chroot_cmd systemctl enable nftgw.service

#### '----------------------------------------------------------------------
info ' nftgw: cleanup'
#### '----------------------------------------------------------------------
updateLocale
touch "${INSTALL_DIR}/${TMPDIR}/.prepared_nftgw"
umount_all "${INSTALL_DIR}/" || true
trap - ERR EXIT
trap

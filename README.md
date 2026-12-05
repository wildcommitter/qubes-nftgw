# nftgw: a Qubes NAT gateway template with a firewall TUI

This repo builds `debian-13-nftgw`, a Debian 13 (trixie) Qubes template, with
[qubes-builderv2](https://github.com/QubesOS/qubes-builderv2). A qube based on it is a plain NAT gateway
(ProxyVM). Traffic that downstream qubes send through it is filtered by nftables rules, and you edit those
rules in **nftgw**, a terminal UI written in Go with [Bubble Tea](https://github.com/charmbracelet/bubbletea)
and [Lip Gloss](https://github.com/charmbracelet/lipgloss). A tray icon shows the gateway's state, and
clicking it opens the TUI.

```
AppVMs ──► sys-nftgw (debian-13-nftgw, provides_network) ──► sys-firewall ──► sys-net
              table inet nftgw: rules edited in the nftgw TUI
```

The template contains:

- a **minimal** Debian base with the Qubes networking agent (`qubes-core-agent-networking`) for NAT,
  `qubes-firewall` and DNS redirection
- `nftgw` (a static Go binary) and `nftgw.service`, which loads the rules at boot
- `nftables`, `conntrack`, `xterm`, and `yad` for the tray icon
- `/etc/nftgw` added to Qubes **bind-dirs**, so the rules you make in the AppVM survive reboots

## Layout

| Path | Purpose |
|---|---|
| `src/` | Go source of nftgw: TUI, rule rendering, nft/conntrack/journal access, tray. `VERSION` sets the version shown in `--help`. |
| `flavor/nftgw/04_install_qubes_post.sh` | build hook that runs after the Qubes packages are installed: installs the packages and nftgw, enables the service |
| `flavor/nftgw/rootfs/` | files installed into the template: systemd unit, default `rules.json`, bind-dirs, menu entry, tray autostart, icons. `build.sh` compiles the binary into `rootfs/usr/bin/nftgw`. |
| `flavor/nftgw/appmenus/` | menu entries shown for the template and its qubes (nftgw, terminal) |
| `builder.yml` | qubes-builderv2 config: template `debian-13-nftgw` (dist trixie, flavor `nftgw`, options `minimal no-recommends`), Qubes packages from deb.qubes-os.org, podman executor |
| `build.sh` | compiles nftgw, sets up the builder and root podman, adds the flavor to `builder-debian`, builds the template |
| `dom0/install-nftgw-gateway.sh` | dom0: installs the RPM (local build or downloaded release), creates `sys-nftgw` |
| `.github/workflows/release.yml` | CI: builds the template RPM and publishes it on a GitHub release for `v*` tags |
| `qubes-builderv2/` | the builder checkout (created by `build.sh` if missing) |

qubes-builderv2 looks up the scripts for flavor `X` in `builder-debian/template_debian/X/`. `build.sh`
fetches `builder-debian` the normal way, with its signed tag checked, and then copies `flavor/nftgw` into
`qubes-builderv2/artifacts/sources/builder-debian/template_debian/nftgw`. `skip-git-fetch: true` keeps that copy.

## Building

Requirements in the build qube (a Fedora AppVM is fine):

- **A 60 GB private volume (at least 30 GB free).** In dom0: `qvm-volume extend <build-qube>:private 60G`.
  The builder copies the 20 GB `root.img` into the container with `podman cp`, which writes all 20 GB.
- About 4 GB RAM.
- podman, plus the builder's Python dependencies. `build.sh` installs them with `dnf` from
  `qubes-builderv2/dependencies-fedora.txt`.
- Passwordless `sudo` (the Qubes AppVM default).
- Go is optional. Without it, `build.sh` compiles nftgw in a `golang:1.24` container
  (override with `GO_IMAGE=`).

```bash
./build.sh            # compile nftgw (vet + tests) → setup → overlay flavor → build
./build.sh build      # the same, but skip setup
./build.sh overlay    # only recompile nftgw and copy the flavor into the builder
```

The result is `qubes-builderv2/artifacts/templates/rpm/qubes-template-debian-13-nftgw-4.3.0-*.noarch.rpm`.

What `build.sh` does around podman:

- **Runs as root.** Template builds mount `/dev` and loop devices, which rootless podman refuses, so the
  script runs itself again under `sudo`. At the end it gives `qubes-builderv2/`, `src/` and `flavor/` back to your user.
- **Uses the system socket.** It starts the system `podman.socket` and sets `XDG_RUNTIME_DIR=/run`, so
  that the builder's podman client finds `/run/podman/podman.sock`.
- **Moves container storage off `/`.** If `/var/lib/containers` has less than 30 GB free, it bind-mounts
  `CONTAINER_STORAGE` (default `/home/containers-root`) over it until reboot.
- **Reuses an existing image.** It copies `qubes-builder-fedora:latest` from your rootless podman storage if root doesn't have it yet.
- **Sparsifies between stages.** It runs `fetch prep`, then re-sparsifies `root.img` with `fallocate -d`, then runs `build`.

If something fails after `prep`, run just the packaging stage:

```bash
cd qubes-builderv2
sudo env XDG_RUNTIME_DIR=/run ./qb --builder-conf ../builder.yml -t debian-13-nftgw template build
```

## Installing (dom0)

```bash
qvm-run --pass-io <build-qube> 'cat /home/user/nftgw/dom0/install-nftgw-gateway.sh' > install-nftgw-gateway.sh
less install-nftgw-gateway.sh        # read it first: it runs in dom0
bash install-nftgw-gateway.sh <build-qube> sys-nftgw sys-firewall
qvm-start sys-nftgw
qvm-prefs <some-appvm> netvm sys-nftgw
```

The script expects the repo at `/home/user/nftgw` in the build qube. If you cloned it somewhere else
(for example `~/qubes-nftgw`), set `REPO_DIR` and use that path in the `qvm-run` line too:
`REPO_DIR=/home/user/qubes-nftgw bash install-nftgw-gateway.sh <build-qube>`.

The RPM is unsigned (`--nogpgcheck`). To sign it, add `sign-key` and the `sign` stage to `builder.yml`.

## Releases (GitHub Actions)

`.github/workflows/release.yml` builds the template on a GitHub runner and publishes it:

- **Push a tag** (`git tag v0.2.0 && git push origin v0.2.0`). This builds the RPM and creates a GitHub
  release `v0.2.0` with the RPM and a `SHA256SUMS` file. The tag also sets the nftgw version (`src/VERSION`).
- **Actions → "Build and publish template RPM" → Run workflow** builds without releasing. The RPM is then
  kept as a workflow artifact for 14 days.

In CI, `build.sh all` runs with the Docker executor (`ENGINE=docker`, and `BUILDER_CONF` pointing to a copy
of `builder.yml` with `type: docker`). On the runner Docker is already privileged, so the root-podman setup isn't
needed. qubes-builderv2 is pinned to a commit (`QB_COMMIT` in the workflow), and the
`qubes-builder-fedora` image is built from that checkout, not pulled from a registry. A build takes
roughly 30 to 40 minutes. The job first frees about 30 GB on the runner, because the build needs about 30 GB.

Every RPM gets a [build provenance attestation](https://docs.github.com/actions/security-for-github-actions/using-artifact-attestations),
so you can check that it was built by this workflow from this repo.

### Installing a release

dom0 has no network, so download the RPM and `SHA256SUMS` in some qube (`<download-qube>`) and verify them there:

```bash
sha256sum -c SHA256SUMS
gh attestation verify qubes-template-debian-13-nftgw-*.noarch.rpm --repo wildcommitter/qubes-nftgw
```

Then get the installer into dom0 (from a clone of this repo, or the release's source archive) and point it at the download:

```bash
RPM_GLOB='/home/user/Downloads/qubes-template-debian-13-nftgw-*.noarch.rpm' \
    bash install-nftgw-gateway.sh <download-qube> sys-nftgw sys-firewall
```

The RPM isn't GPG-signed, so the installer uses `--nogpgcheck`. The checksum and attestation are your integrity check.

## How the filtering works

- `nftgw` renders `/etc/nftgw/rules.json` into its own table, `inet nftgw`, and loads it atomically with
  `nft -f`, after an `nft -c` check. The table's forward hook runs at priority -10, before Qubes' own tables:
  - The first packet of every **new** connection from a downstream qube (interface group 2) goes through
    the rules, top to bottom. The first match decides, and if nothing matches, the **default policy** applies.
    Replies and established connections are left to conntrack.
  - A drop or reject here is final. An accept passes the packet on to Qubes' chains, so NAT,
    `qubes-firewall` and `qvm-firewall` still apply.
- Default rules (policy **drop**, and policy hits are logged): DNS to the Qubes resolvers 10.139.1.1/2 over UDP and TCP, and ping.
  A web rule (tcp 80, 443) is included but switched off.
- `nftgw.service` loads the rules at boot, after bind-dirs and before networking. If `rules.json` is
  broken, it loads a DNS-only lockdown ruleset and the unit fails, so you'll see it in `systemctl --failed`.
  Stopping the unit doesn't remove the rules. Use `sudo nftgw off` for that.
- `/etc/nftgw` is a bind-dir, so each qube made from the template keeps its own rules in `/rw/bind-dirs/etc/nftgw`.

## Using the TUI

Open **Gateway Firewall (nftgw)** from the gateway qube's menu, or click the shield in the tray,
or run `sudo nftgw` in its terminal.

### Tray icon

A shield in the system tray shows the gateway's state at a glance. It's autostarted in qubes that provide
network, and not in the template or in ordinary qubes:

| Icon | Meaning |
|---|---|
| green ✓ | rules loaded |
| red ✗ | `table inet nftgw` isn't loaded, so forwarded traffic isn't filtered by nftgw (Qubes' own filtering still applies) |
| grey ? | status unavailable, or `rules.json` is broken |

- The tooltip shows the policy, how many rules are on, how many packets hit the policy, and whether the editor is open.
- **Left click** opens the TUI in an xterm (`nftgw open`). If it's already open, it doesn't start a second one.
  The TUI holds a lock (`/run/nftgw.lock`), so two editors can't overwrite each other's changes.
- **Right click** gives a menu: *Open firewall*, or *Hide this icon* for this session.

The icon is drawn by `yad --notification`, a classic XEmbed tray icon, which the Qubes GUI agent forwards
to dom0's panel. Qubes draws a border around it in the qube's label colour, as it does for every tray icon.
`nftgw tray` updates the icon and tooltip every 3 seconds. It reads the counters through `sudo -n`, which
is passwordless in Qubes.

| Tab | What it shows |
|---|---|
| **1 Rules** | the rule list with live packet and byte counters, plus the default policy row. Changes are staged until you press `A`. |
| **2 Connections** | conntrack entries. Rows marked ⇄ come from downstream qubes (read from QubesDB `/connected-ips`). |
| **3 Log** | kernel log lines from rules with logging on (✎), and from the policy when `L` is on, newest first |

| Keys | |
|---|---|
| `n` / `enter` / `d` | new, edit and delete a rule |
| `space` / `c` / `K` `J` | enable or disable, duplicate, move up or down |
| `p` / `L` | switch the default policy between drop and accept / log policy hits |
| `a` (Connections, Log) | create an allow rule pre-filled from the selected entry, the quick way to unblock something you saw dropped |
| `A` / `R` | apply and save / throw away staged changes |
| `?` / `q` | help / quit (asks first if there are unapplied changes) |

Rule fields: action (accept, drop, reject), protocol (any, tcp, udp, icmp), source and destination (empty, an IP,
a CIDR or a comma-separated list, all IPv4 or all IPv6), ports (tcp/udp only: `443`, `80,443`, `6000-6010`),
a comment, and logging. All input is validated before it reaches nft.

Commands for scripts:

```bash
sudo nftgw status          # counters per rule
nftgw open                 # open the TUI in a terminal window (what the tray icon and menu entry run)
nftgw tray --anywhere      # run the tray icon by hand, even outside a gateway qube
nftgw render               # print the nft script for rules.json
sudo nftgw apply           # load rules.json
sudo nftgw off             # remove the nftgw table (Qubes' own filtering still applies)
nftgw --dry-run --config /tmp/r.json    # try the TUI without root; nothing is loaded
```

Development: `cd src && go test ./...`. The tests cover validation (including injection attempts),
rendering, and the main TUI flows driven through the Bubble Tea model.


#!/bin/sh
# Build a minimal Alpine microvm image for the wash-vm/vm harness (docs/NET.md
# §8.4). For B0 the image is an Alpine-minirootfs initramfs + a static guest
# agent, booted with Alpine's vmlinuz-virt; no apk/virt tools required on the
# host. Later phases swap to a baked qcow2 + 9p dev-share.
#
# Outputs: out/vm/vmlinuz, out/vm/initramfs.gz  (git-ignored build artifacts)
set -eu

ALPINE_VER="${ALPINE_VER:-3.23.0}"
ARCH=x86_64
MIRROR="https://dl-cdn.alpinelinux.org/alpine/latest-stable/releases/${ARCH}"

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
OUT="$ROOT_DIR/out/vm"
BUILD="$OUT/build"
mkdir -p "$BUILD"

# Base rootfs = Alpine + NetworkManager (the type-2 backend, docs/NET.md §5) +
# linux-virt (so the kernel AND its modules — virtio_net for the NICs, 8021q,
# bridge — come from the SAME package and always match). The host has no apk, so
# we render the rootfs in a throwaway Alpine container and export it. Cached;
# rebuilt only when this package set changes.
# Service set: NetworkManager + OpenRC (the image now boots via OpenRC, not a
# hand-rolled /init). We ship custom minimal /etc/init.d scripts (below) rather
# than the distro *-openrc subpackages: those pull in alpine-base's disk-oriented
# sysinit services (need sysfs / localmount / fsck) that don't apply to a
# run-from-RAM initramfs. openrc itself gives us runlevels + supervise-daemon.
# linux-lts (not -virt): the virt kernel ships no 802.11 stack, and the wifi
# e2e needs mac80211_hwsim + mac80211/cfg80211. lts still has virtio_net etc.
NM_PKGS="networkmanager networkmanager-cli networkmanager-wifi dbus polkit wpa_supplicant eudev linux-lts bash openrc hostapd iw dnsmasq"
# Storage tooling for the wash-disks real-kernel gate (wash-vm/vm/disks_test.go):
# mdadm (software RAID), lvm2 (PV/VG/LV), btrfs-progs, e2fsprogs (mkfs.ext4).
# Small + broadly useful, so baked unconditionally. ZFS is heavy and its kmod is
# ABI-pinned to linux-lts, so it's opt-in via WASH_VM_ZFS=1.
# sudo: wash-priv escalates via `sudo -S`, so the privileged "Scan volumes"
# (LVM/btrfs/ZFS topology) needs it. The guest desktop runs as the unprivileged
# 'wash' user, so without sudo priv has nothing to escalate through.
STORAGE_PKGS="mdadm lvm2 btrfs-progs e2fsprogs sudo"
# openssh (client + server): the wash-remote two-VM e2e (docs/REMOTE.md)
# brings up host B's wash-router over a real ssh -L from host A. Tiny, and the
# server is inert until the harness starts sshd, so it's baked unconditionally.
# openssh: the wash-remote relay + wash-to-wash SFTP data channel. fuse3:
# fusermount3 + the fuse kmod, so a wash-to-wash mount can FUSE-mount a remote
# tree locally (docs/MOUNT.md). linux-lts ships CONFIG_FUSE=m; we modprobe it at
# boot below.
REMOTE_PKGS="openssh fuse3"
ZFS_PKGS=""
if [ "${WASH_VM_ZFS:-0}" = "1" ]; then
  ZFS_PKGS="zfs zfs-lts"
fi
# wash-vmlogin runs su as nobody so the guest validates the password.
# Alpine's base busybox lacks the dedicated helper for that operation.
PKGS="$NM_PKGS $STORAGE_PKGS $REMOTE_PKGS busybox-suid $ZFS_PKGS"
# The guest runs the wash desktop as the unprivileged 'wash' user (in the netdev
# group so NM/polkit lets it manage networking — see 49-wash-nm.rules).
# Create the wash user AND give it a real shadow password ("wash"): the login
# front authenticates via su(1)/shadow (same mechanism as wash-login), not a
# hardcoded credential, so the account needs a password busybox su can validate.
WASH_USER_SETUP="addgroup -S netdev 2>/dev/null; adduser -D -h /home/wash -s /bin/bash -G netdev wash; echo 'wash:wash' | chpasswd"
ROOTFS_TAR="$BUILD/alpine-nm.tar"
PKG_MARK="$BUILD/.alpine-nm.pkgs"
RENDER_VER="6-openssh" # bump to force a re-render when this setup changes (added openssh)
if [ ! -f "$ROOTFS_TAR" ] || [ "$(cat "$PKG_MARK" 2>/dev/null)" != "$ALPINE_VER:$RENDER_VER:$PKGS" ]; then
  echo ">> rendering Alpine+NM+OpenRC rootfs via Docker (host has no apk)"
  command -v docker >/dev/null || { echo "!! docker required to build the NM rootfs" >&2; exit 1; }
  docker rm -f washnm-build >/dev/null 2>&1 || true
  docker run --name washnm-build "alpine:${ALPINE_VER%.*}" \
    sh -c "apk add --no-cache $PKGS && $WASH_USER_SETUP" >/dev/null
  docker export washnm-build -o "$ROOTFS_TAR"
  docker rm washnm-build >/dev/null
  printf '%s' "$ALPINE_VER:$RENDER_VER:$PKGS" > "$PKG_MARK"
fi

# shellcheck source=scripts/lib/wash-vm-payload.sh
. "$ROOT_DIR/scripts/lib/wash-vm-payload.sh"

# Core payload (agent + setuid-root netd trampoline) + the NM-backend CLIs this
# image ships: washnet-nmprobe (B4b godbus→NM smoke check), -apply (UCI→NM
# keyfiles→live NM), -read, -cc. The multicall wash is the real payload and must
# be pre-built (make multicall).
wvm_build_core "$BUILD" "$ROOT_DIR" "$ARCH"
wvm_build_cli "$BUILD" "$ROOT_DIR" "$ARCH" washnet-nmprobe washnet-apply washnet-read washnet-cc washnet-wifi
WASH_BIN="$(wvm_require_multicall "$ROOT_DIR")"

echo ">> assembling rootfs"
RFS="$BUILD/root"
rm -rf "$RFS"
mkdir -p "$RFS"
tar -C "$RFS" -xf "$ROOTFS_TAR"
# Preserve Alpine's su helper across unprivileged extraction and cpio
# packing. The packer needs owner read access and sets guest ownership.
chmod 4511 "$RFS/bin/bbsuid"
# Kernel comes from the same linux-lts package as the in-rootfs modules.
cp "$RFS/boot/vmlinuz-lts" "$OUT/vmlinuz"
# linux-lts drags in ~900M of linux-firmware + a /boot we don't need in the
# RAM-backed initramfs: a virtual (hwsim) + virtio box needs no device firmware,
# and the kernel is booted from $OUT/vmlinuz, not /boot. Drop both so the image
# stays ~200M instead of >1G (which wouldn't fit the VM's RAM).
rm -rf "$RFS/lib/firmware" "$RFS/boot"

# Make NM actually manage the eth NICs: keyfile-only plugin (don't defer to
# Alpine's /etc/network/interfaces via ifupdown) + explicitly manage everything.
# Without this NM reports the devices "unmanaged" and won't apply our profiles.
mkdir -p "$RFS/etc/NetworkManager/conf.d"
cat > "$RFS/etc/NetworkManager/conf.d/10-wash.conf" <<'NMCONF'
[main]
plugins=keyfile
# Don't auto-create a "Wired connection N" per NIC: those would hold eth1/eth2/
# eth3 and conflict when wash applies a bridge-port / vlan onto them. wash owns
# the config; an unconfigured NIC just sits managed+disconnected until applied.
no-auto-default=*

[keyfile]
# wlan1 is the wifi e2e's hostapd AP radio (hwsim radios=2 → wlan0 station,
# wlan1 AP); keep NM + the global supplicant off it so hostapd owns it cleanly.
# wlan0 stays managed as the station wash connects.
unmanaged-devices=interface-name:wlan1

[device]
match-device=interface-name:eth*
managed=1
NMCONF

# Polkit rule: the guest is headless — no logind session, no auth agent — so
# NM's authorization checks (network-control to activate a bridge/vlan,
# settings.modify.system to write a profile) have nothing to prompt and fail with
# "Authorization request cancelled". Authorize every NetworkManager action for
# root AND the netdev group (the 'wash' user is a member), so the unprivileged
# desktop can still drive commit-confirm. (NM 1.54's auth-polkit=false bypass is
# not honoured from conf.d here, so we run a real polkitd + this rule instead.)
mkdir -p "$RFS/etc/polkit-1/rules.d"
cat > "$RFS/etc/polkit-1/rules.d/49-wash-nm.rules" <<'PKRULE'
polkit.addRule(function (action, subject) {
  if (action.id.indexOf("org.freedesktop.NetworkManager.") === 0 &&
      (subject.user === "root" || subject.isInGroup("netdev"))) {
    return polkit.Result.YES;
  }
});
PKRULE

# D-Bus bus policy: separate from polkit, the system bus's own send-policy
# decides whether a message even REACHES NetworkManager. By default only root may
# send to org.freedesktop.NetworkManager; the unprivileged 'wash' netd (uid 1000)
# gets "Rejected send message" on ReloadConnections/Activate. Allow the netdev
# group to send to NM (polkit still gates the privileged actions — see above).
mkdir -p "$RFS/etc/dbus-1/system.d"
cat > "$RFS/etc/dbus-1/system.d/wash-nm.conf" <<'DBUSCONF'
<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <policy group="netdev">
    <allow send_destination="org.freedesktop.NetworkManager"/>
    <allow receive_sender="org.freedesktop.NetworkManager"/>
  </policy>
</busconfig>
DBUSCONF

install -Dm755 "$BUILD/washnet-nmprobe" "$RFS/usr/bin/washnet-nmprobe"
install -Dm755 "$BUILD/washnet-apply" "$RFS/usr/bin/washnet-apply"
install -Dm755 "$BUILD/washnet-read" "$RFS/usr/bin/washnet-read"
install -Dm755 "$BUILD/washnet-cc" "$RFS/usr/bin/washnet-cc"
install -Dm755 "$BUILD/washnet-wifi" "$RFS/usr/bin/washnet-wifi"

# Bake the agent + multicall + per-app symlinks, and the setuid-root netd
# trampoline (cpio -R 0:0 below makes it root-owned so the setuid bit grants
# root). Shared with every distro image — see scripts/lib/wash-vm-payload.sh.
wvm_stage_payload "$RFS" "$BUILD" "$WASH_BIN"

# Put wash-router on the default PATH so a non-login ssh session can run it
# (the wash-remote e2e: A's com.wash.remote does `ssh B wash-router …`). The
# multicall dispatches on argv[0], so this symlink (basename wash-router) runs
# the router. /usr/lib/wash is NOT on the bare sshd PATH (/usr/bin:/bin), hence
# the /usr/bin entry.
ln -sf ../lib/wash/wash "$RFS/usr/bin/wash-router"

# Same for wash-fswatchd: the wash-to-wash mount's watch channel runs
# `ssh B wash-fswatchd` (com.wash.fswatch on A opens it), so it must be on the
# bare sshd PATH too. (The SFTP data channel uses the sftp subsystem, no PATH.)
ln -sf ../lib/wash/wash "$RFS/usr/bin/wash-fswatchd"

# fusermount3 must be setuid-root: go-fuse (the unprivileged desktop user) opens
# /dev/fuse then execs fusermount3 to do the privileged mount(2) (CAP_SYS_ADMIN).
# Alpine's fuse3 doesn't ship it setuid; force the bit. cpio -R 0:0 below makes
# it root-owned, so the setuid bit then grants root (same mechanism as the netd
# trampoline). Without this a wash-to-wash mount fails "fusermount exited 256".
[ -e "$RFS/usr/bin/fusermount3" ] && chmod u+s "$RFS/usr/bin/fusermount3"

# sudoers for the unprivileged 'wash' desktop user: NOPASSWD so wash-priv's
# `sudo -S` escalation works in this headless demo VM without PAM/shadow setup
# (the privileged "Scan volumes" needs root for the LVM/btrfs/ZFS reports).
# Demo-image only — a real install gates this behind the user's password.
mkdir -p "$RFS/etc/sudoers.d"
echo 'wash ALL=(ALL) NOPASSWD: ALL' > "$RFS/etc/sudoers.d/wash"
chmod 0440 "$RFS/etc/sudoers.d/wash"
# Restore sudo's setuid bit: the rootfs tar is extracted as the (non-root) build
# user, which strips setuid; cpio -R 0:0 then makes it root-owned, so 4755 here
# gives a working root-setuid sudo in the guest.
[ -e "$RFS/usr/bin/sudo" ] && chmod 4755 "$RFS/usr/bin/sudo"

# --- boot: busybox-init → OpenRC (docs/NET.md §8.4) -------------------------
# The kernel runs /init from the initramfs; we exec busybox init, which reads
# /etc/inittab and hands the runlevels to OpenRC. early.sh does the imperative
# run-from-RAM bring-up OpenRC's disk sysinit can't; the daemons are OpenRC
# services (supervise-daemon, so they restart on exit).
ln -sf /bin/busybox "$RFS/sbin/init"

cat > "$RFS/init" <<'INIT'
#!/bin/sh
exec /sbin/init
INIT
chmod +x "$RFS/init"

cat > "$RFS/etc/inittab" <<'INITTAB'
::sysinit:/etc/wash-early.sh
::sysinit:/sbin/openrc sysinit
::sysinit:/sbin/openrc boot
::wait:/sbin/openrc default
::ctrlaltdel:/sbin/reboot
::shutdown:/sbin/openrc shutdown
INITTAB

cat > "$RFS/etc/wash-early.sh" <<'EARLY'
#!/bin/sh
# Imperative bring-up for the run-from-RAM initramfs — the bits OpenRC's
# disk-oriented sysinit would normally handle: core mounts, PTYs, kernel
# modules, udev. (Daemons are OpenRC services; see /etc/init.d/wash-*.)
mount -t proc proc /proc 2>/dev/null
mount -t sysfs sys /sys 2>/dev/null
mount -t devtmpfs dev /dev 2>/dev/null
mount -t tmpfs tmpfs /run 2>/dev/null
# /tmp must be world-writable+sticky so the unprivileged 'wash' router can bind
# its control socket (/tmp/wash-<uid>.sock).
mkdir -p /tmp && chmod 1777 /tmp
mkdir -p /dev/pts /dev/shm /run/openrc /run/dbus /run/NetworkManager \
         /var/lib/NetworkManager /etc/NetworkManager/system-connections
# netd runs as 'wash' and writes NM keyfiles here, so the dir must be wash-owned
# (0700 keeps the connection files non-world-readable, as NM requires).
chown wash /etc/NetworkManager/system-connections 2>/dev/null
chmod 0700 /etc/NetworkManager/system-connections 2>/dev/null
# The initramfs is packed root-owned (cpio -R 0:0, for the reserved-id trust),
# which also resets the wash home; chown it back so the desktop can write its
# config (~/.config/wash etc.).
mkdir -p /home/wash && chown -R wash /home/wash 2>/dev/null
mount -t devpts -o gid=5,mode=620,ptmxmode=666 devpts /dev/pts 2>/dev/null
[ -e /dev/ptmx ] || ln -s pts/ptmx /dev/ptmx
mount -t tmpfs shm /dev/shm 2>/dev/null
for m in virtio_net 8021q bridge fuse; do modprobe "$m" 2>/dev/null; done
# Relax /dev/fuse: devtmpfs creates it 0600 root:root, and this minimal init
# doesn't run udev rules for already-loaded modules, so the unprivileged desktop
# user couldn't fusermount a wash-to-wash mount. World-rw matches the udev rule
# fuse3 would install. No-op if the fuse module didn't load.
[ -e /dev/fuse ] && chmod 666 /dev/fuse 2>/dev/null
# Storage modules for the wash-disks gate: virtio_blk surfaces the qemu scratch
# disks (/dev/vd*); the rest back md/LVM/btrfs/ZFS. modprobe is a no-op when a
# module is built-in or absent (e.g. zfs in a non-WASH_VM_ZFS image).
for m in virtio_blk dm-mod md-mod raid0 raid1 raid10 raid456 btrfs zfs; do modprobe "$m" 2>/dev/null; done
ip link set lo up 2>/dev/null
[ -s /etc/machine-id ] || dbus-uuidgen --ensure=/etc/machine-id 2>/dev/null
# udev so NM will manage the NICs (otherwise reason 71, "not initialized by udev").
/sbin/udevd --daemon 2>/dev/null
udevadm trigger --action=add 2>/dev/null
udevadm settle --timeout=10 2>/dev/null
# The router owns the single virtio data-plane fd and must be re-run on every
# host (re)connect — semantics OpenRC's start-stop-daemon mishandled (it
# multi-started the loop, racing to open the exclusive fd → fork-storm → OOM).
# So supervise it with a plain backgrounded loop, exactly as the proven legacy
# init did; it's orphaned to init (pid 1) when this script exits. The normal
# daemons (dbus/polkit/NetworkManager/agent) are OpenRC services.
/sbin/wash-router-launch &
EARLY
chmod +x "$RFS/etc/wash-early.sh"

# --- OpenRC services --------------------------------------------------------
mkdir -p "$RFS/etc/init.d"

cat > "$RFS/etc/init.d/dbus" <<'SVC'
#!/sbin/openrc-run
description="D-Bus system message bus"
supervisor="supervise-daemon"
command="/usr/bin/dbus-daemon"
command_args="--system --nofork --nopidfile"
respawn_delay=1
start_pre() { mkdir -p /run/dbus; [ -s /etc/machine-id ] || dbus-uuidgen --ensure=/etc/machine-id; }
SVC

cat > "$RFS/etc/init.d/polkit" <<'SVC'
#!/sbin/openrc-run
description="polkit authorization daemon"
supervisor="supervise-daemon"
command="/usr/lib/polkit-1/polkitd"
command_args="--no-debug"
respawn_delay=1
depend() { need dbus; }
start_pre() { mkdir -p /run/polkit-1 /var/lib/polkit-1; }
SVC

cat > "$RFS/etc/init.d/networkmanager" <<'SVC'
#!/sbin/openrc-run
description="NetworkManager"
supervisor="supervise-daemon"
command="/usr/sbin/NetworkManager"
command_args="--no-daemon"
output_log="/run/nm.log"
error_log="/run/nm.log"
respawn_delay=1
depend() { need dbus; after polkit; }
start_pre() {
	mkdir -p /run/NetworkManager /var/lib/NetworkManager /etc/NetworkManager/system-connections
	# NM drives wifi through wpa_supplicant's D-Bus interface. Start a global
	# (-u) instance up front so any radio (e.g. the wifi e2e's hwsim wlan) is
	# immediately usable, instead of racing on dbus activation.
	pidof wpa_supplicant >/dev/null 2>&1 || /sbin/wpa_supplicant -u -s -B
}
SVC

cat > "$RFS/etc/init.d/wash-agent" <<'SVC'
#!/sbin/openrc-run
description="wash-vm control-plane agent (ttyS1)"
supervisor="supervise-daemon"
command="/sbin/washvm-agent"
command_args="/dev/ttyS1"
respawn_delay=1
SVC

# Launcher: sets the desktop's environment (NM backend + a real shell for
# wash-term) and RE-RUNS the login front forever. wash-vmlogin owns the data
# plane, authenticates one browser, then forks wash-router AS the authed user
# (wash-vm/UNIFY.md) — replacing the old hardcoded `su -m wash`. It stays root
# (so it can setuid to the resolved user, preserving the netdev supplementary
# group that gates NetworkManager); the forked router runs unprivileged. The
# front exits when the data plane drops (browser gone / between sessions); the
# loop retries until the next browser attaches.
#
# Real auth: wash-vmlogin's default backend is su(1)/shadow over a PTY — the
# same mechanism as wash-login. Log in as wash / wash (the wash user's shadow
# password, set above). resolveCredential re-derives wash's real uid/gid/groups
# from /etc/passwd so the netdev group (NM access) is preserved.
cat > "$RFS/sbin/wash-router-launch" <<'LAUNCH'
#!/bin/sh
export WASH_NETD_BACKEND=nm
export SHELL=/bin/bash HOME=/home/wash TERM=xterm-256color
export PATH="/usr/bin:/bin:/usr/sbin:/sbin:/usr/lib/wash"
# Wait for the data chardev (created when the host attaches it in Launch).
i=0; while [ ! -e /dev/vport0p1 ] && [ "$i" -lt 600 ]; do i=$((i+1)); sleep 0.1; done
while :; do
  /usr/lib/wash/wash-vmlogin \
    --transport=virtio-console:/dev/vport0p1 \
    --apps-dir=/usr/lib/wash >> /run/wash-router.log 2>&1
  echo "wash-vmlogin exited rc=$? — respawn in 1s" >> /run/wash-router.log
  sleep 1
done
LAUNCH
chmod +x "$RFS/sbin/wash-router-launch"

chmod +x "$RFS"/etc/init.d/dbus "$RFS"/etc/init.d/polkit "$RFS"/etc/init.d/networkmanager \
         "$RFS"/etc/init.d/wash-agent

# Runlevels: agent in boot (up early, for washvm-run's WaitReady), the daemons
# in default. OpenRC orders them by the depend() chains above. (The router is a
# supervised loop launched from wash-early.sh, not an OpenRC service — see above.)
for rl in sysinit boot default shutdown; do mkdir -p "$RFS/etc/runlevels/$rl"; done
ln -sf /etc/init.d/wash-agent      "$RFS/etc/runlevels/boot/wash-agent"
ln -sf /etc/init.d/dbus            "$RFS/etc/runlevels/default/dbus"
ln -sf /etc/init.d/polkit          "$RFS/etc/runlevels/default/polkit"
ln -sf /etc/init.d/networkmanager  "$RFS/etc/runlevels/default/networkmanager"

wvm_pack_initramfs "$RFS" "$OUT/initramfs.gz"

echo ">> done:"
ls -lh "$OUT/vmlinuz" "$OUT/initramfs.gz"

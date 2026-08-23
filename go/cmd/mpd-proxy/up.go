package main

import (
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/miekg/dns"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
)

const (
	mpdSubnet  = "10.163.0.0/16"
	clientAddr = "10.163.0.1" // the Mac in 10.163.0.0/24, the net dedicated to WireGuard endpoints (VMs' wg0 sit at .NNN)
	dnsListen  = "127.0.0.1:5354"
)

// upOptions are `up`'s flags.
type upOptions struct {
	// disableFilter drops the inbound guard (filter.go) for this run. It
	// exists only to rule the filter out while chasing a dropped connection:
	// with it off, the host is reachable from every VM peer, so it is never a
	// mode to leave running — hence the loud warning rather than a quiet
	// toggle.
	disableFilter bool
	// debug logs every DNS query and answer, and turns wireguard-go's own
	// logging up to verbose (handshakes, keepalives, peer state).
	debug bool
}

// runUp brings the whole proxy up in the foreground: create the tun, the
// route, and the split-DNS hook (the root bits), drop root, then start the
// DNS forwarder + the control socket as the invoking user and block until
// Ctrl-C. Every control command is logged — the ops are rare, so there's no
// reason to be quiet.
func runUp(opts upOptions) error {
	disableFilter := opts.disableFilter
	if opts.debug {
		wgLogLevel = device.LogLevelVerbose
		log.Printf("debug: logging every DNS query and WireGuard event")
	}
	// The version is the first thing in the log, so a saved log always says
	// which build produced it — the ask that made this a startup line.
	log.Printf("mpd-proxy %s", version)

	// Privsep is not optional: refuse to start when there is no user to drop
	// to. Under sudo the invoking user arrives in SUDO_UID; bare root has
	// none and is refused — mpd-proxy is always started by hand via sudo.
	uid, gid := invokingUID(), invokingGID()
	if os.Geteuid() == 0 && uid == 0 {
		return fmt.Errorf("no user to drop privileges to — run via sudo, not as bare root")
	}

	priv, err := wgtypes.GeneratePrivateKey()
	if err != nil {
		return err
	}

	// --- Privileged setup: the tun, the route and the DNS hook are the only root bits. ---
	dev, err := tun.CreateTUN(tunName, 1420)
	if err != nil {
		return fmt.Errorf("create tun %s (run under sudo?): %w", tunName, err)
	}
	utunName, _ := dev.Name()
	// The guard sits between WireGuard's decrypt and the kernel: VMs are
	// assumed compromised, so only replies to Mac-initiated traffic may
	// come in — a VM must never reach a listener on the Mac (filter.go).
	// --disable-wg-filter removes it for the run; loud, because with it off
	// any VM can open a connection to a service on the Mac.
	device := dev
	guardNote := "inbound guard: VM-initiated connections dropped"
	if disableFilter {
		guardNote = "inbound guard: DISABLED (--disable-wg-filter)"
		log.Printf("⚠ WARNING: WireGuard inbound guard DISABLED — this host is reachable from every VM peer. Debugging only; do not leave running.")
	} else {
		device = guardInbound(dev)
	}
	tn, err := NewTunnel(device, priv, 0)
	if err != nil {
		return err
	}
	defer tn.Close() // closing the tun also drops its address + route
	log.Printf("%s up (%s)", utunName, guardNote)

	// A point-to-point tun needs an address before the kernel will route a
	// subnet into it.
	if err := assignAddr(utunName, clientAddr); err != nil {
		return err
	}
	log.Printf("address %s on %s", clientAddr, utunName)

	if err := addRoute(mpdSubnet, utunName); err != nil {
		return err
	}
	log.Printf("route %s → %s", mpdSubnet, utunName)

	if err := ensureResolver(utunName); err != nil {
		return err
	}

	// --- Drop root: everything that needs privilege is done. From here on
	// the process runs as the invoking user — the DNS forwarder and control
	// socket below are created unprivileged, so the socket is born user-owned
	// and nothing is ever served as root. A failed drop is fatal: serving as
	// root is not a mode we run in.
	if err := dropPrivileges(uid, gid); err != nil {
		return fmt.Errorf("dropping privileges: %w", err)
	}
	log.Printf("dropped root → uid %d", uid)

	// --- DNS forwarder on a high port. ---
	fwd := NewForwarder()
	fwd.debug = opts.debug
	dnsSrv := &dns.Server{Addr: dnsListen, Net: "udp", Handler: fwd}
	go func() {
		if err := dnsSrv.ListenAndServe(); err != nil {
			log.Fatalf("dns %s: %v", dnsListen, err)
		}
	}()
	defer dnsSrv.Shutdown()
	log.Printf("DNS forwarder on %s (routed mpd.test zones only — no upstream)", dnsListen)

	// --- Control socket in the user's own ~/.mpd-virt/proxy/. ---
	socketPath, err := socketPathFor(uid)
	if err != nil {
		return err
	}
	_ = os.Remove(socketPath)
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: socketPath, Net: "unix"})
	if err != nil {
		return err
	}
	defer ln.Close()
	defer os.Remove(socketPath)
	_ = os.Chmod(socketPath, 0o600) // sockets inherit the umask; tighten to owner-only

	ctrl := NewController(priv, tn, fwd, uid)
	go ctrl.Serve(ln)
	log.Printf("control socket %s (uid %d may connect)", socketPath, uid)

	log.Printf("mpd-proxy up on %s — logging all control commands. Ctrl-C to stop.", utunName)
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	log.Println("shutting down")
	return nil
}

// socketPathFor is ~/.mpd-virt/proxy/socket for the invoking user — inside
// mpd-virt's own state directory, since mpd-virt is the only client. Runs
// after the privilege drop, so plain Mkdir yields user-owned dirs with no
// chown dance. The proxy/ dir is 0700: no other user can even reach the
// socket, a filesystem wall in front of the per-connection peer-uid gate
// (and unlike /tmp, nobody else can play games with the path, and macOS's
// periodic /tmp cleanup can't reap a long-lived socket). The home comes
// from the user database, not $HOME — sudo may leave $HOME at root's.
func socketPathFor(uid int) (string, error) {
	u, err := user.LookupId(strconv.Itoa(uid))
	if err != nil || u.HomeDir == "" {
		return "", fmt.Errorf("resolving home of uid %d for the control socket: %v", uid, err)
	}
	root := filepath.Join(u.HomeDir, ".mpd-virt")
	if err := os.Mkdir(root, 0o755); err != nil && !os.IsExist(err) {
		return "", err
	}
	dir := filepath.Join(root, "proxy")
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return "", err
	}
	// Re-assert the mode on every start — this dir is ours.
	if err := os.Chmod(dir, 0o700); err != nil {
		return "", fmt.Errorf("chmod %s: %w", dir, err)
	}
	return filepath.Join(dir, "socket"), nil
}

// invokingUID/GID recover the real user behind sudo, for the privsep drop.
func invokingUID() int { return sudoInt("SUDO_UID", os.Getuid()) }
func invokingGID() int { return sudoInt("SUDO_GID", os.Getgid()) }

func sudoInt(env string, fallback int) int {
	if s := os.Getenv(env); s != "" {
		if n, err := strconv.Atoi(s); err == nil {
			return n
		}
	}
	return fallback
}

// dropPrivileges lowers the process to uid/gid once the root-only setup is
// done — the OpenSSH-style "root for a few syscalls, then run as you".
func dropPrivileges(uid, gid int) error {
	if os.Geteuid() != 0 {
		return nil // not root; nothing to drop
	}
	if err := syscall.Setgroups([]int{gid}); err != nil {
		return fmt.Errorf("setgroups: %w", err)
	}
	if err := syscall.Setgid(gid); err != nil {
		return fmt.Errorf("setgid: %w", err)
	}
	if err := syscall.Setuid(uid); err != nil {
		return fmt.Errorf("setuid: %w", err)
	}
	return nil
}

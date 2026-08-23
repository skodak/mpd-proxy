//go:build darwin

package main

import (
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// macOS half of the privileged setup. The kernel picks the utun number; the
// address and route are set with the BSD tools; split DNS is the
// /etc/resolver hook, which survives restarts and is removed by `uninstall`.

const (
	tunName      = "utun" // the kernel appends the next free number
	resolverPath = "/etc/resolver/mpd.test"
	// launchdPath is where a LaunchDaemon would live. Boot start is not
	// planned — mpd-proxy is a hand-started CLI tool for developers — but
	// uninstall still sweeps the path in case someone hand-rolled one.
	launchdPath = "/Library/LaunchDaemons/test.mpd-proxy.plist"
)

// assignAddr gives the utun the host's overlay address (local == peer for a
// host-style point-to-point link), which is what makes a subnet route into
// the interface actually take.
func assignAddr(iface, addr string) error {
	out, err := exec.Command("ifconfig", iface, "inet", addr, addr, "alias").CombinedOutput()
	if err != nil {
		return fmt.Errorf("ifconfig %s %s: %v: %s", iface, addr, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// addRoute sends a destination subnet into the utun with one route command —
// the whole 10.163.0.0/16, so every VM's /24 is covered without per-VM routes.
func addRoute(cidr, iface string) error {
	out, err := exec.Command("/sbin/route", "-n", "add", "-net", cidr, "-interface", iface).CombinedOutput()
	if err != nil {
		return fmt.Errorf("route add %s → %s: %v: %s", cidr, iface, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ensureResolver installs the /etc/resolver hook that points *.mpd.test at
// the forwarder. Part of the privileged setup: written only when missing or
// different, so ordinary restarts never touch it; `uninstall` removes it.
func ensureResolver(_ string) error {
	host, port, err := net.SplitHostPort(dnsListen)
	if err != nil {
		return err
	}
	content := fmt.Sprintf("nameserver %s\nport %s\n", host, port)
	if cur, err := os.ReadFile(resolverPath); err == nil && string(cur) == content {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(resolverPath), 0o755); err != nil {
		return fmt.Errorf("create %s: %w", filepath.Dir(resolverPath), err)
	}
	if err := os.WriteFile(resolverPath, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write %s (run under sudo?): %w", resolverPath, err)
	}
	flushDNSCache()
	log.Printf("installed %s (nameserver %s port %s)", resolverPath, host, port)
	return nil
}

// flushDNSCache makes macOS consult the resolver hook right away.
func flushDNSCache() {
	_ = exec.Command("dscacheutil", "-flushcache").Run()
	_ = exec.Command("killall", "-HUP", "mDNSResponder").Run()
}

// uninstallPlatform removes what `up` leaves behind on macOS: a LaunchDaemon
// if one was ever installed, and the /etc/resolver hook.
func uninstallPlatform() error {
	if _, err := os.Stat(launchdPath); err == nil {
		_ = exec.Command("launchctl", "unload", launchdPath).Run()
		if err := os.Remove(launchdPath); err != nil {
			return fmt.Errorf("remove %s: %w", launchdPath, err)
		}
		fmt.Printf("removed %s\n", launchdPath)
	}
	switch err := os.Remove(resolverPath); {
	case err == nil:
		fmt.Printf("removed %s\n", resolverPath)
	case os.IsNotExist(err):
		fmt.Printf("%s already absent\n", resolverPath)
	default:
		return fmt.Errorf("remove %s: %w", resolverPath, err)
	}
	flushDNSCache()
	return nil
}

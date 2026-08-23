//go:build linux

package main

import (
	"fmt"
	"log"
	"os/exec"
	"strings"
)

// Linux half of the privileged setup. The tun gets a fixed name; address and
// route are set with iproute2; split DNS is a per-link setting on the tun in
// systemd-resolved, so it disappears with the interface and `uninstall` has
// nothing to remove.

const tunName = "mpdwg0"

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// assignAddr puts the host's overlay address on the tun and brings it up.
func assignAddr(iface, addr string) error {
	if err := run("ip", "addr", "add", addr+"/32", "dev", iface); err != nil {
		return err
	}
	return run("ip", "link", "set", "dev", iface, "up")
}

// addRoute sends the whole 10.163.0.0/16 into the tun, so every VM's /24 is
// covered without per-VM routes.
func addRoute(cidr, iface string) error {
	return run("ip", "route", "add", cidr, "dev", iface)
}

// ensureResolver points *.mpd.test at the forwarder through systemd-resolved:
// the tun gets the forwarder as its only DNS server and "~mpd.test" as a
// routing-only domain, so only those queries go there and nothing else on the
// host changes. Per-link, so it dies with the tun.
func ensureResolver(iface string) error {
	if err := run("resolvectl", "dns", iface, dnsListen); err != nil {
		return fmt.Errorf("%w (needs systemd-resolved)", err)
	}
	if err := run("resolvectl", "domain", iface, "~"+mpdDomain); err != nil {
		return err
	}
	if err := run("resolvectl", "default-route", iface, "false"); err != nil {
		return err
	}
	flushDNSCache()
	log.Printf("resolved: %s → %s on %s", mpdDomain, dnsListen, iface)
	return nil
}

func flushDNSCache() { _ = exec.Command("resolvectl", "flush-caches").Run() }

// uninstallPlatform: nothing is left behind on Linux once the process is gone.
func uninstallPlatform() error {
	flushDNSCache()
	return nil
}

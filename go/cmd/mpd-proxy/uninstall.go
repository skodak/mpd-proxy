package main

import (
	"fmt"
	"os"
	"os/exec"
)

// runUninstall removes mpd-proxy's host-side plumbing: it stops a running
// instance (its tun and route are ephemeral — they vanish with the process)
// and removes whatever the platform leaves behind (macOS: the /etc/resolver
// hook and a LaunchDaemon if one was installed; Linux: nothing). Needs root,
// like `up`. No VM data is touched; reinstall by running `sudo mpd-proxy up`
// again.
func runUninstall() error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("uninstall needs root — run: sudo mpd-proxy uninstall")
	}

	// Stop a running instance so its tun, route, and DNS forwarder go away.
	// -f matches the full command line, so any process whose argv contains
	// "mpd-proxy up" is fair game — acceptably blunt for an uninstall.
	_ = exec.Command("pkill", "-f", "mpd-proxy up").Run()

	if err := uninstallPlatform(); err != nil {
		return err
	}

	fmt.Println("mpd-proxy uninstalled — host-side plumbing removed, VM data untouched.")
	fmt.Println("Reinstall by running `sudo mpd-proxy up`.")
	return nil
}

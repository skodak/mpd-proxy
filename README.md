# mpd-proxy

The privileged helper for [mpd-virt](https://github.com/mutms/mpd-virt):
one WireGuard tunnel plus split DNS, so every `*.mpd.test` site on your
[mpd](https://github.com/mutms/mpd) VMs works in every app on the host —
several VMs at once. macOS or Linux (systemd-resolved).

Root is used only at startup — the tunnel device, one `10.163.0.0/16`
route, the split-DNS hook — then the process drops to the invoking user.
DNS answers registered `<NNN>.mpd.test` zones and nothing else.

## Run

```sh
make build install          # → ~/.local/bin/mpd-proxy

sudo mpd-proxy up           # foreground; Ctrl-C to stop
mpd-virt start <NNN>        # in another terminal: register each running VM
```

Restarting the proxy makes a fresh WireGuard key — run `mpd-virt start <NNN>`
again for each VM. `--debug` logs every DNS query and WireGuard event.

`sudo mpd-proxy uninstall` stops the proxy and removes its system traces;
`make uninstall` removes the binary.

## Documentation

The repo is small enough to read in one sitting; the write-up lives in
[AGENTS.md](AGENTS.md) — how the tunnel and split DNS work, the control
protocol, what root is for, code layout, troubleshooting. Point an AI
assistant at it, or just ask it questions about the code.

## AI disclosure

Majority of this project was written with the help of Claude (Anthropic). Everything it
produced was reviewed, corrected where needed and accepted by a human maintainer before
being committed; the design decisions and the final state of the code are the maintainers'.

## License

Copyright (C) 2026 Petr Skoda. [GPL-3.0](LICENSE) or later.

Moodle is a registered trademark of [Moodle Pty Ltd](https://moodle.com).

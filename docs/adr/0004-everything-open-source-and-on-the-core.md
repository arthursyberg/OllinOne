# Everything is open source and runs on the Core

Everything OllinOne ships, and every App, its container images and its Sister App, is open source under an OSI-approved license and runs on the Core. OllinOne itself is AGPL-3.0 so that anyone who runs a modified Hub for others must publish their changes. Outside services are allowed only as optional destinations the Admin chooses, reached over open protocols so they can be swapped: Cloudflare Tunnel is the strongly encouraged default for remote access in the MVP, for its ease of setup, and offsite backups go to any S3-compatible bucket. The Core sends no telemetry and only contacts OllinOne to check for updates.

One carve-out: the Core includes the free-of-charge firmware and CPU microcode from Debian's non-free-firmware archive. They are not open source, but without them some network cards do not work and CPUs miss security fixes, which would break the promise of a Core that installs from one thumbstick and stays patched.

## Considered Options

- **Strict: no outside services at all**, with remote access through an open source tunnel on a VPS the Admin rents. Rejected: it adds a second server to a setup meant to start from one thumbstick.
- **No non-free firmware or microcode on the Core.** Rejected: common network cards (Realtek, some Broadcom) would not work and CPU security fixes would be missed.
- **MIT license.** Dropped: it lets anyone close up the Hub and sell it as a hosted service.

# Core and Hub stack

The Core is minimal Debian stable on x86-64 (Dell OptiPlex machines must be supported; ARM such as the Raspberry Pi 5 follows the MVP). Every platform piece besides the OS runs as a Docker container, so automatic update with rollback means swapping container versions, while the OS takes automatic security updates. The Hub is a Go binary with a TypeScript web front end; its OpenID Connect provider is built on the OpenID-certified zitadel/oidc library rather than our own protocol code. Caddy is the front door to every App, restic does all backups, and the data disk is encrypted at setup, unlocked at boot by the TPM where there is one, with its recovery key in the Recovery Kit.

## Considered Options

- **Podman** instead of Docker. Rejected: App Authors forking apps already know Docker and Compose.
- **An immutable, image-based OS** with A/B updates. Rejected for now: containers give rollback for everything except the OS, and Debian has the widest hardware support.

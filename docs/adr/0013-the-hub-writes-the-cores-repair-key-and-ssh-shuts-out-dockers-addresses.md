# The Hub writes the Core's Repair Key, and SSH shuts out Docker's addresses

The Repair Key, the one SSH key that may log in to a Core as root, used to be typed at the installer's console, where pasting is awkward and a mistake could only be fixed by reinstalling. Now an Admin sets, replaces or removes it through the Hub, in first-run setup or in settings. So the Hub, which faces the internet through Cloudflare, writes the file that decides who is root on the machine. Until now the Core shared directories with the Hub only read-only (ADR 0008). This adds no new power: the Hub already holds the Docker socket, which is root on the Core. It does make the Hub's Admin screens the gate to SSH, so changing the key needs an Admin with a second factor, like every other Admin screen. The one exception is setup's optional step, which closes once taken and an hour after the first Admin exists.

The Hub writes to one narrow directory, `/var/lib/ollinone/ssh`, owned by the Hub's user. sshd refuses an authorized_keys file that root does not own, so it reads the key through `AuthorizedKeysCommand` as `nobody`, and ignores `~/.ssh/authorized_keys`. It lets root in only from home-network addresses. That list leaves out 172.16.0.0/12, the range Docker's networks are pinned to (`/etc/docker/daemon.json`). Without the pinning, Docker also hands out 192.168.x networks, which look exactly like a home network. With it, no container can log in, cloudflared and Apps included, so SSH is never reachable through the Tunnel.

## Considered Options

- **Keep the key in the installer.** Rejected: it is the hardest place to paste a key, and the only place where a mistake cannot be undone.
- **A helper on the Core that fetches the key from the Hub's API.** Rejected: it would be another service to run and secure, for no gain, since the Hub can already reach root through Docker.
- **sshd's `AuthorizedKeysFile` with `StrictModes no`.** Rejected: it would turn off sshd's ownership checks for every user on the machine, not only for this one file.
- **Firewall rules on Docker's bridge interfaces.** Rejected: Docker owns the Core's iptables and rewrites them, interface names change, and it would be one more moving part. Pinning Docker's address range lets sshd's own address check do the job.
- **Count 172.16.0.0/12 as home, as the Hub's home-network check does.** Rejected: containers would pass as home.

## Consequences

- A home network on 172.16–31.x cannot reach SSH, even though the Hub counts those addresses as home.
- Docker's address range is fixed at 172.16.0.0/12. A Core holds at most 4096 networks of 256 addresses each, more than the old default of about 30.
- The Repair Key is not part of a Hub backup. After a Hub Restore onto a new Core, an Admin sets the key again in settings.

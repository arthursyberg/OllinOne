# Releasing OllinOne

Every Core checks the latest GitHub Release of this repo each night and
installs it if it is newer and its `release.json` is signed with OllinOne's
minisign key (`core/README.md`, ADR 0008). Only the key's owner can sign:
the private key never goes to GitHub, so a taken-over GitHub account cannot
ship an update to every Hub.

You need [minisign](https://jedisct1.github.io/minisign/)
(`brew install minisign`, `apt install minisign`, or `scoop install minisign`).

## Once: make the release key

```sh
minisign -G -p minisign.pub -s ~/.minisign/ollinone.key
```

- Pick a strong password. Keep `~/.minisign/ollinone.key` off GitHub and
  back it up offline (with the password stored separately). Losing it means
  shipping a new Core image before any Core accepts another update;
  leaking it means anyone can update every Hub.
- Put the public key in the Core: the second line of `minisign.pub` (the
  long base64 line, not the comment) becomes `OLLINONE_RELEASE_KEY` in
  `core/image/core-overlay/etc/ollinone/update.env`. Commit `minisign.pub`
  at the repo root too, so anyone can check a Release. Cores built after
  that update themselves; Cores built before need reinstalling or the key
  added to `/etc/ollinone/update.env` by hand. The Release workflow
  refuses to run while the key is empty.
- After the first Release, make the `ollinone-hub` package public
  (GitHub → Packages → ollinone-hub → Package settings → Change
  visibility), or Cores cannot pull the Hub image.

## Every release

1. Tag the commit with the new version and push the tag. The tag's message
   becomes the Release notes Admins see:

   ```sh
   git tag -a v1.2.0 -m "What changed, in words for Admins."
   git push origin v1.2.0
   ```

2. The **Release** workflow builds the Hub image, pushes it to
   `ghcr.io/arthursyberg/ollinone-hub`, pins PostgreSQL, Valkey and Caddy to
   their current digests, builds the installer image
   (`ollinone-installer.iso`, with its `.sha256`) for this Release, and
   creates a **draft** Release with an unsigned `release.json` and the
   installer. Drafts are invisible to Cores. A Core installed from that
   installer starts on this Release's images (its `/opt/ollinone/release.env`)
   and updates from there.

3. Download and read `release.json` (check the version and that every image
   is the one you expect), then sign it:

   ```sh
   gh release download v1.2.0 --pattern release.json
   minisign -S -s ~/.minisign/ollinone.key -m release.json
   minisign -V -p minisign.pub -m release.json   # check before uploading
   ```

4. Upload the signature and publish. Cores fetch it as `release.json.minisig`;
   minisign 2 names it `release.json.minisig2`, so copy it to that name
   first (the updater verifies both minisign 1 and 2 signatures):

   ```sh
   [ -f release.json.minisig ] || cp release.json.minisig2 release.json.minisig
   gh release upload v1.2.0 release.json.minisig
   gh release edit v1.2.0 --draft=false --latest
   ```

Cores pick it up that night, between 02:00 and 02:45 their time. A Release
whose Hub does not start is rolled back on each Core and never retried
there; fix it and publish a newer version.

Do not publish a Release that moves PostgreSQL to a new major version: the
updater does not migrate its data.

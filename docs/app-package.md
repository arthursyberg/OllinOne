# App Package format

An App Package is a folder holding `ollinone.yaml`, the manifest, plus the icon and screenshots it names. Its container images live in a registry and are named in the manifest by digest. [`pkg/apppackage/testdata/valid`](../pkg/apppackage/testdata/valid/ollinone.yaml) is a complete example; the field-by-field meaning is in [`pkg/apppackage/manifest.go`](../pkg/apppackage/manifest.go).

## Checks

One checker, `apppackage.Check`, decides whether a package is accepted. It is meant to be run by the Hub at install and by the Community Source on every submission; App Authors run it locally with `ollinone-package-check`. A package is refused when:

- the manifest is not valid YAML, has a field the format does not know, or misses a required field;
- `license` is not an OSI-approved SPDX identifier (expressions joining OSI-approved identifiers with `AND`, `OR` or `WITH` are fine);
- an image is not pinned by digest (`name@sha256:<64 hex digits>`), or not exactly one image is marked `web: true`;
- a container asks to be privileged, for host networking, or for a host mount;
- `needs.databases` names an engine other than `postgres` or `redis`.

## Sources

A Source is a Git repository with one App Package per folder under `apps/`:

```
apps/
  notes/
    ollinone.yaml
    icon.png
    screenshots/list.png
```

The Hub clones the default branch of each Source and lists every package whose manifest it can read. The checker runs again at install, so a package that is listed can still be refused.

## What an installed App gets

At install the Hub runs the checker, creates what the App needs, and starts its containers. Today it can provide PostgreSQL databases; Redis and file storage come later, and a package that asks for them is refused for now.

Every container receives these environment variables:

| Variable | Value |
|---|---|
| `OLLINONE_APP_URL` | The App's own address, such as `https://notes.hub.home.arpa` |
| `OLLINONE_POSTGRES_<NAME>_URL` | A `postgres://` URL for the database named `<name>` in `needs.databases` (upper case, `-` becomes `_`) |
| `OLLINONE_POSTGRES_<NAME>_HOST`, `_PORT`, `_DATABASE`, `_USER`, `_PASSWORD` | The same connection details, one by one |

The App's credentials open only its own databases. The App owns them and may create any tables it likes.

The App picks its address with `web.address`, one DNS name such as `notes`, and is served at `https://<address>.<the Hub's domain>`: on a Hub at `hub.home.arpa`, `notes` is served at `https://notes.hub.home.arpa`. The Hub refuses to install an App whose address another installed App already has. Caddy terminates HTTPS and forwards plain HTTP to the web image on `web.port`. The install succeeds once `web.healthCheck` answers 2xx through that address.

Containers run in a sandbox, so build images for it:

- They run as the image's own user, with every Linux capability dropped and no way to gain privileges. Listen on a port above 1023.
- The root file system is read-only. `/tmp` and `/run` are small writable in-memory folders.
- No port is published on the machine. The App's containers share a network of their own, with Caddy and the database server; each container is reachable there by its `name` from the manifest. Other Apps and the Hub are not on it. The network has internet access.

## Data version

`dataVersion` is a whole number, 1 or more, that numbers the shape of the App's App Data. Raise it whenever a version changes how data is stored; never lower it. The Hub refuses to run a version on App Data written by a version with a higher data version. `apppackage.CheckUpgrade`, or `ollinone-package-check -previous OLD NEW`, refuses an update that lowers it.

## Running the checker

```sh
go run ./cmd/ollinone-package-check path/to/package
go run ./cmd/ollinone-package-check -previous path/to/1.2.0 path/to/1.3.0
```

CI builds the binary for Linux, macOS and Windows on every change to the checker.

The list of OSI-approved licenses is generated from the SPDX License List with `go generate ./pkg/apppackage`.

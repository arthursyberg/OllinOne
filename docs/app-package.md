# App Package format

An App Package is a folder holding `ollinone.yaml`, the manifest, plus the icon and screenshots it names. Its container images live in a registry and are named in the manifest by digest. [`pkg/apppackage/testdata/valid`](../pkg/apppackage/testdata/valid/ollinone.yaml) is a complete example; the field-by-field meaning is in [`pkg/apppackage/manifest.go`](../pkg/apppackage/manifest.go).

## Checks

One checker, `apppackage.Check`, decides whether a package is accepted. It is meant to be run by the Hub at install and by the Community Source on every submission; App Authors run it locally with `ollinone-package-check`. A package is refused when:

- the manifest is not valid YAML, has a field the format does not know, or misses a required field;
- `license` is not an OSI-approved SPDX identifier (expressions joining OSI-approved identifiers with `AND`, `OR` or `WITH` are fine);
- an image is not pinned by digest (`name@sha256:<64 hex digits>`), or not exactly one image is marked `web: true`;
- a container asks to be privileged, for host networking, or for a host mount;
- `needs.databases` names an engine other than `postgres` or `redis`.

## Data version

`dataVersion` is a whole number, 1 or more, that numbers the shape of the App's App Data. Raise it whenever a version changes how data is stored; never lower it. The Hub refuses to run a version on App Data written by a version with a higher data version. `apppackage.CheckUpgrade`, or `ollinone-package-check -previous OLD NEW`, refuses an update that lowers it.

## Running the checker

```sh
go run ./cmd/ollinone-package-check path/to/package
go run ./cmd/ollinone-package-check -previous path/to/1.2.0 path/to/1.3.0
```

CI builds the binary for Linux, macOS and Windows on every change to the checker.

The list of OSI-approved licenses is generated from the SPDX License List with `go generate ./pkg/apppackage`.

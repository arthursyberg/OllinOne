// Command ollinone-update checks once for a newer OllinOne Release and
// applies it, rolling back if it fails to start. On a Core,
// ollinone-update.timer runs it every night; see package updater.
//
// It is configured through environment variables, which
// /etc/ollinone/update.env sets on a Core:
//
//	OLLINONE_RELEASE_URL      where OllinOne publishes the newest Release
//	OLLINONE_RELEASE_KEY      OllinOne's Ed25519 release key, base64
//	OLLINONE_PLATFORM_DIR     the platform's Compose directory (/opt/ollinone)
//	OLLINONE_COMPOSE          the Compose command (docker-compose)
//	OLLINONE_COMPOSE_PROJECT  the Compose project (ollinone)
//	OLLINONE_COMPOSE_FILE     the compose file (<platform dir>/compose.yaml)
//	OLLINONE_RELEASE_ENV      the running Release (<platform dir>/release.env)
//	OLLINONE_UPDATE_STATUS    the status file the Hub reads
//	                          (/var/lib/ollinone/core/updates.json)
//	OLLINONE_UPDATE_DIR       where the Hub database is saved before an
//	                          update (/var/lib/ollinone/update)
//	OLLINONE_HUB_GID          group that may read the status file (10001)
//	OLLINONE_UPDATE_WAIT      how long a new Release has to become healthy (5m)
package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/arthursyberg/ollinone/core/updater"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "ollinone-update:", err)
		os.Exit(1)
	}
}

func run() error {
	get := func(key, def string) string {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
		return def
	}
	var key ed25519.PublicKey
	if s := get("OLLINONE_RELEASE_KEY", ""); s != "" {
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil || len(b) != ed25519.PublicKeySize {
			return fmt.Errorf("OLLINONE_RELEASE_KEY is not a base64 Ed25519 public key")
		}
		key = b
	}
	gid, err := strconv.Atoi(get("OLLINONE_HUB_GID", "10001"))
	if err != nil {
		return fmt.Errorf("OLLINONE_HUB_GID: %w", err)
	}
	wait, err := time.ParseDuration(get("OLLINONE_UPDATE_WAIT", "5m"))
	if err != nil {
		return fmt.Errorf("OLLINONE_UPDATE_WAIT: %w", err)
	}
	dir := get("OLLINONE_PLATFORM_DIR", "/opt/ollinone")

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	u := &updater.Updater{
		ReleaseURL: get("OLLINONE_RELEASE_URL", ""),
		ReleaseKey: key,
		Platform: &updater.Compose{
			Command:      strings.Fields(get("OLLINONE_COMPOSE", "docker-compose")),
			Project:      get("OLLINONE_COMPOSE_PROJECT", "ollinone"),
			Dir:          dir,
			File:         get("OLLINONE_COMPOSE_FILE", filepath.Join(dir, "compose.yaml")),
			Env:          os.Environ(),
			DatabaseDump: filepath.Join(get("OLLINONE_UPDATE_DIR", "/var/lib/ollinone/update"), "hub-database.dump"),
			Wait:         wait,
			Log:          os.Stderr,
		},
		ReleaseEnv: get("OLLINONE_RELEASE_ENV", filepath.Join(dir, "release.env")),
		StatusFile: get("OLLINONE_UPDATE_STATUS", "/var/lib/ollinone/core/updates.json"),
		StatusGID:  gid,
	}
	return u.Run(ctx)
}

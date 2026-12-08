// Package updater moves a Core to the newest Release that OllinOne
// publishes, and back again if the new Release fails to start.
//
// A Release is a numbered set of platform container images (the Hub, its
// PostgreSQL and Caddy), each pinned by digest. OllinOne publishes the
// newest one as a small JSON document with a detached Ed25519 signature
// next to it (<url>.sig, base64). The Core fetches both with a bare GET
// (no identifiers, no telemetry: it is the Core's only contact with
// OllinOne), and applies the Release only if the signature verifies with
// the key the Core was built with, its version is newer than the running
// one, it has never been rolled back on this Core, and every image is
// pinned by digest.
//
// Applying a Release pulls its images, saves the Hub's database, and
// swaps the containers. If the new containers are not healthy in time, the
// Core restores the saved database, starts the previous Release again,
// and never tries that version again.
//
// Two files record the result. The release env file (release.env next to
// the platform's compose.yaml) holds the running Release's images as
// OLLINONE_*_IMAGE variables for Compose. The status file is what the Hub
// reads to show Admins the running Release, the last check and the update
// history; its format is Status.
package updater

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"slices"
	"time"
)

// Platform runs the Core's platform containers.
type Platform interface {
	// Pull downloads images (service name → image reference).
	Pull(ctx context.Context, images map[string]string) error
	// SaveHubDatabase keeps a copy of the Hub's database for Rollback.
	SaveHubDatabase(ctx context.Context) error
	// Start runs the platform with images, replacing containers whose
	// image changed, and returns an error unless all are healthy in time.
	// Services missing from images use the compose file's defaults.
	Start(ctx context.Context, images map[string]string) error
	// Rollback runs the platform with images again and puts back the Hub
	// database SaveHubDatabase saved.
	Rollback(ctx context.Context, images map[string]string) error
}

// Updater checks for and applies one Release per Run.
type Updater struct {
	// ReleaseURL is where OllinOne publishes the newest Release.
	ReleaseURL string
	// ReleaseKey verifies the Release's signature.
	ReleaseKey ed25519.PublicKey
	Platform   Platform
	// ReleaseEnv is the release env file Compose reads the images from.
	ReleaseEnv string
	// StatusFile is the status file the Hub reads.
	StatusFile string
	// StatusGID, if not zero, owns the status file so the Hub can read it.
	StatusGID int
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// historyLimit is how many updates the status file keeps.
const historyLimit = 100

// Run checks once for a newer Release and applies it. It returns an error
// when the check failed or the update did not end on a working platform;
// the status file says what happened either way.
func (u *Updater) Run(ctx context.Context) error {
	now := time.Now
	if u.Now != nil {
		now = u.Now
	}
	status, err := ReadStatus(u.StatusFile)
	if err != nil {
		return err
	}
	current, err := readReleaseEnv(u.ReleaseEnv)
	if err != nil {
		return err
	}
	status.Release = current.Version
	status.CheckedAt = now().UTC()
	status.CheckError = ""

	runErr := u.check(ctx, &status, current, now)
	if runErr != nil && status.CheckError == "" {
		status.CheckError = runErr.Error()
	}
	if err := writeStatus(u.StatusFile, status, u.StatusGID); err != nil {
		return errors.Join(runErr, err)
	}
	return runErr
}

func (u *Updater) check(ctx context.Context, status *Status, current Release, now func() time.Time) error {
	if u.ReleaseURL == "" || len(u.ReleaseKey) != ed25519.PublicKeySize {
		return errors.New("updates are not set up on this Core: no release address or key")
	}
	next, err := fetchRelease(ctx, u.ReleaseURL, u.ReleaseKey)
	if err != nil {
		return err
	}
	if current.Version != "" && !newer(next.Version, current.Version) {
		return nil
	}
	if slices.Contains(status.RolledBack, next.Version) {
		return nil
	}

	if err := u.Platform.Pull(ctx, next.Images); err != nil {
		return fmt.Errorf("downloading release %s: %w", next.Version, err)
	}
	if err := u.Platform.SaveHubDatabase(ctx); err != nil {
		return fmt.Errorf("saving the Hub's database before release %s: %w", next.Version, err)
	}

	entry := Update{From: current.Version, To: next.Version, Notes: next.Notes, StartedAt: now().UTC()}
	record := func(outcome Outcome, reason string) {
		entry.Outcome, entry.Reason, entry.FinishedAt = outcome, truncate(reason, 2000), now().UTC()
		status.History = append([]Update{entry}, status.History...)
		if len(status.History) > historyLimit {
			status.History = status.History[:historyLimit]
		}
	}

	// Write the new Release first: if the Core loses power mid-swap it
	// boots into the new Release, and the next Run judges it again.
	if err := writeReleaseEnv(u.ReleaseEnv, next); err != nil {
		return err
	}
	startErr := u.Platform.Start(ctx, next.Images)
	if startErr == nil {
		record(OutcomeUpdated, "")
		status.Release = next.Version
		return nil
	}

	if err := writeReleaseEnv(u.ReleaseEnv, current); err != nil {
		record(OutcomeRollbackFailed, startErr.Error()+"; then: "+err.Error())
		return fmt.Errorf("release %s failed and could not be rolled back: %w", next.Version, err)
	}
	status.RolledBack = append(status.RolledBack, next.Version)
	if err := u.Platform.Rollback(ctx, current.Images); err != nil {
		record(OutcomeRollbackFailed, startErr.Error()+"; then rolling back: "+err.Error())
		return fmt.Errorf("release %s failed and could not be rolled back: %w", next.Version, err)
	}
	record(OutcomeRolledBack, startErr.Error())
	return nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

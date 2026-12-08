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

// Run checks once for a newer Release and applies it, or first finishes an
// update an earlier Run could not (the Core lost power or was shut down
// mid-swap). It returns an error when the check failed or the update did
// not end on a working platform; the status file says what happened.
func (u *Updater) Run(ctx context.Context) error {
	if u.Now == nil {
		u.Now = time.Now
	}
	status, err := ReadStatus(u.StatusFile)
	if err != nil {
		return err
	}
	current, err := readReleaseEnv(u.ReleaseEnv)
	if err != nil {
		return err
	}
	status.CheckedAt = u.Now().UTC()
	status.CheckError = ""

	var runErr error
	if status.Pending != nil {
		runErr = u.resume(ctx, &status)
	} else {
		status.Release = current.Version
		runErr = u.check(ctx, &status, current)
	}
	if runErr != nil && status.CheckError == "" {
		status.CheckError = runErr.Error()
	}
	if err := u.save(status); err != nil {
		return errors.Join(runErr, err)
	}
	return runErr
}

func (u *Updater) save(s Status) error { return writeStatus(u.StatusFile, s, u.StatusGID) }

func (u *Updater) check(ctx context.Context, status *Status, current Release) error {
	if u.ReleaseURL == "" || len(u.ReleaseKey) != ed25519.PublicKeySize {
		// Not a failure of this Core: it was built without a release address.
		status.CheckError = "updates are not set up on this Core: no release address or key"
		return nil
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

	// Record the update as pending before touching the platform, so a Run
	// after a power cut finishes it instead of taking the half-started
	// Release for the running one.
	status.Pending = &Pending{From: current, To: next, StartedAt: u.Now().UTC()}
	if err := u.save(*status); err != nil {
		return err
	}
	if err := writeReleaseEnv(u.ReleaseEnv, next); err != nil {
		return err
	}
	return u.settle(ctx, status, u.Platform.Start(ctx, next.Images))
}

// resume finishes the pending update an earlier Run left.
func (u *Updater) resume(ctx context.Context, status *Status) error {
	p := status.Pending
	if p.RollingBack {
		return u.rollback(ctx, status)
	}
	if err := writeReleaseEnv(u.ReleaseEnv, p.To); err != nil {
		return err
	}
	return u.settle(ctx, status, u.Platform.Start(ctx, p.To.Images))
}

// settle ends the pending update after its Release was started: done if it
// is healthy, rolled back if not. If ctx ended first, the update stays
// pending for the next Run.
func (u *Updater) settle(ctx context.Context, status *Status, startErr error) error {
	p := status.Pending
	if startErr == nil {
		u.record(status, OutcomeUpdated, "")
		status.Release = p.To.Version
		return nil
	}
	if ctx.Err() != nil {
		return fmt.Errorf("interrupted while starting release %s; the next run finishes it: %w", p.To.Version, ctx.Err())
	}
	p.RollingBack, p.Reason = true, startErr.Error()
	if !slices.Contains(status.RolledBack, p.To.Version) {
		status.RolledBack = append(status.RolledBack, p.To.Version)
	}
	if err := u.save(*status); err != nil {
		return err
	}
	return u.rollback(ctx, status)
}

func (u *Updater) rollback(ctx context.Context, status *Status) error {
	p := status.Pending
	status.Release = p.From.Version
	err := writeReleaseEnv(u.ReleaseEnv, p.From)
	if err == nil {
		err = u.Platform.Rollback(ctx, p.From.Images)
	}
	if err != nil && ctx.Err() != nil {
		return fmt.Errorf("interrupted while rolling back release %s; the next run finishes it: %w", p.To.Version, ctx.Err())
	}
	if err != nil {
		to := p.To.Version
		u.record(status, OutcomeRollbackFailed, p.Reason+"; then rolling back: "+err.Error())
		return fmt.Errorf("release %s failed and could not be rolled back: %w", to, err)
	}
	u.record(status, OutcomeRolledBack, p.Reason)
	return nil
}

// record ends the pending update with outcome and adds it to the history.
func (u *Updater) record(status *Status, outcome Outcome, reason string) {
	p := status.Pending
	entry := Update{From: p.From.Version, To: p.To.Version, Notes: p.To.Notes, StartedAt: p.StartedAt,
		FinishedAt: u.Now().UTC(), Outcome: outcome, Reason: truncate(reason, 2000)}
	status.History = append([]Update{entry}, status.History...)
	if len(status.History) > historyLimit {
		status.History = status.History[:historyLimit]
	}
	status.Pending = nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

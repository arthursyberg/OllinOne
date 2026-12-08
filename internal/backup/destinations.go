package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/arthursyberg/OllinOne/internal/alerts"
)

// Backup Destinations: the Hub's own disk always, plus at most one external
// drive or network share and one S3-compatible bucket the Admin adds. Each
// is a restic repository of its own, encrypted with the same backup key,
// and every backup goes to each of them in its own restic run, so one
// broken destination never stops the others (see
// docs/adr/0010-each-backup-destination-gets-its-own-restic-run.md).

// Destination names, which are also the repositories' names in
// backup_status and the subjects of their Alerts.
const (
	// HubDisk is the restic repository on the Hub's own disk.
	HubDisk = "hub-disk"
	// External is an external drive or network share.
	External = "external"
	// Bucket is an S3-compatible bucket.
	Bucket = "bucket"
)

// Kinds of destination.
const (
	KindHubDisk = "hub-disk"
	// KindFolder is a folder on the Core where a drive or share is
	// already mounted.
	KindFolder = "folder"
	// KindDrive is a drive plugged into the Core, found by its label.
	KindDrive = "drive"
	// KindNFS is an NFS share.
	KindNFS = "nfs"
	// KindSMB is an SMB (Windows or NAS) share.
	KindSMB = "smb"
	// KindS3 is an S3-compatible bucket, such as Backblaze B2.
	KindS3 = "s3"
)

// Filesystems a drive may have: the Linux names Docker mounts it with.
var Filesystems = []string{"exfat", "ext4", "ntfs3", "vfat", "btrfs", "xfs"}

// repositoryFolder is the folder on an external drive or share that holds
// the restic repository.
const repositoryFolder = "ollinone-backups"

// bucketNetwork is the Docker network the backup runner joins to reach a
// bucket: Docker's default bridge, which reaches the Internet.
const bucketNetwork = "bridge"

// DestinationSettings is what an Admin types to add a destination, less
// its secret (an SMB password or an S3 secret access key).
type DestinationSettings struct {
	Kind string `json:"kind"`

	// Path is the folder, for KindFolder.
	Path string `json:"path,omitempty"`

	// Label and Filesystem find a drive, for KindDrive.
	Label      string `json:"label,omitempty"`
	Filesystem string `json:"filesystem,omitempty"`

	// Server and Share name a network share: an NFS server's exported
	// path (/srv/backups) or an SMB share's name (backups). Username signs
	// in to an SMB share.
	Server   string `json:"server,omitempty"`
	Share    string `json:"share,omitempty"`
	Username string `json:"username,omitempty"`

	// Endpoint (https://s3.us-west-004.backblazeb2.com), Bucket, Prefix
	// (the folder in the bucket), Region and AccessKeyID reach a bucket.
	Endpoint    string `json:"endpoint,omitempty"`
	Bucket      string `json:"bucket,omitempty"`
	Prefix      string `json:"prefix,omitempty"`
	Region      string `json:"region,omitempty"`
	AccessKeyID string `json:"accessKeyId,omitempty"`
}

// needsSecret reports whether the kind has a password or secret key.
func (s DestinationSettings) needsSecret() bool { return s.Kind == KindSMB || s.Kind == KindS3 }

// Describe names the destination for an Admin, such as "the SMB share
// //nas/backups".
func (s DestinationSettings) Describe() string {
	switch s.Kind {
	case KindHubDisk:
		return "the Hub's disk"
	case KindFolder:
		return "the folder " + s.Path
	case KindDrive:
		return fmt.Sprintf("the drive labelled %q", s.Label)
	case KindNFS:
		return "the NFS share " + s.Server + ":" + s.Share
	case KindSMB:
		return "the SMB share //" + s.Server + "/" + s.Share
	case KindS3:
		return "the bucket " + s.Bucket + " at " + s.Endpoint
	}
	return "an unknown destination"
}

// InvalidDestinationError is a destination's settings that cannot work,
// with what an Admin should change.
type InvalidDestinationError struct{ Reason string }

func (e *InvalidDestinationError) Error() string { return "backup: " + e.Reason }

func invalid(format string, a ...any) error {
	return &InvalidDestinationError{Reason: fmt.Sprintf(format, a...)}
}

// DestinationTestError is a destination that failed its test, so it was
// not saved.
type DestinationTestError struct{ Err error }

func (e *DestinationTestError) Error() string { return e.Err.Error() }
func (e *DestinationTestError) Unwrap() error { return e.Err }

// ErrNoDestination means no destination of that name was added.
var ErrNoDestination = errors.New("backup: there is no such backup destination")

var (
	hostPattern   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.:-]{0,252})$`)
	labelPattern  = regexp.MustCompile(`^[A-Za-z0-9 _.-]{1,64}$`)
	bucketPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	prefixPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)
	regionPattern = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)
	// A mount option value may not hold a comma (it separates options)
	// or a control character.
	optionPattern = regexp.MustCompile(`^[^,\x00-\x1f\x7f]+$`)
)

// validate checks settings for the destination called name, and returns
// them tidied (spaces trimmed, defaults filled in). hostFolders are the
// folders of the Core a folder destination may be in.
func (s DestinationSettings) validate(name string, hostFolders []string) (DestinationSettings, error) {
	trim := func(v *string) { *v = strings.TrimSpace(*v) }
	for _, v := range []*string{&s.Kind, &s.Path, &s.Label, &s.Filesystem, &s.Server, &s.Share, &s.Username,
		&s.Endpoint, &s.Bucket, &s.Prefix, &s.Region, &s.AccessKeyID} {
		trim(v)
	}
	external := []string{KindFolder, KindDrive, KindNFS, KindSMB}
	switch {
	case name == External && !slices.Contains(external, s.Kind):
		return s, invalid("an external destination is a folder, a drive, an NFS share or an SMB share")
	case name == Bucket && s.Kind != KindS3:
		return s, invalid("a bucket destination is an S3-compatible bucket")
	case name != External && name != Bucket:
		return s, ErrNoDestination
	}
	out := DestinationSettings{Kind: s.Kind}
	switch s.Kind {
	case KindFolder:
		p := s.Path
		if !path.IsAbs(p) || path.Clean(p) != p || !optionPattern.MatchString(p) {
			return s, invalid("the folder must be a full path, such as /mnt/backups")
		}
		if !slices.ContainsFunc(hostFolders, func(root string) bool { return p == root || strings.HasPrefix(p, root+"/") }) {
			return s, invalid("the folder must be in %s", strings.Join(hostFolders, " or "))
		}
		out.Path = p
	case KindDrive:
		if !labelPattern.MatchString(s.Label) {
			return s, invalid("type the drive's label (its name) as your computer shows it: letters, digits, spaces, dots, dashes and underscores")
		}
		if !slices.Contains(Filesystems, s.Filesystem) {
			return s, invalid("the drive's filesystem must be one of %s", strings.Join(Filesystems, ", "))
		}
		out.Label, out.Filesystem = s.Label, s.Filesystem
	case KindNFS:
		if !hostPattern.MatchString(s.Server) {
			return s, invalid("type the NFS server's name or address")
		}
		if !path.IsAbs(s.Share) || !optionPattern.MatchString(s.Share) || strings.ContainsAny(s.Share, " \t") {
			return s, invalid("type the exported folder as a full path, such as /srv/backups")
		}
		out.Server, out.Share = s.Server, s.Share
	case KindSMB:
		if !hostPattern.MatchString(s.Server) {
			return s, invalid("type the SMB server's name or address")
		}
		share := strings.Trim(s.Share, "/")
		if share == "" || !optionPattern.MatchString(share) || strings.Contains(share, "\\") {
			return s, invalid("type the share's name, such as backups")
		}
		if s.Username == "" || !optionPattern.MatchString(s.Username) || strings.Contains(s.Username, "=") {
			return s, invalid("type the user name that signs in to the share")
		}
		out.Server, out.Share, out.Username = s.Server, share, s.Username
	case KindS3:
		u, err := url.Parse(strings.TrimRight(s.Endpoint, "/"))
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Path != "" ||
			u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return s, invalid("the endpoint must be the provider's S3 address, such as https://s3.us-west-004.backblazeb2.com")
		}
		if !bucketPattern.MatchString(s.Bucket) {
			return s, invalid("the bucket's name must be 3 to 63 lowercase letters, digits, dots and dashes")
		}
		prefix := strings.Trim(s.Prefix, "/")
		if prefix == "" {
			prefix = "ollinone"
		}
		if !prefixPattern.MatchString(prefix) || slices.Contains(strings.Split(prefix, "/"), "..") {
			return s, invalid("the folder in the bucket may hold letters, digits, dots, dashes, underscores and slashes")
		}
		if s.Region != "" && !regionPattern.MatchString(s.Region) {
			return s, invalid("the region is a name such as us-west-004, or empty")
		}
		if s.AccessKeyID == "" || strings.ContainsAny(s.AccessKeyID, " \t\r\n") {
			return s, invalid("type the access key's id")
		}
		out.Endpoint, out.Bucket, out.Prefix, out.Region, out.AccessKeyID = u.String(), s.Bucket, prefix, s.Region, s.AccessKeyID
	default:
		return s, invalid("unknown kind of destination %q", s.Kind)
	}
	return out, nil
}

// sameAccount reports whether t reaches the same server or bucket with
// the same account as s, so the secret saved for s may be used for t.
func (s DestinationSettings) sameAccount(t DestinationSettings) bool {
	switch {
	case s.Kind != t.Kind:
		return false
	case s.Kind == KindSMB:
		return s.Server == t.Server && s.Username == t.Username
	case s.Kind == KindS3:
		return s.Endpoint == t.Endpoint && s.Bucket == t.Bucket && s.AccessKeyID == t.AccessKeyID
	}
	return false
}

// validSecret checks the password or secret key that goes with settings.
func (s DestinationSettings) validSecret(secret string) error {
	switch {
	case !s.needsSecret():
		return nil
	case secret == "":
		if s.Kind == KindSMB {
			return invalid("type the share's password")
		}
		return invalid("type the secret access key")
	case s.Kind == KindSMB && !optionPattern.MatchString(secret):
		return invalid("the share's password cannot hold a comma, which mounting a share does not allow")
	case strings.ContainsAny(secret, "\x00\r\n"):
		return invalid("the secret holds a line break")
	}
	return nil
}

// repository is one destination as restic reaches it.
type repository struct {
	name string
	// label names it for an Admin.
	label string
	// location is RESTIC_REPOSITORY in the runner.
	location string
	// env adds to the runner's environment (a bucket's keys).
	env []string
	// network is the runner's network: "none" but for a bucket.
	network string
	// volume is mounted at repoMount, or empty for a bucket.
	volume string
	// volumeOpts makes volume just for each use, and removes it after:
	// a drive or share is only mounted while restic runs.
	volumeOpts map[string]string
	// secret is the destination's password or secret key, kept out of
	// every message the Hub shows or keeps.
	secret string
	// broken says why the destination's saved settings cannot be used;
	// every backup to it and test of it fails with this.
	broken error
	// keyFile names the file in the Hub's keys folder that holds the
	// repository's password, when it is not the backup key: a key an
	// Admin typed to restore a whole Hub.
	keyFile string
}

// redact keeps r's secret out of err's message, should restic or Docker
// echo it (a mount error can show a share's options).
func (r repository) redact(err error) error {
	if err == nil || r.secret == "" || !strings.Contains(err.Error(), r.secret) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), r.secret, "********"))
}

func (b *Backup) hubDisk() repository {
	return repository{name: HubDisk, label: "the Hub's disk", location: repoMount, network: "none", volume: b.repositoryVolume()}
}

// repositoryFor returns how restic reaches the destination called name.
func (b *Backup) repositoryFor(name string, s DestinationSettings, secret string) repository {
	r := repository{name: name, label: s.Describe(), network: "none", secret: secret}
	if s.Kind == KindS3 {
		r.network = bucketNetwork
		r.location = "s3:" + s.Endpoint + "/" + s.Bucket + "/" + s.Prefix
		r.env = []string{"AWS_ACCESS_KEY_ID=" + s.AccessKeyID, "AWS_SECRET_ACCESS_KEY=" + secret}
		if s.Region != "" {
			r.env = append(r.env, "AWS_DEFAULT_REGION="+s.Region)
		}
		return r
	}
	r.volume = b.cfg.Instance + "-backup-" + name
	r.location = repoMount + "/" + repositoryFolder
	r.volumeOpts = volumeOptions(s, secret)
	return r
}

// volumeOptions are the local volume driver's options that mount an
// external destination.
func volumeOptions(s DestinationSettings, secret string) map[string]string {
	switch s.Kind {
	case KindFolder:
		return map[string]string{"type": "none", "o": "bind", "device": s.Path}
	case KindDrive:
		return map[string]string{"type": s.Filesystem, "device": "/dev/disk/by-label/" + udevEscape(s.Label)}
	case KindNFS:
		return map[string]string{"type": "nfs", "o": "addr=" + s.Server + ",rw,nfsvers=4", "device": ":" + s.Share}
	case KindSMB:
		return map[string]string{"type": "cifs", "device": "//" + s.Server + "/" + s.Share,
			"o": "addr=" + s.Server + ",username=" + s.Username + ",password=" + secret}
	}
	return nil
}

// udevEscape writes a drive label as udev names its link in
// /dev/disk/by-label: characters other than letters, digits and #+-.:=@_
// become \xHH.
func udevEscape(label string) string {
	var b strings.Builder
	for _, c := range []byte(label) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("#+-.:=@_", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, `\x%02x`, c)
		}
	}
	return b.String()
}

// attach makes the repository's volume ready for restic, and returns what
// releases it.
func (b *Backup) attach(ctx context.Context, r repository) (func(), error) {
	switch {
	case r.volume == "":
		return func() {}, nil
	case r.volumeOpts == nil:
		if err := b.docker.ensureVolume(ctx, r.volume); err != nil {
			return nil, fmt.Errorf("backup: creating the repository's volume: %w", err)
		}
		return func() {}, nil
	}
	if err := b.docker.createVolume(ctx, r.volume, r.volumeOpts); err != nil {
		return nil, fmt.Errorf("backup: reaching %s: %w", r.label, err)
	}
	return func() {
		if err := b.docker.removeVolume(context.WithoutCancel(ctx), r.volume); err != nil {
			b.log.Error("removing a backup destination's volume", "destination", r.name, "err", err)
		}
	}, nil
}

// Destination is one place backups go, and how backing up there and
// test-restoring from it went.
type Destination struct {
	// Name is HubDisk, External or Bucket.
	Name     string
	Settings DestinationSettings
	// HasSecret says a password or secret key is kept for it.
	HasSecret bool
	AddedAt   *time.Time
	Status    Status
}

// Destinations returns the Hub's disk, then each destination an Admin
// added, with how backups to it went.
func (b *Backup) Destinations(ctx context.Context) ([]Destination, error) {
	rows, err := b.db.Query(ctx, `SELECT name, settings, secret IS NOT NULL, added_at FROM backup_destinations ORDER BY name DESC`)
	if err != nil {
		return nil, err
	}
	added, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Destination, error) {
		var d Destination
		var raw []byte
		var at time.Time
		if err := r.Scan(&d.Name, &raw, &d.HasSecret, &at); err != nil {
			return d, err
		}
		d.AddedAt = &at
		return d, json.Unmarshal(raw, &d.Settings)
	})
	if err != nil {
		return nil, err
	}
	all := append([]Destination{{Name: HubDisk, Settings: DestinationSettings{Kind: KindHubDisk}}}, added...)
	for i := range all {
		if all[i].Status, err = b.statusOf(ctx, all[i].Name); err != nil {
			return nil, err
		}
	}
	return all, nil
}

// repositories returns every destination as restic reaches it, the Hub's
// disk first.
func (b *Backup) repositories(ctx context.Context) ([]repository, error) {
	rows, err := b.db.Query(ctx, `SELECT name, settings, secret FROM backup_destinations ORDER BY name DESC`)
	if err != nil {
		return nil, err
	}
	type row struct {
		name   string
		raw    []byte
		sealed []byte
	}
	found, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
		var x row
		return x, r.Scan(&x.name, &x.raw, &x.sealed)
	})
	if err != nil {
		return nil, err
	}
	repos := []repository{b.hubDisk()}
	for _, x := range found {
		// One destination that cannot be read fails on its own, with its
		// own Alerts; the others are still backed up.
		var s DestinationSettings
		if err := json.Unmarshal(x.raw, &s); err != nil {
			repos = append(repos, repository{name: x.name, label: "the " + x.name + " destination",
				broken: fmt.Errorf("backup: its saved settings do not read: %w; add it again", err)})
			continue
		}
		var secret string
		if x.sealed != nil {
			if secret, err = b.secrets.OpenHub(secretName(x.name), x.sealed); err != nil {
				repos = append(repos, repository{name: x.name, label: s.Describe(),
					broken: fmt.Errorf("backup: its saved password or key does not open: %w; add it again", err)})
				continue
			}
		}
		repos = append(repos, b.repositoryFor(x.name, s, secret))
	}
	return repos, nil
}

func secretName(destination string) string { return "backup-destination:" + destination }

// SetDestination tests the destination called name (External or Bucket)
// and, only if it works, saves it in place of the one of that name. The
// test opens its restic repository with the backup key (making it, the
// first time) and checks it, which writes a lock and reads it back. A
// repository encrypted with another key fails the test. An empty secret
// keeps the one saved with the destination it replaces, if any.
func (b *Backup) SetDestination(ctx context.Context, name string, s DestinationSettings, secret string) error {
	ctx = context.WithoutCancel(ctx)
	s, err := s.validate(name, b.cfg.HostFolders)
	if err != nil {
		return err
	}
	if secret == "" && s.needsSecret() {
		// The saved secret is kept only for the same place and account:
		// it never goes to a server or bucket the Admin just typed.
		var raw, sealed []byte
		err := b.db.QueryRow(ctx, `SELECT settings, secret FROM backup_destinations WHERE name = $1`, name).Scan(&raw, &sealed)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var saved DestinationSettings
		if raw != nil && json.Unmarshal(raw, &saved) == nil && saved.sameAccount(s) && sealed != nil {
			if secret, err = b.secrets.OpenHub(secretName(name), sealed); err != nil {
				return err
			}
		}
	}
	if err := s.validSecret(secret); err != nil {
		return err
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.repositoryFor(name, s, secret)
	if err := b.testRepository(ctx, r); err != nil {
		return &DestinationTestError{Err: r.redact(err)}
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	var sealed []byte
	if s.needsSecret() {
		sealed = b.secrets.SealHub(secretName(name), secret)
	}
	return pgx.BeginFunc(ctx, b.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO backup_destinations (name, kind, settings, secret) VALUES ($1, $2, $3, $4)
			ON CONFLICT (name) DO UPDATE SET kind = excluded.kind, settings = excluded.settings, secret = excluded.secret, added_at = now()`,
			name, s.Kind, raw, sealed); err != nil {
			return err
		}
		// A replaced destination starts afresh: its old record and Alerts
		// were about another place.
		if _, err := tx.Exec(ctx, `DELETE FROM backup_status WHERE repository = $1`, name); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO backup_status (repository) VALUES ($1)`, name)
		if err == nil {
			err = clearAlerts(ctx, tx, name)
		}
		return err
	})
}

// testRepository opens the repository, making it when there is none, and
// checks it.
func (b *Backup) testRepository(ctx context.Context, r repository) error {
	release, err := b.attach(ctx, r)
	if err != nil {
		return err
	}
	defer release()
	// restic retries a destination that refuses it for many minutes; an
	// Admin waiting on the test should hear sooner.
	probe, cancel := context.WithTimeout(ctx, b.cfg.ProbeTimeout)
	res, err := b.resticOn(probe, r, nil, "cat", "config")
	cancel()
	if err != nil {
		return err
	}
	switch {
	case res.Stopped:
		return fmt.Errorf("backup: %s still refused the Hub after %s: %w", r.label, b.cfg.ProbeTimeout, res.err("cat config"))
	case res.Code == 0:
	case res.Code == resticNoRepository:
		probe, cancel := context.WithTimeout(ctx, b.cfg.ProbeTimeout)
		res, err = b.resticOn(probe, r, nil, "init")
		cancel()
		if err == nil {
			err = res.err("init")
		}
		if err != nil {
			return fmt.Errorf("backup: could not start a set of backups at %s: %w", r.label, err)
		}
	case res.Code == resticWrongKey:
		return fmt.Errorf("backup: %s already holds backups encrypted with another key, which this Hub cannot open", r.label)
	default:
		return fmt.Errorf("backup: could not reach %s: %w", r.label, res.err("cat config"))
	}
	res, err = b.resticOn(ctx, r, nil, "check")
	if err == nil {
		err = res.err("check")
	}
	if err != nil {
		return fmt.Errorf("backup: %s did not pass its check: %w", r.label, err)
	}
	return nil
}

// RemoveDestination stops backing up to the destination called name. The
// backups already there are left where they are.
func (b *Backup) RemoveDestination(ctx context.Context, name string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return pgx.BeginFunc(ctx, b.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM backup_destinations WHERE name = $1`, name)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNoDestination
		}
		if _, err := tx.Exec(ctx, `DELETE FROM backup_status WHERE repository = $1`, name); err != nil {
			return err
		}
		return clearAlerts(ctx, tx, name)
	})
}

// clearAlerts closes every backup Alert about the destination.
func clearAlerts(ctx context.Context, tx pgx.Tx, name string) error {
	_, err := tx.Exec(ctx, `DELETE FROM alerts WHERE subject = $1 AND kind = ANY($2)`, name,
		[]string{string(alerts.BackupFailed), string(alerts.BackupOverdue), string(alerts.TestRestoreFailed)})
	return err
}

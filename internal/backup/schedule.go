package backup

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/arthursyberg/OllinOne/internal/alerts"
)

// clock is a time of day.
type clock struct{ hour, minute int }

func parseClock(s string) (clock, error) {
	if s == "" {
		s = "02:30"
	}
	t, err := time.Parse("15:04", s)
	if err != nil {
		return clock{}, fmt.Errorf("backup: %q is not a time of day such as 02:30", s)
	}
	return clock{t.Hour(), t.Minute()}, nil
}

// next returns the first time at this time of day after now, in now's
// location.
func (c clock) next(now time.Time) time.Time {
	t := time.Date(now.Year(), now.Month(), now.Day(), c.hour, c.minute, 0, 0, now.Location())
	if !t.After(now) {
		t = time.Date(now.Year(), now.Month(), now.Day()+1, c.hour, c.minute, 0, 0, now.Location())
	}
	return t
}

// Run takes the nightly backup at the configured time, followed by the
// integrity check and test restore of each destination whose last test is
// older than TestEvery; and every interval checks that a backup to each
// destination succeeded within MaxAge, raising or clearing its "no backup
// for over a day" Alert. It returns when ctx ends.
func (b *Backup) Run(ctx context.Context, interval time.Duration) {
	if err := b.ensureStatus(ctx, HubDisk); err != nil {
		b.log.Error("starting backups", "err", err)
	}
	nightly := time.NewTimer(time.Until(b.at.next(time.Now())))
	defer nightly.Stop()
	check := time.NewTicker(interval)
	defer check.Stop()
	b.checkOverdue(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-nightly.C:
			if _, err := b.Take(ctx, Nightly); err == nil {
				b.log.Info("nightly backup taken")
			}
			if _, err := b.testRestore(ctx, true); err != nil {
				b.log.Error("weekly test restore", "err", err)
			}
			nightly.Reset(time.Until(b.at.next(time.Now())))
		case <-check.C:
			b.checkOverdue(ctx)
		}
	}
}

// checkOverdue raises the Alert for each destination no backup to which
// succeeded within MaxAge (counted from when the Hub started backing up
// there, for a new one), and clears it otherwise.
func (b *Backup) checkOverdue(ctx context.Context) {
	repos, err := b.repositories(ctx)
	if err != nil {
		b.log.Error("checking the last backup", "err", err)
		return
	}
	for _, r := range repos {
		var age time.Duration
		err := b.db.QueryRow(ctx, `SELECT (extract(epoch FROM now() - greatest(since, coalesce(last_success_at, since))) * 1e9)::bigint
			FROM backup_status WHERE repository = $1`, r.name).Scan(&age)
		if errors.Is(err, pgx.ErrNoRows) {
			continue // not backed up to yet: Run or Take starts it
		}
		if err != nil {
			b.log.Error("checking the last backup", "repository", r.name, "err", err)
			continue
		}
		if age > b.cfg.MaxAge {
			err = b.alerts.Raise(ctx, alerts.BackupOverdue, r.name,
				fmt.Sprintf("No backup to %s has succeeded for over %s.", r.label, humanDuration(b.cfg.MaxAge)))
		} else {
			err = b.alerts.Clear(ctx, alerts.BackupOverdue, r.name)
		}
		if err != nil {
			b.log.Error("raising or clearing a backup Alert", "err", err)
		}
	}
}

func humanDuration(d time.Duration) string {
	switch {
	case d%(24*time.Hour) == 0 && d >= 24*time.Hour:
		if d == 24*time.Hour {
			return "a day"
		}
		return fmt.Sprintf("%d days", d/(24*time.Hour))
	case d%time.Hour == 0 && d >= time.Hour:
		return fmt.Sprintf("%d hours", d/time.Hour)
	default:
		return d.String()
	}
}

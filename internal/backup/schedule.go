package backup

import (
	"context"
	"fmt"
	"time"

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

// Run takes the nightly backup at the configured time, and every
// interval checks that a backup succeeded within MaxAge, raising or
// clearing the "no backup for over a day" Alert. It returns when ctx ends.
func (b *Backup) Run(ctx context.Context, interval time.Duration) {
	if err := b.ensureStatus(ctx); err != nil {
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
			nightly.Reset(time.Until(b.at.next(time.Now())))
		case <-check.C:
			b.checkOverdue(ctx)
		}
	}
}

// checkOverdue raises the Alert when no backup succeeded within MaxAge
// (counted from when the Hub started backing up, for a new Hub), and
// clears it otherwise.
func (b *Backup) checkOverdue(ctx context.Context) {
	var age time.Duration
	err := b.db.QueryRow(ctx, `SELECT extract(epoch FROM now() - greatest(since, coalesce(last_success_at, since)))::float8 * 1e9
		FROM backup_status WHERE repository = $1`, Repository).Scan(&age)
	if err != nil {
		b.log.Error("checking the last backup", "err", err)
		return
	}
	if age > b.cfg.MaxAge {
		err = b.alerts.Raise(ctx, alerts.BackupOverdue, Repository,
			fmt.Sprintf("No backup to the Hub's disk has succeeded for over %s.", humanDuration(b.cfg.MaxAge)))
	} else {
		err = b.alerts.Clear(ctx, alerts.BackupOverdue, Repository)
	}
	if err != nil {
		b.log.Error("raising or clearing a backup Alert", "err", err)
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

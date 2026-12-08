// Package disk watches how full the disk holding App Data is, and raises
// an Alert when it is nearly full.
package disk

import (
	"context"
	"fmt"
	"log/slog"
	"syscall"
	"time"

	"github.com/arthursyberg/OllinOne/internal/alerts"
)

// Usage is how a disk's space is used, in bytes.
type Usage struct {
	// Total is the disk's size; Used what is taken; Free what is left for
	// the Hub and its Apps (space reserved for the system not counted).
	Total, Used, Free uint64
}

// Measure returns the usage of the disk that holds path.
func Measure(path string) (Usage, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return Usage{}, fmt.Errorf("disk: %w", err)
	}
	bs := uint64(st.Bsize)
	return Usage{
		Total: st.Blocks * bs,
		Used:  (st.Blocks - st.Bfree) * bs,
		Free:  st.Bavail * bs,
	}, nil
}

// PercentFull is how full the disk is, as df counts it: used space over
// the space usable without privileges.
func (u Usage) PercentFull() float64 {
	if u.Used+u.Free == 0 {
		return 0
	}
	return 100 * float64(u.Used) / float64(u.Used+u.Free)
}

// Watcher raises a DiskNearlyFull Alert while the disk holding Path is at
// least AlertPercent full, and clears it once it is not.
type Watcher struct {
	Path         string
	AlertPercent float64
	Alerts       *alerts.Alerts
	Log          *slog.Logger
}

// subject is the Alert subject: there is one data disk.
const subject = "data"

// Check measures the disk once and raises or clears the Alert.
func (w *Watcher) Check(ctx context.Context) error {
	u, err := Measure(w.Path)
	if err != nil {
		return err
	}
	if full := u.PercentFull(); full >= w.AlertPercent {
		return w.Alerts.Raise(ctx, alerts.DiskNearlyFull, subject, fmt.Sprintf(
			"The disk holding App Data is %.0f%% full, with %s free. Uninstall and Purge Apps you no longer need, or move to a bigger disk.",
			full, Bytes(u.Free)))
	}
	return w.Alerts.Clear(ctx, alerts.DiskNearlyFull, subject)
}

// Run checks the disk every interval until ctx ends.
func (w *Watcher) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := w.Check(ctx); err != nil && ctx.Err() == nil {
			w.Log.Warn("checking disk space", "path", w.Path, "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Bytes formats a size for people: 1.5 GB.
func Bytes(n uint64) string {
	const unit = 1000
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "kMGTPE"[exp])
}

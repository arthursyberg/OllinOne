package alerts

// The disk watcher: it raises a DiskNearlyFull Alert while the disk
// holding App Data is nearly full.

import (
	"context"
	"fmt"
	"log/slog"
	"syscall"
	"time"
)

// DiskUsage is how a disk's space is used, in bytes.
type DiskUsage struct {
	// Total is the disk's size; Used what is taken; Free what is left for
	// the Hub and its Apps (space reserved for the system not counted).
	Total, Used, Free uint64
}

// MeasureDisk returns the usage of the disk that holds path.
func MeasureDisk(path string) (DiskUsage, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return DiskUsage{}, fmt.Errorf("alerts: measuring disk: %w", err)
	}
	bs := uint64(st.Bsize)
	return DiskUsage{
		Total: st.Blocks * bs,
		Used:  (st.Blocks - st.Bfree) * bs,
		Free:  st.Bavail * bs,
	}, nil
}

// PercentFull is how full the disk is, as df counts it: used space over
// the space usable without privileges.
func (u DiskUsage) PercentFull() float64 {
	if u.Used+u.Free == 0 {
		return 0
	}
	return 100 * float64(u.Used) / float64(u.Used+u.Free)
}

// DiskWatcher raises a DiskNearlyFull Alert while the disk holding Path is at
// least AlertPercent full, and clears it once it is not.
type DiskWatcher struct {
	Path         string
	AlertPercent float64
	Alerts       *Alerts
	Log          *slog.Logger
}

// dataDisk is the DiskNearlyFull Alert's subject: there is one data disk.
const dataDisk = "data"

// Check measures the disk once and raises or clears the Alert.
func (w *DiskWatcher) Check(ctx context.Context) error {
	u, err := MeasureDisk(w.Path)
	if err != nil {
		return err
	}
	if full := u.PercentFull(); full >= w.AlertPercent {
		return w.Alerts.Raise(ctx, DiskNearlyFull, dataDisk, fmt.Sprintf(
			"The disk holding App Data is %.0f%% full, with %s free. Uninstall and Purge Apps you no longer need, or move to a bigger disk.",
			full, Bytes(u.Free)))
	}
	return w.Alerts.Clear(ctx, DiskNearlyFull, dataDisk)
}

// Run checks the disk every interval until ctx ends.
func (w *DiskWatcher) Run(ctx context.Context, interval time.Duration) {
	Every(ctx, interval, func() {
		if err := w.Check(ctx); err != nil && ctx.Err() == nil {
			w.Log.Warn("checking disk space", "path", w.Path, "err", err)
		}
	})
}

// Every runs check now and then every interval until ctx ends: the loop
// of every module that watches for problems.
func Every(ctx context.Context, interval time.Duration, check func()) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		check()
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

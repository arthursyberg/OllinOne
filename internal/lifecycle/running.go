package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/arthursyberg/OllinOne/internal/alerts"
)

// Running Apps day to day: stop, start and restart, running and health
// state, logs and App Data size, and an Alert for an App that should be
// running but is not healthy.
//
// Docker restarts an App's container whenever it exits, unless an Admin
// stopped it, so one crashing App only ever restarts itself: the Hub and
// other Apps carry on.

// ErrNotInstalled means no installed App has this id.
var ErrNotInstalled = errors.New("lifecycle: no installed App has this id")

// State is whether an App is running.
type State string

const (
	// Running: every container of the App is up.
	Running State = "running"
	// Stopped: an Admin stopped the App.
	Stopped State = "stopped"
	// Restarting: a container exited and Docker is starting it again.
	Restarting State = "restarting"
	// Down: a container is missing or exited, and nothing restarts it.
	Down State = "down"
)

// Health is what the App's declared health check last said.
type Health string

const (
	Healthy   Health = "healthy"
	Unhealthy Health = "unhealthy"
	// UnknownHealth: the App is not running, or declared no health check.
	UnknownHealth Health = "unknown"
)

// Status is an installed App as an Admin sees it day to day.
type Status struct {
	App
	State  State
	Health Health
	// HealthDetail says why the health check failed.
	HealthDetail string
	// Restarts counts how often the App's containers crashed and were
	// restarted since it was last started.
	Restarts int
	// DataBytes is the disk its App Data takes.
	DataBytes int64
}

// installedApp is an apps row, as running an App needs it.
type installedApp struct {
	App
	host        string
	healthCheck string
	stopped     bool
}

// installedApps returns every installed App.
func (l *Lifecycle) installedApps(ctx context.Context) ([]installedApp, error) {
	return l.queryInstalled(ctx, ``)
}

// URL is the address the installed App with this id is served at, or
// ErrNotInstalled.
func (l *Lifecycle) URL(ctx context.Context, appID string) (string, error) {
	a, err := l.installed(ctx, appID)
	return a.URL, err
}

// installed returns the installed App with this id, or ErrNotInstalled.
func (l *Lifecycle) installed(ctx context.Context, appID string) (installedApp, error) {
	apps, err := l.queryInstalled(ctx, `AND id = $1`, appID)
	if err != nil {
		return installedApp{}, err
	}
	if len(apps) == 0 {
		return installedApp{}, ErrNotInstalled
	}
	return apps[0], nil
}

func (l *Lifecycle) queryInstalled(ctx context.Context, where string, args ...any) ([]installedApp, error) {
	rows, err := l.db.Query(ctx, `SELECT id, name, version, source, host, coalesce(health_check, ''), stopped, sister_app
		FROM apps WHERE state = 'installed' `+where+` ORDER BY name, id`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (installedApp, error) {
		var a installedApp
		err := r.Scan(&a.ID, &a.Name, &a.Version, &a.Source, &a.host, &a.healthCheck, &a.stopped, &a.SisterApp)
		a.URL = l.appURL(a.host)
		return a, err
	})
}

// Status returns an installed App's running and health state, checking
// its health now, and the size of its App Data.
func (l *Lifecycle) Status(ctx context.Context, appID string) (Status, error) {
	a, err := l.installed(ctx, appID)
	if err != nil {
		return Status{}, err
	}
	cs, err := l.docker.appContainers(ctx, a.ID)
	if err != nil {
		return Status{}, err
	}
	st := Status{App: a.App, State: stateOf(a.stopped, cs), Health: UnknownHealth}
	for _, c := range cs {
		st.Restarts += c.Restarts
	}
	if st.State == Running && a.healthCheck != "" {
		if detail := l.checkHealth(ctx, a.host, a.healthCheck); detail == "" {
			st.Health = Healthy
		} else {
			st.Health, st.HealthDetail = Unhealthy, detail
		}
	}
	if st.DataBytes, err = l.data.DataBytes(ctx, a.ID); err != nil {
		return Status{}, err
	}
	return st, nil
}

// stateOf works out an App's State from whether an Admin stopped it and
// the state of its containers.
func stateOf(stopped bool, cs []containerState) State {
	if stopped {
		return Stopped
	}
	if len(cs) == 0 {
		return Down
	}
	state := Running
	for _, c := range cs {
		switch {
		case c.Restarting:
			state = Restarting
		case !c.Running:
			return Down
		}
	}
	return state
}

// checkHealth calls the App's health check through Caddy at the App's home
// address inside the Core, over plain HTTP, and returns "" when it
// passes or what went wrong.
func (l *Lifecycle) checkHealth(ctx context.Context, host, path string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+host+path, nil)
	if err != nil {
		return err.Error()
	}
	resp, err := l.probe.Do(req)
	if err != nil {
		return err.Error()
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.Status
	}
	return ""
}

// Stop stops an installed App. It stays stopped, across Hub and machine
// restarts, until an Admin starts it.
func (l *Lifecycle) Stop(ctx context.Context, appID string) error {
	return l.run(ctx, appID, true, l.docker.stopApp)
}

// Start starts an installed App.
func (l *Lifecycle) Start(ctx context.Context, appID string) error {
	return l.run(ctx, appID, false, l.docker.startApp)
}

// Restart stops and starts an installed App, or starts it if it was
// stopped.
func (l *Lifecycle) Restart(ctx context.Context, appID string) error {
	return l.run(ctx, appID, false, l.docker.restartApp)
}

// run records whether an Admin wants the App stopped, then has Docker do
// it. The record comes first, so Watch never takes an App being stopped
// for a problem; if Docker fails, the record goes back to what it was.
func (l *Lifecycle) run(ctx context.Context, appID string, stop bool, do func(context.Context, string) error) error {
	a, err := l.installed(ctx, appID)
	if err != nil {
		return err
	}
	if err := l.setStopped(ctx, appID, stop); err != nil {
		return err
	}
	if err := do(ctx, appID); err != nil {
		if rerr := l.setStopped(context.WithoutCancel(ctx), appID, a.stopped); rerr != nil {
			err = errors.Join(err, rerr)
		}
		return err
	}
	return nil
}

func (l *Lifecycle) setStopped(ctx context.Context, appID string, stopped bool) error {
	tag, err := l.db.Exec(ctx, `UPDATE apps SET stopped = $2 WHERE id = $1 AND state = 'installed'`, appID, stopped)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotInstalled
	}
	return nil
}

// LogLine is one line an App's container wrote.
type LogLine struct {
	// Container is the package's name for the container's image.
	Container string
	// Stream is stdout or stderr.
	Stream string
	Time   time.Time
	Text   string
}

// MaxLogLines is the most log lines Logs returns.
const MaxLogLines = 5000

// Logs returns the last tail lines the App's containers wrote, oldest
// first.
func (l *Lifecycle) Logs(ctx context.Context, appID string, tail int) ([]LogLine, error) {
	if _, err := l.installed(ctx, appID); err != nil {
		return nil, err
	}
	tail = max(1, min(tail, MaxLogLines))
	lines, err := l.docker.containerLogs(ctx, appID, tail)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].Time.Before(lines[j].Time) })
	if len(lines) > tail {
		lines = lines[len(lines)-tail:]
	}
	return lines, nil
}

// parseLogs splits what Docker returned for one stream of one container,
// each line led by its RFC 3339 time stamp.
func parseLogs(container, stream, raw string) []LogLine {
	var out []LogLine
	for _, line := range strings.Split(strings.TrimSuffix(raw, "\n"), "\n") {
		if line == "" {
			continue
		}
		stamp, text, _ := strings.Cut(line, " ")
		t, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			t, text = time.Time{}, line
		}
		out = append(out, LogLine{Container: container, Stream: stream, Time: t, Text: text})
	}
	return out
}

// unhealthyAfter is how many checks in a row an App must fail before it
// raises an Alert, so a restart or a passing hiccup raises none.
const unhealthyAfter = 3

// Watch checks every interval that each installed App an Admin has not
// stopped is running and passes its health check, raising an AppUnhealthy
// Alert for one that has failed several checks in a row and clearing it
// once the App is healthy, stopped or Uninstalled. It runs until ctx ends.
func (l *Lifecycle) Watch(ctx context.Context, interval time.Duration, al *alerts.Alerts) {
	failures := map[string]int{}
	alerts.Every(ctx, interval, func() {
		if err := l.checkAll(ctx, al, failures); err != nil && ctx.Err() == nil {
			l.log.Warn("checking App health", "err", err)
		}
	})
}

func (l *Lifecycle) checkAll(ctx context.Context, al *alerts.Alerts, failures map[string]int) error {
	apps, err := l.installedApps(ctx)
	if err != nil {
		return err
	}
	// Check every App at once, so a few hung Apps cannot hold up a round.
	type result struct {
		problem string
		err     error
	}
	results := make([]result, len(apps))
	var wg sync.WaitGroup
	for i, a := range apps {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i].problem, results[i].err = l.problem(ctx, a)
		}()
	}
	wg.Wait()

	// failing: Apps whose open Alert, if any, stays open.
	var failing []string
	var errs []error
	seen := map[string]bool{}
	for i, a := range apps {
		seen[a.ID] = true
		switch r := results[i]; {
		case r.err != nil:
			// The Hub could not tell: leave any Alert as it is.
			failing = append(failing, a.ID)
			errs = append(errs, r.err)
		case r.problem == "":
			delete(failures, a.ID)
		default:
			failures[a.ID]++
			failing = append(failing, a.ID)
			if failures[a.ID] >= unhealthyAfter {
				errs = append(errs, al.Raise(ctx, alerts.AppUnhealthy, a.ID, r.problem))
			}
		}
	}
	for id := range failures {
		if !seen[id] {
			delete(failures, id)
		}
	}
	errs = append(errs, al.ClearAllBut(ctx, alerts.AppUnhealthy, failing))
	return errors.Join(errs...)
}

// problem returns what is wrong with an App that should be running, or ""
// when nothing is.
func (l *Lifecycle) problem(ctx context.Context, a installedApp) (string, error) {
	if a.stopped {
		return "", nil
	}
	cs, err := l.docker.appContainers(ctx, a.ID)
	if err != nil {
		return "", err
	}
	switch stateOf(false, cs) {
	case Restarting:
		return fmt.Sprintf("%s keeps crashing: Docker is restarting it. Its logs may say why.", a.Name), nil
	case Down:
		return fmt.Sprintf("%s is not running. Try starting it; its logs may say why it stopped.", a.Name), nil
	}
	if a.healthCheck == "" {
		return "", nil
	}
	if detail := l.checkHealth(ctx, a.host, a.healthCheck); detail != "" {
		return fmt.Sprintf("%s is running but failing its health check (%s). Its logs may say why.", a.Name, detail), nil
	}
	return "", nil
}

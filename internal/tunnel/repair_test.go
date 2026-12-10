package tunnel

import (
	"testing"
	"time"
)

func TestTunnelRepairOpensOnlyOnceTheTunnelIsDownPastTheThreshold(t *testing.T) {
	start := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return start.Add(d) }
	o := outage{threshold: 5 * time.Minute}

	if o.repairOpen(at(0)) {
		t.Fatal("open before the Tunnel was ever seen")
	}
	o.observe(true, at(0))
	if o.repairOpen(at(time.Hour)) {
		t.Fatal("open while the Tunnel is connected")
	}

	// Down: closed until the threshold passes, then open.
	o.observe(false, at(time.Minute))
	o.observe(false, at(3*time.Minute))
	if o.repairOpen(at(5*time.Minute + 59*time.Second)) {
		t.Fatal("open before the Tunnel was down for the threshold")
	}
	if !o.repairOpen(at(6 * time.Minute)) {
		t.Fatal("closed once the Tunnel was down for the threshold")
	}

	// Closes as soon as the Tunnel reconnects.
	o.observe(true, at(7*time.Minute))
	if o.repairOpen(at(7 * time.Minute)) {
		t.Fatal("open after the Tunnel reconnected")
	}

	// A new outage counts from when it began, not from the first one.
	o.observe(false, at(10*time.Minute))
	if o.repairOpen(at(14 * time.Minute)) {
		t.Fatal("open before a second outage lasted the threshold")
	}
	if !o.repairOpen(at(15 * time.Minute)) {
		t.Fatal("closed once the second outage lasted the threshold")
	}
}

func TestTunnelRepairOpensAfterARestartOnlyOnceTheThresholdPassesAgain(t *testing.T) {
	// A Hub that starts with its Tunnel down counts the outage from its
	// first look, not from before it ran.
	start := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	o := outage{threshold: time.Minute}
	o.observe(false, start)
	if o.repairOpen(start.Add(59 * time.Second)) {
		t.Fatal("open before the threshold since the Hub started")
	}
	if !o.repairOpen(start.Add(time.Minute)) {
		t.Fatal("closed once the threshold passed since the Hub started")
	}
}

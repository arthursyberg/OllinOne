package lifecycle

import (
	"testing"
	"time"
)

func TestStateOf(t *testing.T) {
	up := containerState{Running: true}
	restarting := containerState{Running: true, Restarting: true}
	exited := containerState{}
	for _, c := range []struct {
		name    string
		stopped bool
		cs      []containerState
		want    State
	}{
		{"all up", false, []containerState{up, up}, Running},
		{"stopped by an Admin", true, []containerState{exited}, Stopped},
		{"one crashing", false, []containerState{up, restarting}, Restarting},
		{"one exited", false, []containerState{restarting, exited}, Down},
		{"no containers", false, nil, Down},
	} {
		if got := stateOf(c.stopped, c.cs); got != c.want {
			t.Errorf("%s: state = %s, want %s", c.name, got, c.want)
		}
	}
}

func TestParseLogs(t *testing.T) {
	raw := "2026-12-08T02:00:00.123456789Z notes started\n2026-12-08T02:00:01Z added note \"milk\"\nno stamp\n"
	got := parseLogs("web", "stderr", raw)
	if len(got) != 3 {
		t.Fatalf("lines = %+v", got)
	}
	want0 := time.Date(2026, 12, 8, 2, 0, 0, 123456789, time.UTC)
	if !got[0].Time.Equal(want0) || got[0].Text != "notes started" || got[0].Container != "web" || got[0].Stream != "stderr" {
		t.Errorf("first line = %+v", got[0])
	}
	if got[1].Text != `added note "milk"` {
		t.Errorf("second line = %+v", got[1])
	}
	if !got[2].Time.IsZero() || got[2].Text != "no stamp" {
		t.Errorf("a line without a time stamp = %+v", got[2])
	}
	if parseLogs("web", "stdout", "") != nil {
		t.Error("no output gave lines")
	}
}

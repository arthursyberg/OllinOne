package backup

import (
	"testing"
	"time"
)

func TestNightlyRunsAtTheNextTimeOfDay(t *testing.T) {
	c, err := parseClock("02:30")
	if err != nil {
		t.Fatal(err)
	}
	loc := time.FixedZone("home", -5*3600)
	for _, tc := range []struct{ now, want time.Time }{
		{time.Date(2026, 12, 8, 1, 0, 0, 0, loc), time.Date(2026, 12, 8, 2, 30, 0, 0, loc)},
		{time.Date(2026, 12, 8, 2, 30, 0, 0, loc), time.Date(2026, 12, 9, 2, 30, 0, 0, loc)},
		{time.Date(2026, 12, 31, 23, 0, 0, 0, loc), time.Date(2027, 1, 1, 2, 30, 0, 0, loc)},
	} {
		if got := c.next(tc.now); !got.Equal(tc.want) {
			t.Errorf("next after %s = %s, want %s", tc.now, got, tc.want)
		}
	}
	for _, bad := range []string{"25:00", "2.30", "noon"} {
		if _, err := parseClock(bad); err == nil {
			t.Errorf("parseClock(%q) accepted it", bad)
		}
	}
}

func TestBackupKeysAreTypedBackLoosely(t *testing.T) {
	key, err := newKey()
	if err != nil {
		t.Fatal(err)
	}
	if len(key) != 47 {
		t.Fatalf("key %q is not eight groups of five", key)
	}
	typed := " " + toLowerNoDashes(key) + "\n"
	if NormalizeKey(typed) != NormalizeKey(key) {
		t.Fatalf("%q does not match %q", typed, key)
	}
}

func toLowerNoDashes(s string) string {
	out := []rune{}
	for _, r := range s {
		if r == '-' {
			continue
		}
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		out = append(out, r)
	}
	return string(out)
}

package alerts

import "testing"

func TestPercentFullCountsOnlyUsableSpace(t *testing.T) {
	// 100 used, 300 free to the Hub, 100 reserved for the system.
	u := DiskUsage{Total: 500, Used: 100, Free: 300}
	if got := u.PercentFull(); got != 25 {
		t.Fatalf("PercentFull = %v, want 25", got)
	}
	if got := (DiskUsage{}).PercentFull(); got != 0 {
		t.Fatalf("an empty disk is %v%% full", got)
	}
}

func TestMeasureReadsARealDisk(t *testing.T) {
	u, err := MeasureDisk(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if u.Total == 0 || u.Used+u.Free > u.Total {
		t.Fatalf("usage = %+v", u)
	}
}

func TestBytes(t *testing.T) {
	for n, want := range map[uint64]string{0: "0 B", 999: "999 B", 1500: "1.5 kB", 2_500_000_000: "2.5 GB"} {
		if got := Bytes(n); got != want {
			t.Errorf("Bytes(%d) = %q, want %q", n, got, want)
		}
	}
}

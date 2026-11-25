package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadSchedule(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.txt")
	os.WriteFile(p, []byte("60\n5 5\n40\n"), 0o644)
	d, r, err := readSchedule(p)
	if err != nil || d != time.Minute || len(r) != 3 || r[2] != 40 {
		t.Fatalf("got %v %v %v", d, r, err)
	}
	os.WriteFile(p, []byte("60\n"), 0o644)
	if _, _, err := readSchedule(p); err == nil {
		t.Fatal("want an error for a schedule with no steps")
	}
}

func TestP95(t *testing.T) {
	v := make([]float64, 100)
	for i := range v {
		v[i] = float64(i + 1)
	}
	if got := p95(v); got != 95 {
		t.Fatalf("p95 = %v, want 95", got)
	}
	if p95(nil) != 0 {
		t.Fatal("empty p95 should be 0")
	}
}

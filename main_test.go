package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunFileMode(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 240; i++ { // 4 h at 1 min, 3.5 and 7 cores alternating every 30 min
		v := []float64{3.5, 7}[(i/30)%2]
		fmt.Fprintf(&b, "%d,%g\n", 1700000000+i*60, v)
	}
	p := filepath.Join(t.TempDir(), "h.csv")
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	err := run([]string{"--file", p, "--request", "0.5", "--target", "70", "--min", "1", "--max", "50"}, &out)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"behavior:", "scaleDown:", "scale events/hour", "default", "recommended"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}

func TestRunRejectsBadFlags(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"--file", "x", "--prometheus", "http://p", "--request", "1", "--max", "5"},
		{"--file", "x", "--request", "0", "--max", "5"},
		{"--file", "x", "--request", "1", "--min", "3", "--max", "2"},
	} {
		if err := run(args, os.Stderr); err == nil {
			t.Errorf("%v: want error", args)
		}
	}
}

package main

import (
	"math"
	"testing"

	"github.com/harshit3355/kubectl-hpa-tune/internal/tune"
)

func TestFill(t *testing.T) {
	nan := math.NaN()
	got, ok := fill([]float64{nan, 2, nan, 3, nan})
	want := []float64{2, 2, 2, 3, 3}
	for i := range want {
		if !ok || got[i] != want[i] {
			t.Fatalf("fill = %v", got)
		}
	}
	if _, ok := fill([]float64{nan}); ok {
		t.Fatal("all-NaN series accepted")
	}
}

func TestSplitIsStable(t *testing.T) {
	// SHA-256("MS_0") starts 0x9e (even), SHA-256("MS_1") starts 0x89 (odd).
	if !design("MS_0") || design("MS_1") {
		t.Fatalf("design(MS_0)=%v design(MS_1)=%v", design("MS_0"), design("MS_1"))
	}
}

func TestEvaluateCutsAt70Percent(t *testing.T) {
	d := make([]float64, 101) // floor(0.7*101) = 70 tuning minutes, 31 evaluation minutes
	for i := range d {
		d[i] = 2 + 1.5*math.Sin(float64(i)/5)
	}
	r := evaluate("MS_x", d)
	if r.hours != 31.0/60 {
		t.Fatalf("evaluation hours %v", r.hours)
	}
	if r.def.ReplicaHours <= 0 || r.tu.ReplicaHours <= 0 || r.cp.ReplicaHours <= 0 {
		t.Fatalf("%+v", r)
	}
}

func TestCriteria(t *testing.T) {
	base := tune.Score{EventsPerHour: 4, UnderMinutes: 10, ReplicaHours: 100}
	if !beats(tune.Score{EventsPerHour: 3, UnderMinutes: 10, ReplicaHours: 110}, base) {
		t.Fatal("equal under, 1.10x cost, fewer events should beat")
	}
	if beats(tune.Score{EventsPerHour: 4, UnderMinutes: 0, ReplicaHours: 90}, base) {
		t.Fatal("equal events must not beat")
	}
	if !worse(tune.Score{UnderMinutes: 11, ReplicaHours: 50}, base) || !worse(tune.Score{ReplicaHours: 111}, base) {
		t.Fatal("more under-provisioning or >1.10x cost is worse")
	}
}

package sim

import "testing"

func series(parts ...[2]float64) []float64 { // {value, seconds} at 15 s steps
	var s []float64
	for _, p := range parts {
		for i := 0; i < int(p[1]/15); i++ {
			s = append(s, p[0])
		}
	}
	return s
}

func cfg() Config { return NewConfig(0.5, 70, 1, 200) }

func TestDefaultBehavior(t *testing.T) {
	b := DefaultBehavior()
	if b.ScaleUp.StabilizationWindowSeconds != 0 || b.ScaleDown.StabilizationWindowSeconds != 300 ||
		b.ScaleUp.SelectPolicy != SelectMax || len(b.ScaleUp.Policies) != 2 ||
		b.ScaleUp.Policies[0] != (Policy{Percent, 100, 15}) || b.ScaleUp.Policies[1] != (Policy{Pods, 4, 15}) ||
		b.ScaleDown.Policies[0] != (Policy{Percent, 100, 15}) {
		t.Fatalf("not the Kubernetes defaults: %+v", b)
	}
}

func TestUpLimit(t *testing.T) {
	r := DefaultBehavior().ScaleUp
	for _, c := range []struct{ cur, want int }{{10, 20}, {2, 6}, {1, 5}, {100, 200}} {
		if got := upLimit(c.cur, nil, 0, r); got != c.want {
			t.Errorf("upLimit(%d) = %d, want %d", c.cur, got, c.want)
		}
	}
	// 4 pods already added 15 s ago are outside a 15 s period (strictly older
	// than the cutoff is outside, exactly 15 s old is outside) but inside 60 s.
	ev := []rec{{t: 0, n: 4}}
	if got := upLimit(14, ev, 15, Rules{Policies: []Policy{{Pods, 4, 15}}}); got != 18 {
		t.Errorf("15 s period: got %d, want 18", got)
	}
	if got := upLimit(14, ev, 15, Rules{Policies: []Policy{{Pods, 4, 60}}}); got != 14 {
		t.Errorf("60 s period: got %d, want 14 (period started at 10)", got)
	}
	// Percent over 60 s counts from the period start: 10 -> 14 added, 50% of 10 = 15.
	if got := upLimit(14, ev, 15, Rules{Policies: []Policy{{Percent, 50, 60}}}); got != 15 {
		t.Errorf("percent 60 s: got %d, want 15", got)
	}
	min := Rules{SelectPolicy: SelectMin, Policies: DefaultBehavior().ScaleUp.Policies}
	if got := upLimit(10, nil, 0, min); got != 14 {
		t.Errorf("selectPolicy Min: got %d, want 14", got)
	}
	if got := upLimit(10, nil, 0, Rules{SelectPolicy: SelectDisabled}); got != 10 {
		t.Errorf("Disabled: got %d, want 10", got)
	}
}

func TestDownLimit(t *testing.T) {
	r := Rules{Policies: []Policy{{Percent, 50, 60}}}
	if got := downLimit(100, nil, 0, r); got != 50 {
		t.Errorf("first step: got %d, want 50", got)
	}
	// 50 removed 15 s ago: the 60 s period started at 100, so 50 is still the floor.
	if got := downLimit(50, []rec{{0, 50}}, 15, r); got != 50 {
		t.Errorf("same period: got %d, want 50", got)
	}
	// 61 s later the event is out of the period: 50 -> 25.
	if got := downLimit(50, []rec{{0, 50}}, 60, r); got != 25 {
		t.Errorf("next period: got %d, want 25", got)
	}
	both := Rules{Policies: []Policy{{Pods, 2, 60}, {Percent, 50, 60}}}
	if got := downLimit(10, nil, 0, both); got != 5 { // Max change: 50% removes 5, 2 pods removes 2
		t.Errorf("Max select: got %d, want 5", got)
	}
	both.SelectPolicy = SelectMin
	if got := downLimit(10, nil, 0, both); got != 8 {
		t.Errorf("Min select: got %d, want 8", got)
	}
	if got := downLimit(10, nil, 0, Rules{SelectPolicy: SelectDisabled}); got != 10 {
		t.Errorf("Disabled: got %d, want 10", got)
	}
}

func TestSteadyState(t *testing.T) {
	// 7 cores at 0.5 request and 70% target is exactly 20 pods at 70%.
	r := Run(series([2]float64{7, 3600}), 15, cfg())
	if r.ScaleEvents != 0 || r.UnderSeconds != 0 || r.ReplicaHours() != 20 {
		t.Fatalf("steady state: %+v", r)
	}
}

func TestTolerance(t *testing.T) {
	// 7.5 cores is 107% of target: inside the 10% tolerance, no scale event.
	r := Run(series([2]float64{7, 600}, [2]float64{7.5, 600}), 15, cfg())
	if r.ScaleEvents != 0 {
		t.Fatalf("inside tolerance: %d events", r.ScaleEvents)
	}
	// 8 cores is 114%: one scale-up to 23 pods at the sync that ends the
	// metric window (630 s). Pod-seconds: 20*630 + 23*570.
	r = Run(series([2]float64{7, 600}, [2]float64{8, 600}), 15, cfg())
	if r.ScaleEvents != 1 || r.ReplicaSeconds != 20*630+23*570 {
		t.Fatalf("outside tolerance: %+v", r)
	}
}

func TestScaleDownWindow(t *testing.T) {
	// Demand halves at 60 s. The recommendation of 20 pods stays in the 300 s
	// window until 360 s, 15 pods (from 75 s) until 375 s, then 10 pods.
	r := Run(series([2]float64{7, 60}, [2]float64{3.5, 840}), 15, cfg())
	if r.ScaleEvents != 2 || r.ReplicaSeconds != 20*360+15*15+10*525 || r.UnderSeconds != 0 {
		t.Fatalf("scale-down window: %+v", r)
	}
	c := cfg()
	c.B.ScaleDown.StabilizationWindowSeconds = 0
	r = Run(series([2]float64{7, 60}, [2]float64{3.5, 840}), 15, c)
	// Without the window: 15 pods at 75 s, 10 pods at 90 s.
	if r.ScaleEvents != 2 || r.ReplicaSeconds != 20*75+15*15+10*810 {
		t.Fatalf("window 0: %+v", r)
	}
}

func TestUnderProvisioned(t *testing.T) {
	c := NewConfig(1, 70, 5, 5)
	r := Run(series([2]float64{8, 600}), 15, c)
	if r.UnderSeconds != 600 || r.ReplicaSeconds != 5*600 || r.ScaleEvents != 0 {
		t.Fatalf("pinned at 5 pods under 8 cores: %+v", r)
	}
	// limitFactor 2: each pod serves up to 2 cores, so 5 pods cover 8 cores.
	c.LimitFactor = 2
	if r := Run(series([2]float64{8, 600}), 15, c); r.UnderSeconds != 0 {
		t.Fatalf("limit factor 2: %+v", r)
	}
}

func TestScaleUpRate(t *testing.T) {
	// 1 pod, demand jumps to 40 cores at 60 s. A large limit factor keeps the
	// measured utilization unsaturated, so the default policies are the only
	// brake: 1 -> 5 (Pods 4 beats Percent 100) -> 10 -> 20 -> 40, one step
	// per 15 s sync from 75 s. Ready at once (PodStart 0).
	c := NewConfig(1, 100, 1, 200)
	c.PodStart, c.LimitFactor = 0, 100
	r := Run(series([2]float64{0.9, 60}, [2]float64{40, 60}), 15, c)
	if r.ScaleEvents != 4 || r.ReplicaSeconds != 1*75+5*15+10*15+20*15 {
		t.Fatalf("scale-up steps: %+v", r)
	}
	if r.EventsPerHour() != 4/(120.0/3600) {
		t.Fatalf("events/hour %v", r.EventsPerHour())
	}
}

// The controller truncates the scale-down limit (int32 conversion), so 10% of
// 4 pods still lets one pod go; the real-cluster test showed this.
func TestDownLimitTruncates(t *testing.T) {
	r := Rules{SelectPolicy: SelectMax, Policies: []Policy{{Type: Percent, Value: 10, PeriodSeconds: 60}}}
	if got := downLimit(4, nil, 0, r); got != 3 {
		t.Fatalf("downLimit(4, 10%%) = %d, want 3", got)
	}
	if got := downLimit(10, nil, 0, r); got != 9 {
		t.Fatalf("downLimit(10, 10%%) = %d, want 9", got)
	}
}

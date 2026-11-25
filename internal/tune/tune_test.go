package tune

import (
	"strings"
	"testing"

	"github.com/harshit3355/kubectl-hpa-tune/internal/sim"
)

func TestGridSize(t *testing.T) {
	if n := len(Grid()); n != 6*4*3*2 {
		t.Fatalf("grid has %d candidates", n)
	}
}

func TestSelect(t *testing.T) {
	def := Score{EventsPerHour: 10, UnderMinutes: 5, ReplicaHours: 100}
	c := []Candidate{
		{S: Score{1, 6, 100}}, // fewer events but more under-provisioning: out
		{S: Score{2, 5, 111}}, // over 1.10x cost: out
		{S: Score{4, 5, 110}}, // qualifies (cost exactly 1.10x)
		{S: Score{3, 0, 105}}, // qualifies, fewest events so far
		{S: Score{3, 5, 101}}, // ties on events, fewer replica-hours: wins
		{S: Score{3, 5, 101}}, // exact tie: the first in grid order stays
	}
	i, ok := Select(def, c)
	if !ok || i != 4 {
		t.Fatalf("picked %d ok=%v, want 4", i, ok)
	}
}

func TestSelectFallsBackToDefault(t *testing.T) {
	def := Score{10, 5, 100}
	if _, ok := Select(def, []Candidate{{S: Score{1, 6, 100}}, {S: Score{1, 0, 120}}}); ok {
		t.Fatal("no candidate qualifies, want fallback")
	}
	if _, ok := Select(def, nil); ok {
		t.Fatal("empty set, want fallback")
	}
}

func TestTuneReport(t *testing.T) {
	// Pinned at 2 pods under 100 cores: under-provisioned the whole hour for
	// every behavior, so candidates tie with the default.
	c := sim.NewConfig(1, 70, 2, 2)
	d := make([]float64, 240)
	for i := range d {
		d[i] = 100
	}
	r := Tune(d, 15, c)
	if r.Candidates != 144 || r.Default.UnderMinutes != 60 {
		t.Fatalf("%+v", r)
	}
	y := YAML(r.Chosen)
	for _, want := range []string{"behavior:", "scaleUp:", "scaleDown:", "stabilizationWindowSeconds:", "selectPolicy: Max", "type: Percent"} {
		if !strings.Contains(y, want) {
			t.Errorf("yaml lacks %q:\n%s", want, y)
		}
	}
	if !strings.Contains(r.Table(), "default") {
		t.Fatal(r.Table())
	}
}

func TestTuneKeepsTheRule(t *testing.T) {
	c := sim.NewConfig(0.5, 70, 1, 100)
	var d []float64
	for i := 0; i < 360; i++ {
		d = append(d, []float64{7, 14}[(i/16)%2])
	}
	r := Tune(d, 15, c)
	if r.ChosenS.UnderMinutes > r.Default.UnderMinutes || r.ChosenS.ReplicaHours > 1.10*r.Default.ReplicaHours {
		t.Fatalf("rule violated: %+v", r)
	}
	if !r.Fallback && r.ChosenS.EventsPerHour > r.Default.EventsPerHour {
		t.Fatalf("chose a busier behavior: %+v", r)
	}
}

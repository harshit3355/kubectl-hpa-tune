// Package tune searches a fixed grid of HPA behaviors and picks the calmest
// one that is no worse than the Kubernetes default on under-provisioning and
// costs at most 10% more replica-hours.
package tune

import (
	"fmt"
	"strings"

	"github.com/harshit3355/kubectl-hpa-tune/internal/sim"
)

// CostSlack is the replica-hours a candidate may use relative to the default.
const CostSlack = 1.10

// Score is what one behavior did on a demand series.
type Score struct {
	EventsPerHour, UnderMinutes, ReplicaHours float64
}

// Candidate is one behavior and its score.
type Candidate struct {
	B sim.Behavior
	S Score
}

func score(r sim.Result) Score {
	return Score{r.EventsPerHour(), r.UnderMinutes(), r.ReplicaHours()}
}

// Grid is the candidate set: 6 x 4 x 3 x 2 = 144 behaviors.
func Grid() []sim.Behavior {
	upDefault := sim.DefaultBehavior().ScaleUp.Policies
	upFast := []sim.Policy{{Type: sim.Percent, Value: 200, PeriodSeconds: 15}, {Type: sim.Pods, Value: 8, PeriodSeconds: 15}}
	var g []sim.Behavior
	for _, dw := range []int{0, 60, 120, 300, 600, 900} {
		for _, dp := range []int{10, 25, 50, 100} {
			for _, uw := range []int{0, 30, 60} {
				for _, up := range [][]sim.Policy{upDefault, upFast} {
					g = append(g, sim.Behavior{
						ScaleUp:   sim.Rules{StabilizationWindowSeconds: uw, SelectPolicy: sim.SelectMax, Policies: up},
						ScaleDown: sim.Rules{StabilizationWindowSeconds: dw, SelectPolicy: sim.SelectMax, Policies: []sim.Policy{{Type: sim.Percent, Value: dp, PeriodSeconds: 60}}},
					})
				}
			}
		}
	}
	return g
}

// Select applies the rule: among candidates with under-provisioned minutes at
// most the default's and replica-hours at most CostSlack x the default's, the
// fewest scale events per hour, ties to fewer replica-hours (then grid
// order). ok is false when none qualifies; the caller keeps the default.
func Select(def Score, cands []Candidate) (best int, ok bool) {
	for i, c := range cands {
		if c.S.UnderMinutes > def.UnderMinutes || c.S.ReplicaHours > CostSlack*def.ReplicaHours {
			continue
		}
		if !ok || c.S.EventsPerHour < cands[best].S.EventsPerHour ||
			c.S.EventsPerHour == cands[best].S.EventsPerHour && c.S.ReplicaHours < cands[best].S.ReplicaHours {
			best, ok = i, true
		}
	}
	return best, ok
}

// Report is the outcome of tuning one workload.
type Report struct {
	Default    Score
	Chosen     sim.Behavior // the default when Fallback
	ChosenS    Score
	Fallback   bool // no candidate qualified
	Candidates int
}

// Tune scores the default and every grid candidate on demand (cores, one
// value per step seconds) and applies the selection rule.
func Tune(demand []float64, step float64, base sim.Config) Report {
	run := func(b sim.Behavior) Score {
		c := base
		c.B = b
		return score(sim.Run(demand, step, c))
	}
	def := run(sim.DefaultBehavior())
	var cands []Candidate
	for _, b := range Grid() {
		cands = append(cands, Candidate{b, run(b)})
	}
	rep := Report{Default: def, Chosen: sim.DefaultBehavior(), ChosenS: def, Candidates: len(cands)}
	if i, ok := Select(def, cands); ok {
		rep.Chosen, rep.ChosenS = cands[i].B, cands[i].S
	} else {
		rep.Fallback = true
	}
	return rep
}

// YAML renders spec.behavior for the chosen behavior.
func YAML(b sim.Behavior) string {
	var s strings.Builder
	s.WriteString("behavior:\n")
	for _, d := range []struct {
		name string
		r    sim.Rules
	}{{"scaleUp", b.ScaleUp}, {"scaleDown", b.ScaleDown}} {
		fmt.Fprintf(&s, "  %s:\n    stabilizationWindowSeconds: %d\n    selectPolicy: %s\n    policies:\n", d.name, d.r.StabilizationWindowSeconds, d.r.SelectPolicy)
		for _, p := range d.r.Policies {
			fmt.Fprintf(&s, "    - type: %s\n      value: %d\n      periodSeconds: %d\n", p.Type, p.Value, p.PeriodSeconds)
		}
	}
	return s.String()
}

// Table compares the choice with the Kubernetes default.
func (r Report) Table() string {
	var s strings.Builder
	fmt.Fprintf(&s, "%-12s %18s %20s %15s\n", "", "scale events/hour", "under-provisioned min", "replica-hours")
	fmt.Fprintf(&s, "%-12s %18.2f %20.1f %15.1f\n", "default", r.Default.EventsPerHour, r.Default.UnderMinutes, r.Default.ReplicaHours)
	name := "recommended"
	if r.Fallback {
		name = "recommended*"
	}
	fmt.Fprintf(&s, "%-12s %18.2f %20.1f %15.1f\n", name, r.ChosenS.EventsPerHour, r.ChosenS.UnderMinutes, r.ChosenS.ReplicaHours)
	if r.Fallback {
		fmt.Fprintf(&s, "* none of %d candidates was at least as good as the default on under-provisioning within 10%% extra replica-hours; keeping the default.\n", r.Candidates)
	}
	return s.String()
}

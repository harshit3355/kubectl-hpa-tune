// Package sim replays a CPU-demand series through the Kubernetes HPA control
// loop (autoscaling/v2 behavior included) and totals scale events,
// under-provisioned time and replica-seconds. The loop structure (15 s sync,
// tolerance, Utilization rule with unready pods, stabilization) is adapted
// from the validated simulator in keda-scaler-wait-slo; demand here is a CPU
// series instead of a message queue.
package sim

import "math"

// Policy types and select policies, as in autoscaling/v2.
const (
	Pods           = "Pods"
	Percent        = "Percent"
	SelectMax      = "Max"
	SelectMin      = "Min"
	SelectDisabled = "Disabled"
)

// Policy limits how fast replicas may change within PeriodSeconds.
type Policy struct {
	Type          string
	Value         int
	PeriodSeconds int
}

// Rules is one direction of HPA behavior.
type Rules struct {
	StabilizationWindowSeconds int
	SelectPolicy               string
	Policies                   []Policy
}

// Behavior is spec.behavior.
type Behavior struct{ ScaleUp, ScaleDown Rules }

// DefaultBehavior is what Kubernetes applies when spec.behavior is unset.
func DefaultBehavior() Behavior {
	return Behavior{
		ScaleUp:   Rules{0, SelectMax, []Policy{{Percent, 100, 15}, {Pods, 4, 15}}},
		ScaleDown: Rules{300, SelectMax, []Policy{{Percent, 100, 15}}},
	}
}

func (b Behavior) fill() Behavior {
	d := DefaultBehavior()
	if len(b.ScaleUp.Policies) == 0 {
		b.ScaleUp.Policies = d.ScaleUp.Policies
	}
	if len(b.ScaleDown.Policies) == 0 {
		b.ScaleDown.Policies = d.ScaleDown.Policies
	}
	if b.ScaleUp.SelectPolicy == "" {
		b.ScaleUp.SelectPolicy = SelectMax
	}
	if b.ScaleDown.SelectPolicy == "" {
		b.ScaleDown.SelectPolicy = SelectMax
	}
	return b
}

// Config is the workload and cluster.
type Config struct {
	Sync         float64 // HPA sync period, s (15)
	Tolerance    float64 // 0.1
	PodStart     float64 // pod creation to ready, s
	MetricWindow float64 // metrics-server averaging window, s (30)
	Request      float64 // CPU request per pod, cores
	LimitFactor  float64 // a ready pod serves up to Request*LimitFactor cores
	Target       float64 // Utilization target, percent of request
	Min, Max     int
	B            Behavior
}

// NewConfig returns Kubernetes defaults for the given workload.
func NewConfig(request, target float64, min, max int) Config {
	return Config{Sync: 15, Tolerance: 0.1, PodStart: 30, MetricWindow: 30, Request: request,
		LimitFactor: 1, Target: target, Min: min, Max: max, B: DefaultBehavior()}
}

// Result totals one run.
type Result struct {
	ScaleEvents    int
	UnderSeconds   float64 // demand > ready capacity
	ReplicaSeconds float64 // pod-seconds, creation to deletion
	Seconds        float64
}

func (r Result) EventsPerHour() float64 { return float64(r.ScaleEvents) / (r.Seconds / 3600) }
func (r Result) UnderMinutes() float64  { return r.UnderSeconds / 60 }
func (r Result) ReplicaHours() float64  { return r.ReplicaSeconds / 3600 }

type rec struct {
	t float64
	n int
}

// Run replays demand (cores, one value per step seconds, held constant over
// the step). The run starts with enough ready pods for the first sample.
// Pods that become ready mid-interval count as ready from the next 15 s tick.
func Run(demand []float64, step float64, c Config) Result {
	b := c.B.fill()
	ticks := int(float64(len(demand)) * step / c.Sync)
	res := Result{Seconds: float64(ticks) * c.Sync}
	if ticks == 0 {
		return res
	}
	at := func(k int) float64 {
		return demand[min(int(float64(k)*c.Sync/step), len(demand)-1)]
	}
	clamp := func(n int) int { return min(max(n, c.Min), c.Max) }
	pods := make([]float64, clamp(ceil(at(0)/(c.Request*c.Target/100)))) // ready-at times
	var (
		served     []float64 // cores served per tick, as metrics-server sees them
		recs       []rec
		ups, downs []rec
	)
	perTick := max(int(math.Round(c.MetricWindow/c.Sync)), 1)
	for k := 0; k < ticks; k++ {
		t := float64(k) * c.Sync
		ready := 0
		for _, r := range pods {
			if r <= t {
				ready++
			}
		}
		d := at(k)
		res.ReplicaSeconds += float64(len(pods)) * c.Sync
		capacity := float64(ready) * c.Request * c.LimitFactor
		if d > capacity+1e-9 {
			res.UnderSeconds += c.Sync
		}
		served = append(served, math.Min(d, capacity))
		if ready == 0 {
			continue
		}
		now := t + c.Sync
		cur := len(pods)
		unready := cur - ready // pods without a sample yet
		sum, n := 0.0, 0
		for i := len(served) - 1; i >= 0 && n < perTick; i-- {
			sum += served[i]
			n++
		}
		desired := utilization(sum/float64(n), c.Request, c.Target, cur, ready, unready, c.Tolerance)

		// Stabilization (stabilizeRecommendationWithBehaviors).
		up, down := desired, desired
		for _, r := range recs {
			if r.t > now-float64(b.ScaleUp.StabilizationWindowSeconds) {
				up = min(up, r.n)
			}
			if r.t > now-float64(b.ScaleDown.StabilizationWindowSeconds) {
				down = max(down, r.n)
			}
		}
		want := min(max(cur, up), down)
		keep := recs[:0]
		w := float64(max(b.ScaleUp.StabilizationWindowSeconds, b.ScaleDown.StabilizationWindowSeconds))
		for _, r := range recs {
			if r.t > now-w {
				keep = append(keep, r)
			}
		}
		recs = append(keep, rec{now, desired})

		// Rate limits (convertDesiredReplicasWithBehaviorRate).
		if want > cur {
			limit := max(upLimit(cur, ups, now, b.ScaleUp), cur)
			want = min(want, min(c.Max, limit))
		} else if want < cur {
			limit := min(downLimit(cur, downs, now, b.ScaleDown), cur)
			want = max(want, max(c.Min, limit))
		}
		want = clamp(want)
		switch {
		case want > cur:
			for i := cur; i < want; i++ {
				pods = append(pods, now+c.PodStart)
			}
			ups = append(ups, rec{now, want - cur})
			res.ScaleEvents++
		case want < cur:
			// Not-ready pods go first (newest first), then ready ones.
			for i := cur; i > want; i-- {
				j := len(pods) - 1
				pods = pods[:j]
			}
			downs = append(downs, rec{now, cur - want})
			res.ScaleEvents++
		}
		ups, downs = trim(ups, now, b.ScaleUp.Policies), trim(downs, now, b.ScaleDown.Policies)
	}
	return res
}

// utilization is the HPA Utilization rule on integer millicores and integer
// percent, as the controller computes it: usage is the pods' average served
// cores over the metric window; pods without a sample yet (unready) count as
// idle when scaling up and are left out when scaling down.
func utilization(usage, request, target float64, cur, ready, unready int, tol float64) int {
	use := int64(math.Round(usage * 1000))
	req := int64(math.Round(request * 1000))
	ratio := float64(use*100/(req*int64(ready))) / target
	if math.Abs(1-ratio) <= tol {
		return cur
	}
	if ratio > 1 && unready > 0 {
		r := float64(use*100/(req*int64(ready+unready))) / target
		if math.Abs(1-r) <= tol || r < 1 {
			return cur
		}
		return int(math.Ceil(r * float64(ready+unready)))
	}
	return int(math.Ceil(ratio * float64(ready)))
}

// changed sums replica changes of events inside the last periodSeconds
// (getReplicasChangePerPeriod: an event exactly periodSeconds old is outside).
func changed(ev []rec, now float64, period int) int {
	s := 0
	for _, e := range ev {
		if e.t > now-float64(period) {
			s += e.n
		}
	}
	return s
}

// upLimit is calculateScaleUpLimitWithScalingRules.
func upLimit(cur int, ev []rec, now float64, r Rules) int {
	if r.SelectPolicy == SelectDisabled {
		return cur
	}
	res, pick := math.MinInt32, func(a, b int) int { return max(a, b) }
	if r.SelectPolicy == SelectMin {
		res, pick = math.MaxInt32, func(a, b int) int { return min(a, b) }
	}
	for _, p := range r.Policies {
		start := cur - changed(ev, now, p.PeriodSeconds)
		var prop int
		if p.Type == Pods {
			prop = start + p.Value
		} else {
			prop = int(math.Ceil(float64(start) * (1 + float64(p.Value)/100)))
		}
		res = pick(res, prop)
	}
	return res
}

// downLimit is calculateScaleDownLimitWithBehaviors.
func downLimit(cur int, ev []rec, now float64, r Rules) int {
	if r.SelectPolicy == SelectDisabled {
		return cur
	}
	res, pick := math.MaxInt32, func(a, b int) int { return min(a, b) }
	if r.SelectPolicy == SelectMin {
		res, pick = math.MinInt32, func(a, b int) int { return max(a, b) }
	}
	for _, p := range r.Policies {
		start := cur + changed(ev, now, p.PeriodSeconds)
		var prop int
		if p.Type == Pods {
			prop = start - p.Value
		} else {
			prop = int(float64(start) * (1 - float64(p.Value)/100)) // the controller truncates here (int32 conversion); scale-up rounds up
		}
		res = pick(res, prop)
	}
	return res
}

func trim(ev []rec, now float64, ps []Policy) []rec {
	w := 0
	for _, p := range ps {
		w = max(w, p.PeriodSeconds)
	}
	keep := ev[:0]
	for _, e := range ev {
		if e.t > now-float64(w) {
			keep = append(keep, e)
		}
	}
	return keep
}

// ceil guards the initial sizing against float noise just above an integer.
func ceil(x float64) int { return int(math.Ceil(x - 1e-9)) }

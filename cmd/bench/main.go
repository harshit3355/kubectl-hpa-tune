// Command bench runs reports/PROTOCOL.md on data/workloads.csv.gz: per
// service, tune spec.behavior on the first 70% of minutes, then compare the
// Kubernetes default, a common-practice behavior and the tuned one on the rest.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"sync"

	"github.com/harshit3355/kubectl-hpa-tune/internal/data"
	"github.com/harshit3355/kubectl-hpa-tune/internal/sim"
	"github.com/harshit3355/kubectl-hpa-tune/internal/tune"
)

const (
	step    = 60.0 // one sample per minute
	request = 0.5  // container-units per pod
	target  = 70.0 // Utilization, percent of request
)

// common is the common-practice baseline: default scale-up, a 10-minute
// scale-down window and at most half the pods removed per minute.
func common() sim.Behavior {
	b := sim.DefaultBehavior()
	b.ScaleDown = sim.Rules{StabilizationWindowSeconds: 600, SelectPolicy: sim.SelectMax,
		Policies: []sim.Policy{{Type: sim.Percent, Value: 50, PeriodSeconds: 60}}}
	return b
}

// design reports whether id is in the design set (first SHA-256 byte even).
func design(id string) bool { h := sha256.Sum256([]byte(id)); return h[0]%2 == 0 }

// fill repeats the previous sample over gaps; leading gaps take the first sample.
func fill(d []float64) ([]float64, bool) {
	i := slices.IndexFunc(d, func(v float64) bool { return !math.IsNaN(v) })
	if i < 0 {
		return nil, false
	}
	out := slices.Clone(d)
	last := d[i]
	for k, v := range out {
		if math.IsNaN(v) {
			out[k] = last
		} else {
			last = v
		}
	}
	return out, true
}

type row struct {
	id          string
	maxR        int
	hours       float64 // evaluation part
	fallback    bool
	chosen      sim.Behavior
	def, cp, tu tune.Score
}

func evaluate(id string, d []float64) row {
	cut := len(d) * 7 / 10 // floor(0.7 N)
	tun, ev := d[:cut], d[cut:]
	peak := slices.Max(tun)
	maxR := max(10, int(math.Ceil(2*peak/(request*target/100)-1e-9)))
	cfg := sim.NewConfig(request, target, 1, maxR)
	rep := tune.Tune(tun, step, cfg)
	run := func(b sim.Behavior) tune.Score {
		c := cfg
		c.B = b
		r := sim.Run(ev, step, c)
		return tune.Score{EventsPerHour: r.EventsPerHour(), UnderMinutes: r.UnderMinutes(), ReplicaHours: r.ReplicaHours()}
	}
	return row{id: id, maxR: maxR, hours: float64(len(ev)) * step / 3600, fallback: rep.Fallback, chosen: rep.Chosen,
		def: run(sim.DefaultBehavior()), cp: run(common()), tu: run(rep.Chosen)}
}

// beats is the protocol's criterion: no more under-provisioning, at most
// CostSlack x the replica-hours, strictly fewer scale events.
func beats(x, base tune.Score) bool {
	return x.UnderMinutes <= base.UnderMinutes && x.ReplicaHours <= tune.CostSlack*base.ReplicaHours && x.EventsPerHour < base.EventsPerHour
}

// worse: more under-provisioning or more than CostSlack x the replica-hours.
func worse(x, base tune.Score) bool {
	return x.UnderMinutes > base.UnderMinutes || x.ReplicaHours > tune.CostSlack*base.ReplicaHours
}

func short(b sim.Behavior) string {
	up := "default"
	if b.ScaleUp.Policies[0].Value != 100 {
		up = "fast"
	}
	return fmt.Sprintf("up %ds %s / down %ds %d%%/%ds", b.ScaleUp.StabilizationWindowSeconds, up,
		b.ScaleDown.StabilizationWindowSeconds, b.ScaleDown.Policies[0].Value, b.ScaleDown.Policies[0].PeriodSeconds)
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return math.NaN()
	}
	s := slices.Clone(v)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

func pct(n, of int) string {
	return fmt.Sprintf("%d of %d (%.1f%%)", n, of, 100*float64(n)/float64(of))
}

func report(w io.Writer, set, in, sum string, rows []row) {
	n := len(rows)
	fmt.Fprintf(w, "# Benchmark: %s set\n\nInput `%s`, SHA-256 `%s`. %d services. Protocol: `reports/PROTOCOL.md`.\n\n", set, filepath.ToSlash(in), sum, n)
	var bD, wD, fb, bC, wC, cpB, cpW int
	for _, r := range rows {
		for _, c := range []struct {
			n  *int
			ok bool
		}{{&bD, beats(r.tu, r.def)}, {&wD, worse(r.tu, r.def)}, {&fb, r.fallback}, {&bC, beats(r.tu, r.cp)},
			{&wC, worse(r.tu, r.cp)}, {&cpB, beats(r.cp, r.def)}, {&cpW, worse(r.cp, r.def)}} {
			if c.ok {
				*c.n++
			}
		}
	}
	fmt.Fprintf(w, "## Headline (evaluation part, last 30%% of each service)\n\n| | services |\n|---|---|\n")
	fmt.Fprintf(w, "| tuned beats default (under-provisioning no higher, replica-hours <= 1.10x, strictly fewer scale events) | %s |\n", pct(bD, n))
	fmt.Fprintf(w, "| tuned worse than default on under-provisioning or cost | %s |\n", pct(wD, n))
	fmt.Fprintf(w, "| tuning fell back to the default (no candidate qualified on the tuning part) | %s |\n", pct(fb, n))
	fmt.Fprintf(w, "| tuned beats common practice | %s |\n", pct(bC, n))
	fmt.Fprintf(w, "| tuned worse than common practice on under-provisioning or cost | %s |\n", pct(wC, n))
	fmt.Fprintf(w, "| for reference: common practice beats default | %s |\n", pct(cpB, n))
	fmt.Fprintf(w, "| for reference: common practice worse than default on under-provisioning or cost | %s |\n\n", pct(cpW, n))

	fmt.Fprintf(w, "## Pooled over services\n\n| method | scale events/hour | under-provisioned min | replica-hours | median events ratio | median under ratio | median replica-hours ratio |\n|---|---:|---:|---:|---:|---:|---:|\n")
	for _, m := range []struct {
		name string
		get  func(row) tune.Score
	}{{"default", func(r row) tune.Score { return r.def }}, {"common practice", func(r row) tune.Score { return r.cp }}, {"tuned", func(r row) tune.Score { return r.tu }}} {
		var ev, hrs, under, rh float64
		var re, ru, rr []float64
		for _, r := range rows {
			s, d := m.get(r), r.def
			ev += s.EventsPerHour * r.hours
			hrs += r.hours
			under += s.UnderMinutes
			rh += s.ReplicaHours
			if d.EventsPerHour > 0 {
				re = append(re, s.EventsPerHour/d.EventsPerHour)
			}
			if d.UnderMinutes > 0 {
				ru = append(ru, s.UnderMinutes/d.UnderMinutes)
			}
			if d.ReplicaHours > 0 {
				rr = append(rr, s.ReplicaHours/d.ReplicaHours)
			}
		}
		fmt.Fprintf(w, "| %s | %.3f | %.0f | %.0f | %.3f (n=%d) | %.3f (n=%d) | %.3f (n=%d) |\n", m.name, ev/hrs, under, rh,
			median(re), len(re), median(ru), len(ru), median(rr), len(rr))
	}
	fmt.Fprintf(w, "\nRatios are to the default, over the services where the default's value is above zero (n).\n\n")

	counts := map[string]int{}
	for _, r := range rows {
		if !r.fallback {
			counts[short(r.chosen)]++
		}
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return counts[keys[i]] > counts[keys[j]] || counts[keys[i]] == counts[keys[j]] && keys[i] < keys[j]
	})
	fmt.Fprintf(w, "## Most chosen behaviors (services that did not fall back)\n\n| behavior | services |\n|---|---:|\n")
	for _, k := range keys[:min(10, len(keys))] {
		fmt.Fprintf(w, "| %s | %d |\n", k, counts[k])
	}
}

func writeCSV(w io.Writer, rows []row) {
	fmt.Fprintln(w, "service,max_replicas,fallback,chosen,default_events_per_hour,default_under_min,default_replica_hours,common_events_per_hour,common_under_min,common_replica_hours,tuned_events_per_hour,tuned_under_min,tuned_replica_hours")
	for _, r := range rows {
		fmt.Fprintf(w, "%s,%d,%t,%s", r.id, r.maxR, r.fallback, short(r.chosen))
		for _, s := range []tune.Score{r.def, r.cp, r.tu} {
			fmt.Fprintf(w, ",%.4f,%.2f,%.4f", s.EventsPerHour, s.UnderMinutes, s.ReplicaHours)
		}
		fmt.Fprintln(w)
	}
}

func main() {
	in := flag.String("in", "data/workloads.csv.gz", "extract built by cmd/dataset")
	set := flag.String("set", "design", "design or heldout")
	out := flag.String("out", "", "output prefix (default reports/bench-<set>); writes .md and .csv")
	par := flag.Int("j", runtime.NumCPU(), "services simulated in parallel")
	flag.Parse()
	if *set != "design" && *set != "heldout" {
		fatal(fmt.Errorf("-set must be design or heldout"))
	}
	if *out == "" {
		*out = "reports/bench-" + *set
	}
	raw, err := os.ReadFile(*in)
	if err != nil {
		fatal(err)
	}
	h := sha256.Sum256(raw)
	svcs, err := data.ReadExtract(bytes.NewReader(raw))
	if err != nil {
		fatal(err)
	}
	var todo []data.Service
	for _, s := range svcs {
		if design(s.ID) == (*set == "design") {
			todo = append(todo, s)
		}
	}
	rows := make([]row, len(todo))
	ok := make([]bool, len(todo))
	sem := make(chan struct{}, *par)
	var wg sync.WaitGroup
	for i, s := range todo {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			if d, good := fill(s.Demand); good && len(d) >= 10 {
				rows[i], ok[i] = evaluate(s.ID, d), true
			}
		}()
	}
	wg.Wait()
	var kept []row
	for i, r := range rows {
		if ok[i] {
			kept = append(kept, r)
		}
	}
	if len(kept) == 0 {
		fatal(fmt.Errorf("no services in the %s set", *set))
	}
	for _, ext := range []string{".md", ".csv"} {
		f, err := os.Create(*out + ext)
		if err != nil {
			fatal(err)
		}
		if ext == ".md" {
			report(f, *set, *in, hex.EncodeToString(h[:]), kept)
		} else {
			writeCSV(f, kept)
		}
		if err := f.Close(); err != nil {
			fatal(err)
		}
	}
	fmt.Printf("%s set: %d services (%d skipped); wrote %s.md and %s.csv\n", *set, len(kept), len(todo)-len(kept), *out, *out)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}

// kubectl-hpa-tune recommends an HPA spec.behavior for one workload by
// replaying its CPU-demand history through a simulator of the HPA controller.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/harshit3355/kubectl-hpa-tune/internal/data"
	"github.com/harshit3355/kubectl-hpa-tune/internal/sim"
	"github.com/harshit3355/kubectl-hpa-tune/internal/tune"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("kubectl-hpa-tune", flag.ContinueOnError)
	file := fs.String("file", "", "CSV of unix-seconds,demand-cores")
	prom := fs.String("prometheus", "", "Prometheus base URL")
	query := fs.String("query", "", "PromQL returning demand in cores (one series)")
	rng := fs.String("range", "7d", "history to fetch (e.g. 7d, 36h)")
	step := fs.Duration("step", time.Minute, "query_range step")
	request := fs.Float64("request", 0, "CPU request per pod, cores")
	target := fs.Float64("target", 70, "HPA CPU utilization target, percent of request")
	minR := fs.Int("min", 1, "minReplicas")
	maxR := fs.Int("max", 0, "maxReplicas")
	lf := fs.Float64("limit-factor", 1, "a ready pod serves up to request x limit-factor cores")
	podStart := fs.Float64("pod-start", 30, "seconds from pod creation to ready")
	hpaRef := fs.String("hpa", "", "namespace/name of an HPA to read request, target, min, max and the query from, with kubectl; flags you give win")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *hpaRef != "" {
		ns, name, ok := strings.Cut(*hpaRef, "/")
		if !ok || ns == "" || name == "" {
			return fmt.Errorf("--hpa wants namespace/name")
		}
		h, util, err := getHPA(ns, name)
		if err != nil {
			return err
		}
		given := map[string]bool{}
		fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
		if !given["target"] {
			*target = util
		}
		if !given["min"] && h.Spec.MinReplicas != nil {
			*minR = *h.Spec.MinReplicas
		}
		if !given["max"] {
			*maxR = h.Spec.MaxReplicas
		}
		if !given["request"] {
			if *request, err = podRequest(ns, h); err != nil {
				return err
			}
		}
		fmt.Fprintf(out, "# hpa %s: request %g cores, target %g%%, %d-%d replicas\n", *hpaRef, *request, *target, *minR, *maxR)
		if len(h.Spec.Metrics) > 1 {
			fmt.Fprintln(out, "# this HPA also scales on other metrics; only CPU is simulated")
		}
		if *prom != "" && !given["query"] {
			if *query, err = demandQuery(ns, h); err != nil {
				return err
			}
			fmt.Fprintf(out, "# query: %s\n", *query)
		}
	}
	switch {
	case (*file == "") == (*prom == ""):
		return fmt.Errorf("give exactly one of --file or --prometheus")
	case *prom != "" && *query == "":
		return fmt.Errorf("--prometheus needs --query or --hpa")
	case *request <= 0 || *target <= 0 || *lf <= 0:
		return fmt.Errorf("--request, --target and --limit-factor must be positive")
	case *minR < 1 || *maxR < *minR:
		return fmt.Errorf("need 1 <= --min <= --max")
	}
	var s data.Series
	var err error
	if *file != "" {
		f, e := os.Open(*file)
		if e != nil {
			return e
		}
		defer f.Close()
		s, err = data.ReadCSV(f)
	} else {
		var d time.Duration
		if d, err = data.ParseRange(*rng); err == nil {
			s, err = data.Prometheus(*prom, *query, d, *step, time.Now())
		}
	}
	if err != nil {
		return err
	}
	cfg := sim.NewConfig(*request, *target, *minR, *maxR)
	cfg.LimitFactor, cfg.PodStart = *lf, *podStart
	rep := tune.Tune(s.Demand, s.Step, cfg)
	fmt.Fprintf(out, "# %d samples every %gs (%.1f h of history), %d candidates\n", len(s.Demand), s.Step, float64(len(s.Demand))*s.Step/3600, rep.Candidates)
	fmt.Fprint(out, tune.YAML(rep.Chosen))
	fmt.Fprintln(out)
	fmt.Fprint(out, rep.Table())
	return nil
}

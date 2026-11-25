// Predict prints what the simulator expects for the default behavior and for
// the behavior kubectl-hpa-tune recommends, on the same demand CSV and
// workload settings the end-to-end test uses. It is the "simulated" column of
// the fidelity check.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"

	"github.com/harshit3355/kubectl-hpa-tune/internal/data"
	"github.com/harshit3355/kubectl-hpa-tune/internal/sim"
	"github.com/harshit3355/kubectl-hpa-tune/internal/tune"
)

func main() {
	file := flag.String("file", "", "demand CSV")
	request := flag.Float64("request", 0.2, "CPU request per pod, cores")
	target := flag.Float64("target", 70, "utilization target, percent")
	maxR := flag.Int("max", 15, "maxReplicas")
	podStart := flag.Float64("pod-start", 15, "seconds to ready")
	flag.Parse()
	f, err := os.Open(*file)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	s, err := data.ReadCSV(f)
	if err != nil {
		log.Fatal(err)
	}
	cfg := sim.NewConfig(*request, *target, 1, *maxR)
	cfg.PodStart = *podStart
	rep := tune.Tune(s.Demand, s.Step, cfg)
	for _, c := range []struct {
		name string
		b    sim.Behavior
	}{{"default", sim.DefaultBehavior()}, {"tuned", rep.Chosen}} {
		cfg.B = c.b
		r := sim.Run(s.Demand, s.Step, cfg)
		fmt.Printf("%s %d %.1f\n", c.name, r.ScaleEvents, r.ReplicaHours()*60)
	}
}

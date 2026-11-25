// Workload and load generator for the kind end-to-end test (stdlib only).
//
//	app server  -work 20ms           burns that much CPU per request
//	app loadgen -target URL -schedule FILE
//
// The schedule file is whitespace-separated numbers: step_seconds, then the
// requests per second for each step. The load generator sends Poisson
// arrivals, one goroutine and one new connection per request (so the Service
// balances across pods as they come and go), and reports per step on /metrics
// and in its log.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: app server|loadgen [flags]")
	}
	switch os.Args[1] {
	case "server":
		server(os.Args[2:])
	case "loadgen":
		loadgen(os.Args[2:])
	default:
		log.Fatalf("unknown mode %q", os.Args[1])
	}
}

var sink atomic.Uint64

func spin(n int) {
	x := uint64(1)
	for i := 0; i < n; i++ {
		x = x*6364136223846793005 + 1442695040888963407
	}
	sink.Store(x)
}

// calibrate returns the loop count that takes d of CPU on an unthrottled
// core: the fastest of several short trials, because a CFS-throttled trial
// only looks slower.
func calibrate(d time.Duration) int {
	const probe = 2_000_000
	best := time.Hour
	for i := 0; i < 40; i++ {
		t := time.Now()
		spin(probe)
		best = min(best, time.Since(t))
	}
	return int(float64(probe) * float64(d) / float64(best))
}

func server(args []string) {
	fs := flag.NewFlagSet("server", flag.ExitOnError)
	work := fs.Duration("work", 20*time.Millisecond, "CPU time per request")
	addr := fs.String("addr", ":8080", "listen address")
	fs.Parse(args)
	n := calibrate(*work)
	log.Printf("work %v = %d loops", *work, n)
	http.HandleFunc("/work", func(w http.ResponseWriter, r *http.Request) {
		// In slices, so work for a client that already gave up stops.
		for i := 0; i < 10; i++ {
			if r.Context().Err() != nil {
				return
			}
			spin(n / 10)
		}
		fmt.Fprintln(w, "ok")
	})
	http.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "ok") })
	log.Fatal(http.ListenAndServe(*addr, nil))
}

type step struct {
	rps                          float64
	sent, done, timedOut, failed atomic.Int64
	mu                           sync.Mutex
	lat                          []float64 // seconds; failures count at the timeout
}

func p95(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	s := slices.Clone(v)
	slices.Sort(s)
	return s[min(len(s)-1, int(math.Ceil(0.95*float64(len(s))))-1)]
}

func readSchedule(path string) (time.Duration, []float64, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, nil, err
	}
	f := strings.Fields(string(b))
	if len(f) < 2 {
		return 0, nil, fmt.Errorf("%s: want step_seconds then one rate per step", path)
	}
	v := make([]float64, len(f))
	for i, s := range f {
		if v[i], err = strconv.ParseFloat(s, 64); err != nil || v[i] < 0 {
			return 0, nil, fmt.Errorf("%s: bad number %q", path, s)
		}
	}
	if v[0] <= 0 {
		return 0, nil, fmt.Errorf("%s: step_seconds must be positive", path)
	}
	return time.Duration(v[0] * float64(time.Second)), v[1:], nil
}

func loadgen(args []string) {
	fs := flag.NewFlagSet("loadgen", flag.ExitOnError)
	target := fs.String("target", "", "URL to request")
	sched := fs.String("schedule", "/etc/schedule/schedule.txt", "schedule file")
	timeout := fs.Duration("timeout", 2*time.Second, "per-request timeout")
	addr := fs.String("addr", ":8080", "metrics address")
	fs.Parse(args)
	stepDur, rates, err := readSchedule(*sched)
	if err != nil || *target == "" {
		log.Fatalf("schedule/target: %v", err)
	}
	steps := make([]*step, len(rates))
	for i, r := range rates {
		steps[i] = &step{rps: r}
	}
	var cur atomic.Int64
	cur.Store(-1)
	line := func(i int, s *step) string {
		s.mu.Lock()
		p := p95(s.lat)
		s.mu.Unlock()
		return fmt.Sprintf("step %d rps %g sent %d completed %d timed_out %d failed %d p95_ms %.1f",
			i, s.rps, s.sent.Load(), s.done.Load(), s.timedOut.Load(), s.failed.Load(), p*1000)
	}
	http.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		var sent, done, to, failed int64
		var all []float64
		for i, s := range steps {
			sent, done, to, failed = sent+s.sent.Load(), done+s.done.Load(), to+s.timedOut.Load(), failed+s.failed.Load()
			s.mu.Lock()
			all = append(all, s.lat...)
			s.mu.Unlock()
			fmt.Fprintf(w, "loadgen_step_sent{step=\"%d\"} %d\nloadgen_step_completed{step=\"%d\"} %d\nloadgen_step_timed_out{step=\"%d\"} %d\nloadgen_step_p95_seconds{step=\"%d\"} %g\n",
				i, s.sent.Load(), i, s.done.Load(), i, s.timedOut.Load(), i, func() float64 { s.mu.Lock(); defer s.mu.Unlock(); return p95(s.lat) }())
		}
		fmt.Fprintf(w, "loadgen_sent_total %d\nloadgen_completed_total %d\nloadgen_timed_out_total %d\nloadgen_failed_total %d\nloadgen_p95_seconds %g\nloadgen_finished %d\n",
			sent, done, to, failed, p95(all), map[bool]int{true: 1}[cur.Load() >= int64(len(steps))])
	})
	go func() { log.Fatal(http.ListenAndServe(*addr, nil)) }()

	// A new connection per request: the Service balances per connection.
	client := &http.Client{Timeout: *timeout, Transport: &http.Transport{DisableKeepAlives: true}}
	fire := func(s *step) {
		start := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), *timeout)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, *target, nil)
		resp, err := client.Do(req)
		lat := time.Since(start).Seconds()
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				err = fmt.Errorf("status %d", resp.StatusCode)
			}
		}
		switch {
		case err == nil:
			s.done.Add(1)
		case ctx.Err() != nil:
			s.timedOut.Add(1)
			s.failed.Add(1)
			lat = timeout.Seconds()
		default:
			s.failed.Add(1)
			lat = timeout.Seconds()
		}
		s.mu.Lock()
		s.lat = append(s.lat, lat)
		s.mu.Unlock()
	}

	log.Printf("schedule: %d steps of %v, target %s", len(steps), stepDur, *target)
	t0 := time.Now()
	var wg sync.WaitGroup
	for i, s := range steps {
		cur.Store(int64(i))
		end := t0.Add(time.Duration(i+1) * stepDur)
		next := time.Now()
		for s.rps > 0 {
			next = next.Add(time.Duration(rand.ExpFloat64() / s.rps * float64(time.Second)))
			if !next.Before(end) {
				break
			}
			time.Sleep(time.Until(next))
			s.sent.Add(1)
			wg.Add(1)
			go func() { defer wg.Done(); fire(s) }()
		}
		time.Sleep(time.Until(end))
		log.Print(line(i, s))
	}
	wg.Wait()
	cur.Store(int64(len(steps)))
	log.Print("finished")
	select {} // keep serving /metrics
}

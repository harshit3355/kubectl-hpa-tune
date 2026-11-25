// Command dataset builds data/workloads.csv.gz from Alibaba's
// cluster-trace-microservices-v2022 MSMetricsUpdate_*.tar.gz files (or plain
// .csv files): per-service CPU demand per minute, summed over the service's
// instances. See data/README.md.
package main

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// svc holds one service's per-minute sums and instance counts.
type svc struct {
	sum []float32
	cnt []uint16
}

// Acc accumulates minutes [0, minutes).
type Acc struct {
	mu      sync.Mutex
	minutes int
	by      map[string]*svc
}

func NewAcc(minutes int) *Acc { return &Acc{minutes: minutes, by: map[string]*svc{}} }

// Read adds every row of an MSMetrics CSV: timestamp(ms),msname,msinstanceid,
// nodeid,cpu_utilization,memory_utilization. Rows outside the window or
// malformed are skipped and counted in bad.
func (a *Acc) Read(r io.Reader) (rows, bad int, err error) {
	local := map[string]*svc{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		line := sc.Bytes()
		// timestamp,msname,msinstanceid,nodeid,cpu_utilization,...
		var f [5][]byte
		rest, ok := line, true
		for i := range f {
			j := bytes.IndexByte(rest, ',')
			if j < 0 {
				if i < 4 {
					ok = false
					break
				}
				j = len(rest)
			}
			f[i], rest = rest[:j], rest[min(j+1, len(rest)):]
		}
		if !ok {
			bad++
			continue
		}
		ts, e1 := strconv.ParseInt(string(f[0]), 10, 64)
		u, e2 := strconv.ParseFloat(string(f[4]), 64)
		m := int(ts / 60000)
		if e1 != nil || e2 != nil || m < 0 || m >= a.minutes || u < 0 || math.IsNaN(u) {
			bad++ // includes the header line
			continue
		}
		s := local[string(f[1])]
		if s == nil {
			s = &svc{make([]float32, a.minutes), make([]uint16, a.minutes)}
			local[string(f[1])] = s
		}
		s.sum[m] += float32(u)
		s.cnt[m]++
		rows++
	}
	a.merge(local)
	return rows, bad, sc.Err()
}

func (a *Acc) merge(local map[string]*svc) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, s := range local {
		g := a.by[k]
		if g == nil {
			a.by[k] = s
			continue
		}
		for i := range s.sum { // files cover disjoint minutes, but add anyway
			g.sum[i] += s.sum[i]
			g.cnt[i] += s.cnt[i]
		}
	}
}

// Filter says which services are kept.
type Filter struct {
	MinCoverage float64 // share of minutes with at least one instance sample
	MinMean     float64 // mean demand, container-units
	MinCV       float64 // std/mean of demand
}

// Stats counts what the filter dropped.
type Stats struct {
	Seen, DropCoverage, DropMean, DropCV, Kept int
}

// Service is one kept series; NaN marks a minute with no sample.
type Service struct {
	ID        string
	Instances int // median instance count over sampled minutes
	Demand    []float64
}

// Select applies the filter in the order coverage, mean, variation.
func (a *Acc) Select(f Filter) ([]Service, Stats) {
	var st Stats
	var out []Service
	for id, s := range a.by {
		st.Seen++
		d := make([]float64, a.minutes)
		var n int
		var cnts []int
		for i := range d {
			if s.cnt[i] == 0 {
				d[i] = math.NaN()
				continue
			}
			d[i] = float64(s.sum[i])
			n++
			cnts = append(cnts, int(s.cnt[i]))
		}
		if float64(n) < f.MinCoverage*float64(a.minutes) {
			st.DropCoverage++
			continue
		}
		var mean float64
		for _, v := range d {
			if v == v {
				mean += v
			}
		}
		mean /= float64(n)
		if mean < f.MinMean {
			st.DropMean++
			continue
		}
		var ss float64
		for _, v := range d {
			if v == v {
				ss += (v - mean) * (v - mean)
			}
		}
		if math.Sqrt(ss/float64(n))/mean < f.MinCV {
			st.DropCV++
			continue
		}
		slices.Sort(cnts)
		out = append(out, Service{id, cnts[len(cnts)/2], d})
		st.Kept++
	}
	return out, st
}

// hashKey orders services by SHA-256 of the id, so a cap keeps an unbiased
// subset that does not depend on map order.
func hashKey(id string) string { h := sha256.Sum256([]byte(id)); return hex.EncodeToString(h[:]) }

// Write emits one row per service: id, instances, then demand per minute
// (3 decimals, empty where there was no sample).
func Write(w io.Writer, svcs []Service) error {
	gz, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return err
	}
	bw := bufio.NewWriter(gz)
	sort.Slice(svcs, func(i, j int) bool { return svcs[i].ID < svcs[j].ID })
	for _, s := range svcs {
		bw.WriteString(s.ID)
		bw.WriteByte(',')
		bw.WriteString(strconv.Itoa(s.Instances))
		for _, v := range s.Demand {
			bw.WriteByte(',')
			if v == v {
				bw.WriteString(strconv.FormatFloat(math.Round(v*1000)/1000, 'f', -1, 64))
			}
		}
		bw.WriteByte('\n')
	}
	if err := bw.Flush(); err != nil {
		return err
	}
	return gz.Close()
}

// ReadExtract parses what Write produced.
func ReadExtract(r io.Reader) ([]Service, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, err
	}
	sc := bufio.NewScanner(gz)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	var out []Service
	for sc.Scan() {
		f := strings.Split(sc.Text(), ",")
		n, err := strconv.Atoi(f[1])
		if err != nil {
			return nil, err
		}
		s := Service{ID: f[0], Instances: n}
		for _, x := range f[2:] {
			if x == "" {
				s.Demand = append(s.Demand, math.NaN())
				continue
			}
			v, err := strconv.ParseFloat(x, 64)
			if err != nil {
				return nil, err
			}
			s.Demand = append(s.Demand, v)
		}
		out = append(out, s)
	}
	return out, sc.Err()
}

func readFile(a *Acc, path string) (int, int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	if !strings.HasSuffix(path, ".tar.gz") {
		return a.Read(f)
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		return 0, 0, err
	}
	tr := tar.NewReader(gz)
	var rows, bad int
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return rows, bad, nil
		}
		if err != nil {
			return rows, bad, err
		}
		if strings.HasSuffix(h.Name, ".csv") {
			r, b, err := a.Read(tr)
			rows, bad = rows+r, bad+b
			if err != nil {
				return rows, bad, err
			}
		}
	}
}

func main() {
	in := flag.String("in", "./data/raw", "directory of MSMetricsUpdate_*.tar.gz (or .csv)")
	out := flag.String("out", "data/workloads.csv.gz", "output")
	minutes := flag.Int("minutes", 0, "minutes of history (default: 30 per input file)")
	maxSvc := flag.Int("max-services", 1500, "keep at most this many services, lowest SHA-256 of id first")
	par := flag.Int("j", 4, "files read in parallel")
	cov := flag.Float64("min-coverage", 0.95, "minimum share of minutes with a sample")
	mean := flag.Float64("min-mean", 1.0, "minimum mean demand (container-units: one fully busy container = 1)")
	cv := flag.Float64("min-cv", 0.15, "minimum std/mean of demand")
	flag.Parse()

	files, _ := filepath.Glob(filepath.Join(*in, "MSMetricsUpdate_*.tar.gz"))
	if len(files) == 0 {
		files, _ = filepath.Glob(filepath.Join(*in, "*.csv"))
	}
	if len(files) == 0 {
		fatal(fmt.Errorf("no input files in %s", *in))
	}
	if *minutes == 0 {
		*minutes = 30 * len(files)
	}
	acc := NewAcc(*minutes)
	sem := make(chan struct{}, *par)
	var wg sync.WaitGroup
	var rowsTot, badTot int
	var tot sync.Mutex
	for _, p := range files {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			r, b, err := readFile(acc, p)
			if err != nil {
				fatal(fmt.Errorf("%s: %w", p, err))
			}
			tot.Lock()
			rowsTot, badTot = rowsTot+r, badTot+b
			tot.Unlock()
			fmt.Fprintf(os.Stderr, "%s: %d rows, %d skipped\n", filepath.Base(p), r, b)
		}()
	}
	wg.Wait()
	svcs, st := acc.Select(Filter{*cov, *mean, *cv})
	fmt.Printf("input: %d files, %d rows (%d skipped lines), %d minutes, %d services\n", len(files), rowsTot, badTot, *minutes, st.Seen)
	fmt.Printf("dropped: %d coverage < %.0f%%, %d mean demand < %g, %d std/mean < %g; passed: %d\n",
		st.DropCoverage, *cov*100, st.DropMean, *mean, st.DropCV, *cv, st.Kept)
	if len(svcs) > *maxSvc {
		sort.Slice(svcs, func(i, j int) bool { return hashKey(svcs[i].ID) < hashKey(svcs[j].ID) })
		fmt.Printf("capped to the %d services with the lowest SHA-256 of id (dropped %d)\n", *maxSvc, len(svcs)-*maxSvc)
		svcs = svcs[:*maxSvc]
	}
	f, err := os.Create(*out)
	if err != nil {
		fatal(err)
	}
	if err := Write(f, svcs); err != nil {
		fatal(err)
	}
	if err := f.Close(); err != nil {
		fatal(err)
	}
	fi, _ := os.Stat(*out)
	fmt.Printf("wrote %s: %d services, %d bytes\n", *out, len(svcs), fi.Size())
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}

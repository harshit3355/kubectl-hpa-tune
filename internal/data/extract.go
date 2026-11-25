package data

import (
	"bufio"
	"compress/gzip"
	"io"
	"math"
	"strconv"
	"strings"
)

// Service is one series of data/workloads.csv.gz; NaN marks a minute with no sample.
type Service struct {
	ID        string
	Instances int // median instance count over sampled minutes
	Demand    []float64
}

// ReadExtract parses data/workloads.csv.gz as cmd/dataset writes it.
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

// Package data loads a workload's demand history (CPU cores) from a CSV file
// or a Prometheus query_range and puts it on a regular grid.
package data

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Series is demand in cores, one value per Step seconds, held over the step.
type Series struct {
	Step   float64
	Demand []float64
}

// ReadCSV reads "unix-seconds,demand-cores" rows (header optional) and
// returns a regular series at the median spacing, repeating the last value
// across gaps.
func ReadCSV(r io.Reader) (Series, error) {
	rows, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return Series{}, err
	}
	var ts, v []float64
	for i, row := range rows {
		if len(row) < 2 {
			return Series{}, fmt.Errorf("row %d: want unix-seconds,demand-cores", i+1)
		}
		t, e1 := strconv.ParseFloat(strings.TrimSpace(row[0]), 64)
		d, e2 := strconv.ParseFloat(strings.TrimSpace(row[1]), 64)
		if e1 != nil || e2 != nil {
			if i == 0 {
				continue // header
			}
			return Series{}, fmt.Errorf("row %d: not numeric", i+1)
		}
		ts, v = append(ts, t), append(v, d)
	}
	return Regularize(ts, v)
}

// Regularize resamples (ts, v) onto a grid at the median spacing.
func Regularize(ts, v []float64) (Series, error) {
	if len(ts) < 2 {
		return Series{}, fmt.Errorf("need at least 2 samples, have %d", len(ts))
	}
	gaps := make([]float64, 0, len(ts)-1)
	for i := 1; i < len(ts); i++ {
		if ts[i] <= ts[i-1] {
			return Series{}, fmt.Errorf("timestamps must increase (sample %d)", i+1)
		}
		gaps = append(gaps, ts[i]-ts[i-1])
	}
	slices.Sort(gaps)
	step := gaps[len(gaps)/2]
	n := int((ts[len(ts)-1]-ts[0])/step) + 1
	out := make([]float64, n)
	j := 0
	for i := range out {
		t := ts[0] + float64(i)*step
		for j+1 < len(ts) && ts[j+1] <= t+1e-9 {
			j++
		}
		out[i] = v[j]
	}
	return Series{step, out}, nil
}

// ParseRange accepts Go durations plus a d suffix for days ("7d").
func ParseRange(s string) (time.Duration, error) {
	if days, ok := strings.CutSuffix(s, "d"); ok {
		n, err := strconv.ParseFloat(days, 64)
		if err != nil {
			return 0, err
		}
		return time.Duration(n * 24 * float64(time.Hour)), nil
	}
	return time.ParseDuration(s)
}

// Prometheus runs query as query_range over the last rng at the given step
// and returns the first returned series.
func Prometheus(base, query string, rng, step time.Duration, now time.Time) (Series, error) {
	q := url.Values{
		"query": {query},
		"start": {strconv.FormatInt(now.Add(-rng).Unix(), 10)},
		"end":   {strconv.FormatInt(now.Unix(), 10)},
		"step":  {strconv.FormatFloat(step.Seconds(), 'f', -1, 64)},
	}
	resp, err := http.Get(strings.TrimRight(base, "/") + "/api/v1/query_range?" + q.Encode())
	if err != nil {
		return Series{}, err
	}
	defer resp.Body.Close()
	var body struct {
		Status    string `json:"status"`
		Error     string `json:"error"`
		ErrorType string `json:"errorType"`
		Data      struct {
			Result []struct {
				Values [][2]any `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256<<20)).Decode(&body); err != nil {
		return Series{}, fmt.Errorf("prometheus: HTTP %d: %w", resp.StatusCode, err)
	}
	if body.Status != "success" {
		return Series{}, fmt.Errorf("prometheus: %s: %s", body.ErrorType, body.Error)
	}
	if len(body.Data.Result) == 0 {
		return Series{}, fmt.Errorf("prometheus: query returned no series")
	}
	if len(body.Data.Result) > 1 {
		return Series{}, fmt.Errorf("prometheus: query returned %d series, aggregate it to one (sum(...))", len(body.Data.Result))
	}
	var ts, v []float64
	for _, p := range body.Data.Result[0].Values {
		t, ok1 := p[0].(float64)
		s, ok2 := p[1].(string)
		d, err := strconv.ParseFloat(s, 64)
		if !ok1 || !ok2 || err != nil || d != d {
			continue // NaN and malformed samples are skipped and filled forward
		}
		ts, v = append(ts, t), append(v, d)
	}
	return Regularize(ts, v)
}

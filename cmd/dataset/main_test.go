package main

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/harshit3355/kubectl-hpa-tune/internal/data"
)

// A tiny fixture: 6 minutes. MS_A has 2 instances and varies; MS_B is flat;
// MS_C is tiny; MS_D misses most minutes. One malformed line and the header.
const fixture = `timestamp,msname,msinstanceid,nodeid,cpu_utilization,memory_utilization
0,MS_A,MS_A_POD_0,N1,1.0,0.1
0,MS_A,MS_A_POD_1,N2,1.0,0.1
60000,MS_A,MS_A_POD_0,N1,2.0,0.1
60000,MS_A,MS_A_POD_1,N2,2.0,0.1
120000,MS_A,MS_A_POD_0,N1,0.5,0.1
120000,MS_A,MS_A_POD_1,N2,0.5,0.1
180000,MS_A,MS_A_POD_0,N1,3.0,0.1
240000,MS_A,MS_A_POD_0,N1,1.0,0.1
300000,MS_A,MS_A_POD_0,N1,1.0,0.1
0,MS_B,MS_B_POD_0,N1,2.0,0.1
60000,MS_B,MS_B_POD_0,N1,2.0,0.1
120000,MS_B,MS_B_POD_0,N1,2.0,0.1
180000,MS_B,MS_B_POD_0,N1,2.0,0.1
240000,MS_B,MS_B_POD_0,N1,2.0,0.1
300000,MS_B,MS_B_POD_0,N1,2.0,0.1
0,MS_C,MS_C_POD_0,N1,0.01,0.1
60000,MS_C,MS_C_POD_0,N1,0.05,0.1
120000,MS_C,MS_C_POD_0,N1,0.01,0.1
180000,MS_C,MS_C_POD_0,N1,0.05,0.1
240000,MS_C,MS_C_POD_0,N1,0.01,0.1
300000,MS_C,MS_C_POD_0,N1,0.05,0.1
0,MS_D,MS_D_POD_0,N1,3.0,0.1
garbage line
360000,MS_A,MS_A_POD_0,N1,9.0,0.1
`

func TestExtractFixture(t *testing.T) {
	a := NewAcc(6)
	rows, bad, err := a.Read(strings.NewReader(fixture))
	if err != nil || rows != 22 || bad != 3 { // header, garbage, minute 6 outside the window
		t.Fatalf("rows=%d bad=%d err=%v", rows, bad, err)
	}
	svcs, st := a.Select(Filter{MinCoverage: 0.9, MinMean: 1, MinCV: 0.15})
	want := Stats{Seen: 4, DropCoverage: 1, DropMean: 1, DropCV: 1, Kept: 1}
	if st != want || len(svcs) != 1 || svcs[0].ID != "MS_A" {
		t.Fatalf("stats %+v svcs %+v", st, svcs)
	}
	// Sum over instances per minute; counts are 2,2,2,1,1,1 so the median (upper) is 2.
	wantD := []float64{2, 4, 1, 3, 1, 1}
	for i, w := range wantD {
		if svcs[0].Demand[i] != w {
			t.Fatalf("demand %v, want %v", svcs[0].Demand, wantD)
		}
	}
	if svcs[0].Instances != 2 {
		t.Fatalf("instances %d", svcs[0].Instances)
	}
}

func TestExtractRoundTrip(t *testing.T) {
	in := []Service{{ID: "MS_1", Instances: 3, Demand: []float64{1.5, math.NaN(), 2.25}}, {ID: "MS_0", Instances: 1, Demand: []float64{0.1234567, 2, 3}}}
	var b bytes.Buffer
	if err := Write(&b, in); err != nil {
		t.Fatal(err)
	}
	out, err := data.ReadExtract(&b)
	if err != nil || len(out) != 2 || out[0].ID != "MS_0" || out[0].Demand[0] != 0.123 ||
		!math.IsNaN(out[1].Demand[1]) || out[1].Instances != 3 {
		t.Fatalf("%+v %v", out, err)
	}
}

package data

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestReadCSVFillsGaps(t *testing.T) {
	s, err := ReadCSV(strings.NewReader("ts,cores\n0,1\n60,2\n180,4\n240,5\n"))
	if err != nil {
		t.Fatal(err)
	}
	// median gap 60 s: the 120 s sample is missing and repeats the last value.
	want := []float64{1, 2, 2, 4, 5}
	if s.Step != 60 || len(s.Demand) != 5 {
		t.Fatalf("%+v", s)
	}
	for i, w := range want {
		if s.Demand[i] != w {
			t.Fatalf("demand %v, want %v", s.Demand, want)
		}
	}
}

func TestReadCSVErrors(t *testing.T) {
	for _, in := range []string{"0,1\n", "0,1\n0,2\n", "0,1\nx,2\n"} {
		if _, err := ReadCSV(strings.NewReader(in)); err == nil {
			t.Errorf("%q: want error", in)
		}
	}
}

func TestParseRange(t *testing.T) {
	if d, _ := ParseRange("7d"); d != 7*24*time.Hour {
		t.Fatal(d)
	}
	if d, _ := ParseRange("90m"); d != 90*time.Minute {
		t.Fatal(d)
	}
}

func TestPrometheus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query_range" || r.URL.Query().Get("step") != "60" {
			t.Errorf("bad request %s", r.URL)
		}
		w.Write([]byte(`{"status":"success","data":{"result":[{"values":[[0,"1"],[60,"NaN"],[120,"3"]]}]}}`))
	}))
	defer srv.Close()
	s, err := Prometheus(srv.URL, "sum(x)", time.Hour, time.Minute, time.Unix(3600, 0))
	if err != nil {
		t.Fatal(err)
	}
	if s.Step != 120 || len(s.Demand) != 2 || s.Demand[1] != 3 {
		t.Fatalf("%+v", s)
	}
}

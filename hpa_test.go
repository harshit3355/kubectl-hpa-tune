package main

import (
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	testHPA = `{"spec":{"scaleTargetRef":{"apiVersion":"apps/v1","kind":"Deployment","name":"web"},"minReplicas":2,"maxReplicas":40,
		"metrics":[{"type":"Resource","resource":{"name":"cpu","target":{"type":"Utilization","averageUtilization":65}}}]}}`
	testDeploy = `{"spec":{"template":{"spec":{
		"initContainers":[{"name":"migrate","resources":{}},{"name":"proxy","restartPolicy":"Always","resources":{"requests":{"cpu":"100m"}}}],
		"containers":[{"name":"app","resources":{"requests":{"cpu":"400m","memory":"1Gi"}}}]}}}}`
)

// fakeKubectl answers "get" by the last argument and fails on anything else.
func fakeKubectl(t *testing.T, answers map[string]string) {
	old := kubectl
	t.Cleanup(func() { kubectl = old })
	kubectl = func(args ...string) ([]byte, error) {
		what := args[len(args)-1]
		if a, ok := answers[what]; ok && strings.Contains(strings.Join(args, " "), "--namespace=shop ") {
			return []byte(a), nil
		}
		return nil, fmt.Errorf("unexpected kubectl %v", args)
	}
}

func TestHPAFlag(t *testing.T) {
	fakeKubectl(t, map[string]string{
		"horizontalpodautoscalers.v2.autoscaling/web-hpa": testHPA,
		"Deployment.v1.apps/web":                          testDeploy,
	})
	p := filepath.Join(t.TempDir(), "h.csv")
	var b strings.Builder
	for i := range 120 {
		fmt.Fprintf(&b, "%d,%g\n", 1700000000+i*60, []float64{3.5, 7}[(i/30)%2])
	}
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	var fromHPA, fromFlags, override strings.Builder
	if err := run([]string{"--file", p, "--hpa", "shop/web-hpa"}, &fromHPA); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"--file", p, "--request", "0.5", "--target", "65", "--min", "2", "--max", "40"}, &fromFlags); err != nil {
		t.Fatal(err)
	}
	head, rest, _ := strings.Cut(fromHPA.String(), "\n")
	if want := "# hpa shop/web-hpa: request 0.5 cores, target 65%, 2-40 replicas"; head != want {
		t.Errorf("got %q, want %q", head, want)
	}
	if rest != fromFlags.String() {
		t.Errorf("--hpa and the same flags differ:\n%s\n%s", rest, fromFlags.String())
	}
	if err := run([]string{"--file", p, "--hpa", "shop/web-hpa", "--max", "9", "--request", "1"}, &override); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(override.String(), "request 1 cores, target 65%, 2-9 replicas") {
		t.Errorf("flags don't win: %s", override.String())
	}
}

func TestHPAQuery(t *testing.T) {
	fakeKubectl(t, map[string]string{
		"horizontalpodautoscalers.v2.autoscaling/web-hpa": testHPA,
		"Deployment.v1.apps/web":                          testDeploy,
	})
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.Query().Get("query")
		fmt.Fprint(w, `{"status":"success","data":{"result":[{"values":[[1700000000,"3"],[1700000060,"4"],[1700000120,"3"]]}]}}`)
	}))
	defer srv.Close()
	if err := run([]string{"--prometheus", srv.URL, "--hpa", "shop/web-hpa"}, &strings.Builder{}); err != nil {
		t.Fatal(err)
	}
	want := `sum(rate(container_cpu_usage_seconds_total{namespace="shop",pod=~"web-[a-z0-9]+-[a-z0-9]{5}",container!=""}[2m]))`
	if got != want {
		t.Errorf("query\n got %s\nwant %s", got, want)
	}
}

func TestHPAErrors(t *testing.T) {
	memOnly := `{"spec":{"scaleTargetRef":{"apiVersion":"apps/v1","kind":"Deployment","name":"web"},"maxReplicas":4,
		"metrics":[{"type":"Resource","resource":{"name":"memory","target":{"type":"Utilization","averageUtilization":65}}}]}}`
	noRequest := `{"spec":{"template":{"spec":{"containers":[{"name":"app","resources":{"requests":{"cpu":"1"}}},{"name":"sidecar","resources":{}}]}}}}`
	for name, c := range map[string]struct{ hpa, deploy, want string }{
		"no CPU metric":        {memOnly, testDeploy, "no CPU utilization target"},
		"missing CPU request":  {testHPA, noRequest, "container sidecar"},
		"target has no pods":   {testHPA, `{}`, "no pod template"},
		"unparseable quantity": {testHPA, `{"spec":{"template":{"spec":{"resources":{"requests":{"cpu":"x"}}}}}}`, `CPU quantity "x"`},
	} {
		t.Run(name, func(t *testing.T) {
			fakeKubectl(t, map[string]string{
				"horizontalpodautoscalers.v2.autoscaling/web-hpa": c.hpa,
				"Deployment.v1.apps/web":                          c.deploy,
			})
			err := run([]string{"--file", "unused.csv", "--hpa", "shop/web-hpa"}, &strings.Builder{})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want an error with %q", err, c.want)
			}
		})
	}
	if err := run([]string{"--file", "x", "--hpa", "web-hpa"}, &strings.Builder{}); err == nil {
		t.Error("--hpa without a namespace: want error")
	}
}

func TestPodLevelRequestWins(t *testing.T) {
	fakeKubectl(t, map[string]string{"Deployment.v1.apps/web": `{"spec":{"template":{"spec":{
		"resources":{"requests":{"cpu":"1500m"}},"containers":[{"name":"app","resources":{}}]}}}}`})
	var h hpa
	h.Spec.ScaleTargetRef.APIVersion, h.Spec.ScaleTargetRef.Kind, h.Spec.ScaleTargetRef.Name = "apps/v1", "Deployment", "web"
	if got, err := podRequest("shop", h); err != nil || math.Abs(got-1.5) > 1e-9 {
		t.Errorf("got %v, %v; want 1.5", got, err)
	}
}

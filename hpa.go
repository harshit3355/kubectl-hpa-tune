package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// kubectl runs kubectl with the user's own context and returns its output.
// Tests replace it.
var kubectl = func(args ...string) ([]byte, error) {
	var stderr bytes.Buffer
	cmd := exec.Command("kubectl", args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("kubectl %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

func getJSON(v any, ns, what string) error {
	out, err := kubectl("get", "-o", "json", "--namespace="+ns, "--", what)
	if err != nil {
		return err
	}
	return json.Unmarshal(out, v)
}

// hpa is the part of an autoscaling/v2 HorizontalPodAutoscaler the tuner needs.
type hpa struct {
	Spec struct {
		ScaleTargetRef struct{ APIVersion, Kind, Name string }
		MinReplicas    *int
		MaxReplicas    int
		Metrics        []struct {
			Resource struct {
				Name   string
				Target struct{ AverageUtilization *float64 }
			}
		}
	}
}

// getHPA reads one HPA and its CPU utilization target in percent of request.
func getHPA(ns, name string) (h hpa, target float64, err error) {
	if err = getJSON(&h, ns, "horizontalpodautoscalers.v2.autoscaling/"+name); err != nil {
		return h, 0, err
	}
	for _, m := range h.Spec.Metrics {
		if m.Resource.Name == "cpu" && m.Resource.Target.AverageUtilization != nil {
			return h, *m.Resource.Target.AverageUtilization, nil
		}
	}
	return h, 0, fmt.Errorf("hpa %s/%s has no CPU utilization target, the only metric this tool simulates", ns, name)
}

type resources struct {
	Requests struct{ CPU string }
}

type container struct {
	Name          string
	RestartPolicy string
	Resources     resources
}

// podRequest returns the CPU request per pod of the HPA's target, in cores,
// summed as the HPA controller does: the pod-level request if there is one,
// else every container and sidecar, each of which must have a request.
func podRequest(ns string, h hpa) (float64, error) {
	ref := h.Spec.ScaleTargetRef
	kind := ref.Kind
	if group, version, ok := strings.Cut(ref.APIVersion, "/"); ok {
		kind += "." + version + "." + group
	}
	var w struct {
		Spec struct {
			Template struct {
				Spec struct {
					Resources                  resources
					Containers, InitContainers []container
				}
			}
		}
	}
	if err := getJSON(&w, ns, kind+"/"+ref.Name); err != nil {
		return 0, err
	}
	pod := w.Spec.Template.Spec
	if pod.Resources.Requests.CPU != "" {
		m, err := millicores(pod.Resources.Requests.CPU)
		return m / 1000, err
	}
	all := pod.Containers
	for _, c := range pod.InitContainers {
		if c.RestartPolicy == "Always" {
			all = append(all, c)
		}
	}
	if len(all) == 0 {
		return 0, fmt.Errorf("%s %s/%s has no pod template; give --request", ref.Kind, ns, ref.Name)
	}
	sum := 0.0
	for _, c := range all {
		if c.Resources.Requests.CPU == "" {
			return 0, fmt.Errorf("container %s of %s %s/%s has no CPU request, so the HPA can't compute utilization either; set one or give --request", c.Name, ref.Kind, ns, ref.Name)
		}
		m, err := millicores(c.Resources.Requests.CPU)
		if err != nil {
			return 0, err
		}
		sum += m
	}
	return sum / 1000, nil
}

// millicores parses a CPU quantity as the API server prints it: "250m", "2", "1.5".
func millicores(q string) (float64, error) {
	scale := 1000.0
	n, milli := strings.CutSuffix(q, "m")
	if milli {
		scale = 1
	}
	v, err := strconv.ParseFloat(n, 64)
	if err != nil {
		return 0, fmt.Errorf("CPU quantity %q: %w", q, err)
	}
	return v * scale, nil
}

// demandQuery is the PromQL for the CPU the target's pods use, in cores.
// container!="" leaves out the pod-level series, which would count it twice.
func demandQuery(ns string, h hpa) (string, error) {
	ref := h.Spec.ScaleTargetRef
	suffix, ok := map[string]string{"Deployment": "-[a-z0-9]+-[a-z0-9]{5}", "StatefulSet": "-[0-9]+"}[ref.Kind]
	if !ok {
		return "", fmt.Errorf("don't know how pods of a %s are named; give --query", ref.Kind)
	}
	return fmt.Sprintf(`sum(rate(container_cpu_usage_seconds_total{namespace=%q,pod=~%q,container!=""}[2m]))`,
		ns, regexp.QuoteMeta(ref.Name)+suffix), nil
}

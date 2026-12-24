#!/usr/bin/env bash
# End-to-end test on a throwaway kind cluster with the real HPA controller.
# The same load (e2e/schedule.txt: bursts every 9 minutes, 28 minutes in all)
# hits one workload twice, one run after the other (CPU request = limit = 200m, 20 ms of CPU
# per request, HPA CPU target 70%, 1-15 replicas):
#   default-behavior: an HPA with no spec.behavior;
#   tuned-behavior:   an HPA with the spec.behavior kubectl-hpa-tune
#                     recommends for the same demand.
# The script counts scale events (changes of the HPA's desiredReplicas,
# sampled every 5 s), replica-minutes, timed-out requests and p95 latency,
# and prints what the simulator predicted for the same demand.
# Needs docker, kind, kubectl, jq and go. KEEP_CLUSTER=1 keeps the cluster.
set -euo pipefail
cd "$(dirname "$0")/.."

CLUSTER=${CLUSTER:-hpa-tune-e2e}
OUT=${OUT:-e2e-out}
MS=v0.7.2
WORK=0.02 # cores of CPU per request: demand = requests/s x WORK
REQ=0.2 TARGET=70 MIN=1 MAX=15 POD_START=15
NS_DEF=default-behavior NS_TUN=tuned-behavior
work=$(mktemp -d)
mkdir -p "$OUT" dist
: >"$OUT/log.txt"
log() { printf '[%s] %s\n' "$(date -u +%H:%M:%S)" "$*" | tee -a "$OUT/log.txt"; }
fail() { log "FAIL: $*"; exit 1; }
cleanup() {
    local rc=$?
    if ((rc != 0)) && kubectl cluster-info >/dev/null 2>&1; then
        log "diagnostics (exit $rc)"
        kubectl get pods -A -o wide | tee "$OUT/pods.txt" || true
        kubectl top pods -A || true
        for ns in $NS_DEF $NS_TUN; do
            kubectl -n "$ns" describe hpa server | tail -25 || true
            kubectl -n "$ns" logs deploy/loadgen --tail 20 || true
            kubectl -n "$ns" get events --field-selector type=Warning | tail -10 || true
        done
        kubectl -n kube-system logs deploy/metrics-server --tail 20 || true
    fi
    [[ ${KEEP_CLUSTER:-0} == 1 ]] || kind delete cluster --name "$CLUSTER" >/dev/null 2>&1 || true
    rm -rf "$work"
}
trap cleanup EXIT

# --- demand, recommendation, prediction (no cluster needed) -----------------
step=$(awk '{print $1; exit}' e2e/schedule.txt)
rates=$(tr -s ' \n' '\n\n' <e2e/schedule.txt | tail -n +2 | grep -c .)
total=$((step * rates))
tr -s ' \n' '\n\n' <e2e/schedule.txt | tail -n +2 | grep . |
    awk -v t=1700000000 -v s="$step" -v w=$WORK '{printf "%d,%.4f\n", t + (NR - 1) * s, $1 * w}' >"$OUT/demand.csv"
log "schedule: $rates steps of ${step}s, $total s in all"

log "building the CLI, the predictor and the workload app"
CGO_ENABLED=0 go build -trimpath -o dist/kubectl-hpa-tune .
CGO_ENABLED=0 go build -trimpath -o dist/predict ./e2e/predict
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/app-linux-amd64 ./e2e/app

dist/kubectl-hpa-tune --file "$OUT/demand.csv" --request $REQ --target $TARGET --min $MIN --max $MAX --pod-start $POD_START |
    tee "$OUT/recommendation.txt"
if grep -q '^recommended\*' "$OUT/recommendation.txt"; then fail "the tuner kept the default for this schedule"; fi
sed -n '/^behavior:/,/^$/p' "$OUT/recommendation.txt" | sed '/^$/d' >"$OUT/behavior.yaml"
[[ -s $OUT/behavior.yaml ]] || fail "no behavior block in the recommendation"
dist/predict --file "$OUT/demand.csv" --request $REQ --target $TARGET --max $MAX --pod-start $POD_START >"$OUT/predicted.txt"
log "simulator (name, scale events, replica-minutes): $(tr '\n' ';' <"$OUT/predicted.txt")"
sim_events() { awk -v n="$1" '$1 == n {print $2}' "$OUT/predicted.txt"; }
sim_rmin() { awk -v n="$1" '$1 == n {print $3}' "$OUT/predicted.txt"; }

# --- cluster ------------------------------------------------------------------
docker build -q --platform linux/amd64 -t e2e-app:e2e -f e2e/Dockerfile . >/dev/null
log "creating kind cluster $CLUSTER"
kind create cluster --name "$CLUSTER" --wait 180s
kind load docker-image --name "$CLUSTER" e2e-app:e2e
# Preload from the host, single-platform archives; retries, then Docker Hub for
# ECR Public's mirror of official images (ECR rate-limits CI runners).
pull() {
    local img=$1 alt i
    for i in 1 2 3; do
        docker pull -q --platform linux/amd64 "$img" >/dev/null 2>&1 && return 0
        sleep $((i * 10))
    done
    alt=${img#public.ecr.aws/docker/library/}
    [[ $alt != "$img" ]] && docker pull -q --platform linux/amd64 "docker.io/library/$alt" >/dev/null 2>&1 &&
        docker tag "docker.io/library/$alt" "$img"
}
MSURL=https://github.com/kubernetes-sigs/metrics-server/releases/download/$MS/components.yaml
for i in 1 2 3; do curl -fsSL "$MSURL" -o "$work/ms.yaml" && break || sleep 5; done
# kind's kubelets have self-signed certificates.
sed 's#^\( *\)- --kubelet-use-node-status-port#&\n\1- --kubelet-insecure-tls#' "$work/ms.yaml" >"$work/ms-kind.yaml"
grep -q -- '--kubelet-insecure-tls' "$work/ms-kind.yaml" || fail "could not add --kubelet-insecure-tls"
for img in $(grep -oE 'image: "?[^" ]+' "$work/ms-kind.yaml" | sed -E 's/image: "?//' | sort -u); do
    if pull "$img" && docker save --platform linux/amd64 -o "$work/image.tar" "$img" &&
        kind load image-archive --name "$CLUSTER" "$work/image.tar" >/dev/null 2>&1; then
        log "preloaded $img"
    else
        log "could not preload $img; the node will pull it"
    fi
done
log "installing metrics-server $MS"
kubectl apply -f "$work/ms-kind.yaml" >/dev/null
kubectl -n kube-system rollout status deploy/metrics-server --timeout 300s
deadline=$((SECONDS + 300))
until kubectl top pods -A >/dev/null 2>&1; do
    ((SECONDS < deadline)) || fail "kubectl top pods never worked"
    sleep 5
done
log "ok: kubectl top pods works"

hpa() { # hpa <namespace> [behavior file]
    cat <<YAML
apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata: {name: server, namespace: $1}
spec:
  scaleTargetRef: {apiVersion: apps/v1, kind: Deployment, name: server}
  minReplicas: $MIN
  maxReplicas: $MAX
  metrics:
    - type: Resource
      resource: {name: cpu, target: {type: Utilization, averageUtilization: $TARGET}}
YAML
    if [[ -n ${2:-} ]]; then sed 's/^/  /' "$2"; fi
}
metric() { kubectl get --raw "/api/v1/namespaces/$1/services/loadgen:8080/proxy/metrics" 2>/dev/null | awk -v m="$2" '$1 == m {print $2}'; }
echo "t,namespace,desired,current,pods" >"$OUT/samples.csv"

# run_one <namespace> [behavior file]: deploy, run the whole schedule, sample
# the HPA every 5 s, save the load generator's numbers, remove the namespace.
# The two runs go one after the other: the CPU requests of both would not fit
# on a CI runner's 2 CPUs next to kind's own pods.
run_one() {
    local ns=$1 beh=${2:-} deadline t0 now want got
    sed -e "s#__NS__#$ns#g" -e 's#__IMAGE__#e2e-app:e2e#' e2e/manifests/workload.yaml | kubectl apply -f - >/dev/null
    kubectl -n "$ns" create configmap schedule --from-file=schedule.txt=e2e/schedule.txt >/dev/null
    hpa "$ns" "$beh" | kubectl apply -f - >/dev/null
    kubectl -n "$ns" rollout status deploy/server --timeout 300s
    deadline=$((SECONDS + 300))
    until [[ $(kubectl -n "$ns" get hpa server -o jsonpath='{.status.conditions[?(@.type=="ScalingActive")].status}') == True ]]; do
        ((SECONDS < deadline)) || fail "$ns: the HPA never became active"
        sleep 5
    done
    # --hpa reads the same settings from the live objects as the flags above.
    dist/kubectl-hpa-tune --file "$OUT/demand.csv" --hpa "$ns/server" --pod-start $POD_START |
        grep -v "^# hpa $ns/server:" | diff - "$OUT/recommendation.txt" || fail "$ns: --hpa differs from the flags"
    log "ok: --hpa $ns/server gives the same recommendation as the flags"
    kubectl -n "$ns" scale deploy/loadgen --replicas=1 >/dev/null
    kubectl -n "$ns" rollout status deploy/loadgen --timeout 120s >/dev/null
    log "$ns: load started, $total s"
    t0=$(date +%s)
    while :; do
        now=$(($(date +%s) - t0))
        paste -d, \
            <(kubectl -n "$ns" get hpa server -o jsonpath='{.status.desiredReplicas},{.status.currentReplicas}{"\n"}') \
            <(kubectl -n "$ns" get deploy server -o jsonpath='{.status.replicas}{"\n"}') |
            awk -F, -v t=$now -v n="$ns" '{print t "," n "," $1 "," $2 "," $3}' >>"$OUT/samples.csv"
        if ((now >= total)) && [[ $(metric "$ns" loadgen_finished) == 1 ]]; then break; fi
        ((now < total + 300)) || fail "$ns: the load generator did not finish"
        sleep 5
    done
    log "$ns: load finished after $now s"
    kubectl get --raw "/api/v1/namespaces/$ns/services/loadgen:8080/proxy/metrics" >"$OUT/$ns-loadgen-metrics.txt"
    kubectl -n "$ns" logs deploy/loadgen >"$OUT/$ns-loadgen.log" || true
    kubectl -n "$ns" get hpa server -o yaml >"$OUT/$ns-hpa.yaml"
    kubectl -n "$ns" get events --field-selector reason=SuccessfulRescale -o jsonpath='{range .items[*]}{.count}{"\n"}{end}' |
        awk '{s += ($1 == "" ? 1 : $1)} END {print s + 0}' >"$OUT/$ns-rescales.txt"
    if [[ -n $beh ]]; then
        # The behavior in the cluster must be the one the CLI printed.
        want=$(hpa x "$beh" | kubectl create --dry-run=client -o json -f - | jq -S .spec.behavior)
        got=$(kubectl -n "$ns" get hpa server -o json | jq -S .spec.behavior)
        [[ $want == "$got" ]] || fail "$ns: the HPA's spec.behavior differs from the recommendation"
    else
        [[ $(kubectl -n "$ns" get hpa server -o json | jq -c .spec.behavior) == null ]] || fail "$ns: the HPA has a behavior"
    fi
    kubectl delete ns "$ns" --wait=true >/dev/null
}
run_one $NS_DEF
run_one $NS_TUN "$OUT/behavior.yaml"

# --- measurements ---------------------------------------------------------------
# events <ns>: changes of desiredReplicas within the schedule.
events() { awk -F, -v n="$1" -v T=$total '$2 == n && $1 <= T {d = $3 + 0; if (seen && d != last) c++; last = d; seen = 1} END {print c + 0}' "$OUT/samples.csv"; }
# rmin <ns>: replica-minutes within the schedule (existing pods, sampled).
rmin() { awk -F, -v n="$1" -v T=$total '$2 == n && $1 <= T {if (seen) s += prev * ($1 - pt); prev = $5 + 0; pt = $1; seen = 1} END {printf "%.1f", s / 60}' "$OUT/samples.csv"; }
mt() { awk -v m="$2" '$1 == m {print $2}' "$OUT/$1-loadgen-metrics.txt"; }
ms() { awk -v s="${1:-0}" 'BEGIN {printf "%.0f", s * 1000}'; }
{
    echo "# e2e: real HPA on kind, default behavior vs the behavior kubectl-hpa-tune recommends"
    echo
    echo "Same load on both, one run after the other ($total s: bursts of 24 requests/s over a 3 requests/s base, 20 ms CPU per request, pod CPU request = limit = 200m, HPA target ${TARGET}%, 1-$MAX replicas). Scale events are changes of the HPA's desiredReplicas sampled every 5 s; the simulator ran on the same demand."
    echo
    echo "| behavior | real scale events | simulated scale events | SuccessfulRescale events | replica-minutes (real) | replica-minutes (simulated) | requests sent | timed out | failed | p95 latency (ms) |"
    echo "|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|"
} >"$OUT/summary.md"
for row in "default:$NS_DEF" "tuned:$NS_TUN"; do
    name=${row%%:*} ns=${row#*:}
    ev=$(events "$ns")
    eval "${name}_events=$ev"
    echo "| $name | $ev | $(sim_events "$name") | $(cat "$OUT/$ns-rescales.txt") | $(rmin "$ns") | $(sim_rmin "$name") | $(mt "$ns" loadgen_sent_total) | $(mt "$ns" loadgen_timed_out_total) | $(mt "$ns" loadgen_failed_total) | $(ms "$(mt "$ns" loadgen_p95_seconds)") |" >>"$OUT/summary.md"
done
{
    echo
    echo "Recommended behavior:"
    echo
    echo '```yaml'
    cat "$OUT/behavior.yaml"
    echo '```'
} >>"$OUT/summary.md"
cat "$OUT/summary.md"

# --- assertions (everything else is only reported) -------------------------------
((default_events >= 1)) || fail "the default HPA never scaled"
((tuned_events >= 1)) || fail "the tuned HPA never scaled"
((tuned_events < default_events)) || fail "tuned scaled $tuned_events times, default $default_events: not fewer"
log "PASS: tuned $tuned_events scale events, default $default_events"

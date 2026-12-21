#!/usr/bin/env bash
# Scales the services on Apple `container` (see scale.sh) by the pending messages of the
# NATS consumer each one reads from. Runs until stopped. Logs and the replica count of
# every service go to Alloy via OTLP (Loki: {service_name="autoscaler"},
# Prometheus: autoscaler_replicas). When stopped, scales all services to 0 replicas and
# stops their load balancers.
#
# Usage: autoscaler/autoscale.sh
set -euo pipefail

cd "$(dirname "$0")"

check_interval_seconds=30
# Replicas are only removed once they have not been needed for this long, so short gaps
# between feed polls don't stop VMs that take a minute to load their model.
scale_down_delay_seconds=20

# service             stream/consumer          max-replicas  pending-messages-per-replica
services="\
defuddle              article-urls/default     2             10
news-feeder           article-urls/default     4             10
keyword-matcher       news/default             4             20
news-indexer          news/indexer             3             10
like-model-server     news/like-model-matcher  3             10
like-model-matcher    news/like-model-matcher  3             10"

machine_ip="$(container machine inspect news-analysis | jq -r '.[0].ipAddress')"
nats_monitoring="http://$machine_ip:8222"
otlp_endpoint="http://$machine_ip:4318"
otlp_resource='{"attributes":[{"key":"service.name","value":{"stringValue":"autoscaler"}}]}'
started_at="$(date +%s)"

send_otlp() {
    # Telemetry must never stop the autoscaler, e.g. while Alloy restarts.
    curl --silent --fail --max-time 5 --output /dev/null \
        --header "Content-Type: application/json" \
        --data @- \
        "$otlp_endpoint/v1/$1" ||
        true
}

log() {
    local severity=$1
    local message=$2
    echo "$(date -u +%FT%TZ) $severity $message"
    jq --null-input --compact-output \
        --argjson resource "$otlp_resource" \
        --arg time "$(date +%s)000000000" \
        --arg severity "$severity" \
        --arg message "$message" \
        '{resourceLogs: [{
            resource: $resource,
            scopeLogs: [{logRecords: [{
                timeUnixNano: $time,
                severityText: $severity,
                body: {stringValue: $message},
            }]}],
        }]}' |
        send_otlp logs
}

record_replicas() {
    jq --null-input --compact-output \
        --argjson resource "$otlp_resource" \
        --arg time "$(date +%s)000000000" \
        --arg service "$1" \
        --arg replicas "$2" \
        '{resourceMetrics: [{
            resource: $resource,
            scopeMetrics: [{metrics: [{
                name: "autoscaler.replicas",
                unit: "{replica}",
                gauge: {dataPoints: [{
                    timeUnixNano: $time,
                    asInt: $replicas,
                    attributes: [{key: "service", value: {stringValue: $service}}],
                }]},
            }]}],
        }]}' |
        send_otlp metrics
}

pending_messages() {
    local stream=${1%/*}
    local consumer=${1#*/}
    jq --arg stream "$stream" --arg consumer "$consumer" \
        '[
            .account_details[].stream_detail[]
            | select(.name == $stream)
            | .consumer_detail[]?
            | select(.name == $consumer)
            | .num_pending + .num_ack_pending
        ] | add // 0' \
        <<<"$consumers"
}

running_replicas() {
    container list --quiet --label "service=$1" | grep --count . || true
}

needed_replicas() {
    local pending=$1
    local max=$2
    local per_replica=$3
    local needed=$(((pending + per_replica - 1) / per_replica))
    echo $((needed < max ? needed : max))
}

autoscale() {
    local service=$1
    local consumer=$2
    local pending replicas needed now
    pending="$(pending_messages "$consumer")"
    replicas="$(running_replicas "$service")"
    needed="$(needed_replicas "$pending" "$3" "$4")"
    now="$(date +%s)"

    local last_needed_at="last_needed_at_${service//-/_}"
    if ((needed >= replicas)); then
        printf -v "$last_needed_at" '%s' "$now"
    fi
    if ((needed < replicas && now - ${!last_needed_at:-$started_at} < scale_down_delay_seconds)); then
        needed=$replicas
    fi

    if ((needed != replicas)); then
        log INFO "Scaling $service from $replicas to $needed replicas ($pending pending on $consumer)"
        ./scale.sh "$service" "$needed" || log ERROR "Scaling $service to $needed replicas failed"
    fi
    record_replicas "$service" "$needed"
}

pull_images() {
    while read -r service _; do
        ./scale.sh "$service" pull >/dev/null ||
            log ERROR "Pulling the image of $service failed, keeping the local one"
    done <<<"$services"
    log INFO "Image pull finished"
}

check_all() {
    if ! consumers="$(curl --silent --fail --max-time 5 "$nats_monitoring/jsz?consumers=true")"; then
        log ERROR "Cannot read consumers from $nats_monitoring"
        return
    fi
    while read -r service consumer max per_replica; do
        autoscale "$service" "$consumer" "$max" "$per_replica"
    done <<<"$services"
}

shut_down() {
    log INFO "Autoscaler stopping, scaling all services to 0 replicas"
    while read -r service _; do
        ./scale.sh "$service" 0 || log ERROR "Scaling $service to 0 replicas failed"
        record_replicas "$service" 0
    done <<<"$services"
    for loadbalancer in $(container list --quiet | grep -- '-loadbalancer$'); do
        container stop "$loadbalancer" >/dev/null || log ERROR "Stopping $loadbalancer failed"
    done
    log INFO "Autoscaler stopped"
    exit
}

trap shut_down INT TERM

log INFO "Autoscaler started"
# In the background, so a large download doesn't hold up scaling. New replicas start
# from the pulled image; running ones keep theirs until replaced.
pull_images &
while true; do
    check_all
    sleep "$check_interval_seconds"
done

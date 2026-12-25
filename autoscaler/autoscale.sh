#!/usr/bin/env bash
# Scales the services on Apple `container` (see scale.sh) by the pending messages of the
# NATS consumer each one reads from; feed-feeder reads none and always runs. Runs until
# stopped. Logs, including each check's stats per service, and the running replicas go to
# Alloy via OTLP (Loki: {service_name="autoscaler"}, Prometheus: autoscaler_replicas), as
# does the output of services which cannot export logs themselves. When stopped, scales
# all services to 0 replicas and stops their load balancers.
#
# Usage: autoscaler/autoscale.sh
set -euo pipefail

cd "$(dirname "$0")"

check_interval_seconds=90
# Replicas are only removed once they have not been needed for this long, so short gaps
# between feed polls don't stop VMs that take a minute to load their model.
scale_down_delay_seconds=40

# service             stream/consumer          max-replicas  pending-messages-per-replica
services="\
feed-feeder           -                        1             1
article-feeder        feed-urls/default        4             20
defuddle              article-urls/default     2             10
news-feeder           article-urls/default     4             10
keyword-matcher       news/default             4             20
news-indexer          news/indexer             3             10
like-model-server     news/like-model-matcher  2             10
like-model-matcher    news/like-model-matcher  2             10
match-enhancer        matches/match-enhancer   1             10
raindrop-integration  enhanced-matches/default 1             10"

# Their images only log to stdout.
stdout_only_services="defuddle like-model-server"

machine_ip="$(container machine inspect news-analysis | jq -r '.[0].ipAddress')"
nats_monitoring="http://$machine_ip:8222"
otlp_endpoint="http://$machine_ip:4318"
otlp_resource='{"attributes":[{"key":"service.name","value":{"stringValue":"autoscaler"}}]}'
started_at="$(date +%s)"

send_otlp() {
    # Telemetry must never stop the autoscaler, e.g. while Alloy restarts.
    curl --silent --show-error --fail --max-time 5 --output /dev/null \
        --header "Content-Type: application/json" \
        --data @- \
        "$otlp_endpoint/v1/$1" ||
        true
}

send_log() {
    jq --null-input --compact-output \
        --arg service "$1" \
        --arg container "$2" \
        --arg severity "$3" \
        --arg message "$4" \
        --arg time "$(date +%s)000000000" \
        '{resourceLogs: [{
            resource: {attributes: [{key: "service.name", value: {stringValue: $service}}]},
            scopeLogs: [{logRecords: [{
                timeUnixNano: $time,
                severityText: $severity,
                body: {stringValue: $message},
                attributes: [{key: "container", value: {stringValue: $container}}],
            }]}],
        }]}' |
        send_otlp logs
}

log() {
    local severity=$1
    local message=$2
    echo "$(date -u +%FT%TZ) $severity $message"
    send_log autoscaler autoscaler "$severity" "$message"
}

forward_lines() {
    local service=$1
    local name=$2
    local line
    while IFS= read -r line; do
        send_log "$service" "$name" "" "$line"
    done
}

# `container logs --follow` does not end with its container, so scale.sh kills the
# follower of every replica it starts or stops.
follow_logs() {
    local service=$1
    local name
    for name in $(container list --quiet --label "service=$service"); do
        if pgrep -f "container logs --follow $name\$" >/dev/null; then
            continue
        fi
        container logs --follow "$name" 2>&1 | forward_lines "$service" "$name" &
    done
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

# A service creates its consumer when it first starts, and only receives messages published
# from then on. So a missing consumer counts as one pending message, to start a replica.
pending_messages() {
    # "-" means no queue: the service always needs a replica.
    if [[ $1 == "-" ]]; then
        echo 1
        return
    fi
    local stream=${1%/*}
    local consumer=${1#*/}
    jq --arg stream "$stream" --arg consumer "$consumer" \
        '[
            .account_details[]?.stream_detail[]?
            | select(.name == $stream)
            | .consumer_detail[]?
            | select(.name == $consumer)
            | .num_pending + .num_ack_pending
        ] | add // 1' \
        <<<"$consumers"
}

running_replicas() {
    local label=$1
    container list --quiet --label "$label" | grep --count . || true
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
    replicas="$(running_replicas "service=$service")"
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

    replicas="$(running_replicas "service=$service")"
    record_replicas "$service" "$replicas"
    # Without a consumer there is no queue, so the placeholder count of 1 is not reported.
    if [[ $consumer == "-" ]]; then
        pending="-"
    fi
    stats_rows+="$service $replicas $3 $pending"$'\n'
}

pull_images() {
    while read -r service _; do
    	log INFO "Pulling $service"
        if ! ./scale.sh "$service" pull >/dev/null; then
            log ERROR "Pulling the image of $service failed, not starting"
            exit 1
        fi
    done <<<"$services"
    log INFO "Image pull finished"
}

check_all() {
    if ! consumers="$(curl --silent --fail --max-time 5 "$nats_monitoring/jsz?consumers=true")"; then
        log ERROR "Cannot read consumers from $nats_monitoring"
        return
    fi
    stats_rows="SERVICE REPLICAS MAX PENDING"$'\n'
    while read -r service consumer max per_replica; do
        autoscale "$service" "$consumer" "$max" "$per_replica"
    done <<<"$services"
    log INFO "Stats"$'\n'"$(column -t <<<"$stats_rows")"
    for service in $stdout_only_services; do
        follow_logs "$service"
    done
}

shut_down() {
    log INFO "Autoscaler stopping, scaling all services to 0 replicas"
    while read -r service _; do
        ./scale.sh "$service" 0 || log ERROR "Scaling $service to 0 replicas failed"
        record_replicas "$service" "$(running_replicas "service=$service")"
    done <<<"$services"
    for loadbalancer in $(container list --quiet | grep -- '-loadbalancer$'); do
        container stop "$loadbalancer" >/dev/null || log ERROR "Stopping $loadbalancer failed"
    done
    log INFO "Autoscaler stopped"
    exit
}

trap shut_down INT TERM
# The terminal is gone after HUP. Stop writing to it first: bash would otherwise carry a
# failed `echo` over into the output of the next `$(...)`.
trap 'exec >/dev/null 2>&1; shut_down' HUP

log INFO "Autoscaler started"
# New replicas start from the pulled image; running ones keep theirs until replaced.
pull_images
while true; do
    check_all
    sleep "$check_interval_seconds"
done

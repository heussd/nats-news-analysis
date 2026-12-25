#!/usr/bin/env bash
# Scales pipeline services on Apple `container` (one VM per replica), next to the core
# stack in the `news-analysis` container machine. Stopping a replica stops its VM,
# which returns its memory to macOS.
#
# Usage: autoscaler/scale.sh <service> <replicas>
#        autoscaler/scale.sh <service> pull     (updates the service's image)
#   service: keyword-matcher | news-indexer | like-model-server | like-model-matcher
#            | defuddle | news-feeder | article-feeder | match-enhancer | feed-feeder
#            | raindrop-integration
#
# HTTP backends (like-model-server, defuddle) sit behind an nginx load balancer named
# <backend>-loadbalancer, which their clients (like-model-matcher, news-feeder) call.
# Containers get a new IP on every start and cannot resolve each other by name, so a
# load balancer's upstreams are re-rendered whenever its backend is scaled, and clients
# are given the load balancer's IP when they start. It is stopped once its clients are
# scaled to 0.
set -euo pipefail

service="${1:?usage: $0 <service> <replicas|pull>}"
replicas="${2:?usage: $0 <service> <replicas|pull>}"

cd "$(dirname "$0")/.."
source .env # KEYWORDS_FILE, NATS_CONSUMER_BATCH_SIZE, OLLAMA_HOST, RAINDROP_*, URLS_FILE
# Exported, so `--env` can pass it on without showing it in the process list.
export RAINDROP_ACCESS_TOKEN

image_prefix="ghcr.io/heussd/nats-news-analysis"
machine_ip="$(container machine inspect news-analysis | jq -r '.[0].ipAddress')"
nats_url="$machine_ip:4222"
otlp_endpoint="http://$machine_ip:4318"

ip_of() {
    container list --format json |
        jq -r --arg name "$1" '.[] | select(.id == $name) | .status.networks[0].ipv4Address' |
        cut -d/ -f1
}

image_of() {
    case "$1" in
    keyword-matcher | news-indexer | like-model-matcher | news-feeder | article-feeder | match-enhancer | feed-feeder | raindrop-integration) echo "$image_prefix/$1:latest" ;;
    like-model-server) echo "ghcr.io/heussd/like-model-server:latest" ;;
    defuddle) echo "ghcr.io/heussd/defuddle-server:latest" ;;
    esac
}

backend_port() {
    case "$1" in
    like-model-server) echo 8000 ;;
    defuddle) echo 3000 ;;
    esac
}

# The backend whose load balancer the service calls.
backend_of() {
    case "$1" in
    like-model-matcher) echo like-model-server ;;
    news-feeder) echo defuddle ;;
    esac
}

run_keyword_matcher() {
    container run "$@" \
        --memory 200M \
        --env "NATS_URL=$nats_url" \
        --env "OTEL_EXPORTER_OTLP_ENDPOINT=$otlp_endpoint" \
        --volume "$KEYWORDS_FILE:/keywords/keywords.md:ro" \
        --env "KEYWORDS_FILE=/keywords/keywords.md" \
        --env "NATS_SUBSCRIBE_SUBJECT=news.*" \
        --env "NATS_CONSUMER=default" \
        "$(image_of keyword-matcher)"
}

run_news_indexer() {
    container run "$@" \
        --memory 200M \
        --env "NATS_URL=$nats_url" \
        --env "NATS_CONSUMER_BATCH_SIZE=${NATS_CONSUMER_BATCH_SIZE:-5}" \
        --env "OTEL_EXPORTER_OTLP_ENDPOINT=$otlp_endpoint" \
        --env "QDRANT_SERVER=http://$machine_ip:6334" \
        --env "OLLAMA_HOST=$OLLAMA_HOST" \
        "$(image_of news-indexer)"
}

run_like_model_server() {
    container run "$@" \
        --memory 5G \
        "$(image_of like-model-server)"
}

run_like_model_matcher() {
    start_loadbalancer like-model-server
    container run "$@" \
        --memory 200M \
        --env "NATS_URL=$nats_url" \
        --env "OTEL_EXPORTER_OTLP_ENDPOINT=$otlp_endpoint" \
        --env "NATS_SUBSCRIBE_SUBJECT=news.*" \
        --env "LIKE_MODEL_SERVER=http://$(ip_of like-model-server-loadbalancer)" \
        "$(image_of like-model-matcher)"
}

run_match_enhancer() {
    container run "$@" \
        --memory 200M \
        --env "NATS_URL=$nats_url" \
        --env "OTEL_EXPORTER_OTLP_ENDPOINT=$otlp_endpoint" \
        --env "OLLAMA_HOST=$OLLAMA_HOST" \
        --env "OLLAMA_MODELS=${OLLAMA_MODELS:-}" \
        "$(image_of match-enhancer)"
}

run_defuddle() {
    container run "$@" \
        --memory 1G \
        --env "ALLOW_PRIVATE_NETWORKS=false" \
        "$(image_of defuddle)"
}

run_article_feeder() {
    container run "$@" \
        --memory 200M \
        --env "NATS_URL=$nats_url" \
        --env "OTEL_EXPORTER_OTLP_ENDPOINT=$otlp_endpoint" \
        "$(image_of article-feeder)"
}

run_feed_feeder() {
    container run "$@" \
        --memory 200M \
        --env "NATS_URL=$nats_url" \
        --env "OTEL_EXPORTER_OTLP_ENDPOINT=$otlp_endpoint" \
        --volume "$URLS_FILE:/feeds/urls.txt:ro" \
        --env "URLS_FILE=/feeds/urls.txt" \
        "$(image_of feed-feeder)"
}

run_raindrop_integration() {
    container run "$@" \
        --memory 200M \
        --env "NATS_URL=$nats_url" \
        --env "OTEL_EXPORTER_OTLP_ENDPOINT=$otlp_endpoint" \
        --env "RAINDROP_COLLECTION=$RAINDROP_COLLECTION" \
        --env RAINDROP_ACCESS_TOKEN \
        "$(image_of raindrop-integration)"
}

run_news_feeder() {
    start_loadbalancer defuddle
    container run "$@" \
        --memory 200M \
        --env "NATS_URL=$nats_url" \
        --env "OTEL_EXPORTER_OTLP_ENDPOINT=$otlp_endpoint" \
        --env "DEFUDDLE_SERVER=http://$(ip_of defuddle-loadbalancer)" \
        "$(image_of news-feeder)"
}

render_loadbalancer_config() {
    local backend=$1
    local port
    port="$(backend_port "$backend")"
    local servers=""
    for name in $(container list --quiet --label "service=$backend"); do
        servers+="    server $(ip_of "$name"):$port;"$'\n'
    done

    mkdir -p "$PWD/_storage/$backend-loadbalancer"
    cat >"$PWD/_storage/$backend-loadbalancer/default.conf" <<EOF
upstream $backend {
    # nginx refuses an empty upstream; without replicas, requests get a 502.
    server 127.0.0.1:$port down;
$servers}

server {
    listen 80;
    location / {
        proxy_pass http://$backend;
    }
}
EOF
}

start_loadbalancer() {
    local backend=$1
    if [[ -n "$(ip_of "$backend-loadbalancer")" ]]; then
        return
    fi
    render_loadbalancer_config "$backend"
    container run \
        --detach \
        --rm \
        --progress none \
        --name "$backend-loadbalancer" \
        --memory 200M \
        --volume "$PWD/_storage/$backend-loadbalancer:/etc/nginx/conf.d:ro" \
        docker.io/library/nginx:latest \
        >/dev/null
}

stop_loadbalancer() {
    local backend=$1
    if [[ -z "$(ip_of "$backend-loadbalancer")" ]]; then
        return
    fi
    container stop "$backend-loadbalancer" >/dev/null
}

reload_loadbalancer() {
    local backend=$1
    render_loadbalancer_config "$backend"
    if [[ -z "$(ip_of "$backend-loadbalancer")" ]]; then
        return
    fi
    container exec "$backend-loadbalancer" nginx -s reload
}

run_replica="run_${service//-/_}"
if ! declare -F "$run_replica" >/dev/null; then
    echo "unknown service: $service" >&2
    exit 2
fi

if [[ "$replicas" == "pull" ]]; then
    # One download at a time: with parallel downloads, the 3.8 GB like-model-server
    # image fails with HTTP2 StreamClosed errors.
    container image pull --max-concurrent-downloads 1 "$(image_of "$service")"
    exit
fi

running="$(container list --quiet --label "service=$service")"

# Ends the log follower which autoscale.sh runs for some services.
stop_log_follower() {
    pkill -f "container logs --follow $1\$" || true
}

for ((index = 1; index <= replicas; index++)); do
    name="$service-$index"
    if ! grep --quiet --line-regexp "$name" <<<"$running"; then
        stop_log_follower "$name"
        "$run_replica" \
            --detach \
            --rm \
            --progress none \
            --name "$name" \
            --label "service=$service" \
            >/dev/null
    fi
done

for name in $running; do
    if ((${name##*-} > replicas)); then
        container stop "$name" >/dev/null
        stop_log_follower "$name"
    fi
done

if [[ -n "$(backend_port "$service")" ]]; then
    reload_loadbalancer "$service"
fi

# Only without clients: they keep the IP their load balancer had when they started.
backend="$(backend_of "$service")"
if [[ -n "$backend" ]] && ((replicas == 0)); then
    stop_loadbalancer "$backend"
fi

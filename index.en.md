---
Title: Personal News Analysis
summary: Automatically find relevant news from the Web.
---

Systematically retrieves online news articles, enriches them, scans them for keywords and sends hits to [raindrop.io](https://raindrop.io/). All analysis components are loosely-coupled with [NATS.io](https://nats.io/) queues, which also allows scaling single-core-CPU-intensive components easily.

![](architecture.drawio.svg)

[Open In Draw.io](https://app.diagrams.net/?url=https://raw.githubusercontent.com/heussd/nats-news-analysis/main/architecture.drawio.svg)

The system has the following NATS queues:

1. `feed-urls` - URLs of RSS feeds.
1. `article-urls` - URLs of individual articles of RSS feeds.
1. `news` - News texts and their metadata.
1. `matches` - Positive matching articles: URL, matched keywords and news.
1. `enhanced-matches` - Matches with an AI-generated summary.
1. `bookmarks` - A match with all metadata, including a raindrop ID.

The outcomes of this system are:

1. A Raindrop.io collection with articles matching to keywords or the like model.
1. A Qdrant search index prepared for hybrid search on news.
1. An Web-UI for reading bookmarks.
2. An Web-UI for searching.
1. A Grafana dashboard with metrics.

## Involved services

All services are orchestrated and scaled with `compose.yml`. The `autoscaler` service ([autoscaler/autoscale.sh](autoscaler/autoscale.sh)) scales article-feeder, news-feeder + defuddle, keyword-matcher, like-model-matcher + like-model-server, news-indexer, match-enhancer and raindrop-integration every 30s between 0 and 4 instances, one instance per 10 to 20 messages in the backlog of their NATS consumer. match-enhancer and raindrop-integration run with at most 1 instance. feed-feeder always runs 1 instance. The nginx load balancers of defuddle and like-model-server only run while news-feeder or like-model-matcher do. Stopping the autoscaler stops all of these.

### Custom services

| Service                                                                                                       | Language | Description                                                                              |
| ------------------------------------------------------------------------------------------------------------- | -------- | ---------------------------------------------------------------------------------------- |
| [feed-feeder](https://ghcr.io/heussd/nats-news-analysis/feed-feeder)                                           | Golang   | Feeds rss feed urls from a text file.                                                      |
| [article-feeder](https://ghcr.io/heussd/nats-news-analysis/article-feeder)                                     | Golang   | Feeds news article URLs from RSS feeds.                                                    |
| [news-feeder](https://ghcr.io/heussd/nats-news-analysis/news-feeder)                                           | Golang   | Retrieves news and feeds article content plus metadata.                                    |
| [keyword-matcher](https://ghcr.io/heussd/nats-news-analysis/keyword-matcher)                                   | Golang   | Matches against keywords list.                                                             |
| [message-browser](https://ghcr.io/heussd/nats-news-analysis/message-browser)                                   | Golang   | "Timm’s Daily Digest" on port 8002: the `bookmarks` queue, latest first, grouped by day, with endless scrolling and read marks kept in the browser. Space and Shift+Space jump between bookmarks, Return opens one. Bookmarks analysed by several models can be switched between them. Links to `news-search` and, per bookmark, to related news (`NEWS_SEARCH_URL`). Read-only and stateless. |
| [match-enhancer](https://ghcr.io/heussd/nats-news-analysis/match-enhancer)                                     | Golang   | Summarises matched news with local Ollama models (`OLLAMA_MODELS`, one analysis per model) and publishes them to `enhanced-matches`. |
| [news-indexer](https://ghcr.io/heussd/nats-news-analysis/news-indexer)                                         | Golang   | Indexes news and their metadata in Qdrant, in batches of `NATS_CONSUMER_BATCH_SIZE` (default 5). Only the first 8,000 characters or so are embedded. |
| [raindrop-integration](https://ghcr.io/heussd/nats-news-analysis/raindrop-integration)                         | Golang   | Publishes matches on [raindrop.io](https://raindrop.io/).                                  |
| [defuddle-server](https://ghcr.io/heussd/defuddle-server)                                                      | Node     | Retrieves full text of web pages.                                                          |
| [news-search](https://ghcr.io/heussd/nats-news-analysis/news-search) | Golang | Web page and REST API on port 8001 for the hybrid search on the Qdrant index, or for news similar to an indexed article (`like=<article URL>`), both optionally narrowed to one site (`u=<host>`, on the page `site:<host>`), with endless scrolling. Read-only and stateless. |

### Third party services

- [docker.io/nats](https://hub.docker.com/_/nats) - Event queue, key-value store and deduplication.
- [NGINX](https://www.nginx.com/) - Simple load balancer / reverse proxy.
- [Prometheus NATS Exporter](https://github.com/nats-io/prometheus-nats-exporter) - Make NATS metrics available to Prometheus.
- [Prometheus](https://prometheus.io/) - Metrics & monitoring.
- [Grafana Loki](https://grafana.com/oss/loki/) - Log aggregation.
- [Grafana](https://grafana.com/grafana/) - Dashboard for metrics and stats.


## Message queue for scaling

Instead of blocking the application with a single core keyword matching operation, or even trying to build a complex multi-threading keyword matching, we are using the `scale` option of docker compose to run multiple single-core keyword matching components in parallel, wired together with the message queue. This allows us to keep individual components super straight-forward and easy to maintain.

### Keyword matching containers, scaled up

![](docs/containers.png)

### One core per keyword matching

![](docs/cpu-cores.png)

## Observability

A typical Prometheus-Loki-Grafana stack is used to monitor application metrics and statistics.

![](docs/dashboard.png)

NATS server stats are made available to Prometheus via [Prometheus NATS Exporter](https://github.com/nats-io/prometheus-nats-exporter).

The Go services log with `log/slog` and, like their traces, push their logs to Alloy via OpenTelemetry (OTLP), which forwards them to Loki.

A Grafana dashboard ships with the source of the repository.

## Comparing Python with Golang

As one of the core components responsible for the main analysis task, keyword-matcher has been ported from Python to Golang, for fun and research purposes. Both implementations of keyword-matcher can play alongside or even to compete with each other:

    NAME                                                 CPU %     MEM USAGE / LIMIT
    loki                                                 1.33%     74.55MiB / 7.667GiB
    nats-news-analysis_fullfeedrss_1                     0.00%     76.68MiB / 7.667GiB
    nats-news-analysis_fullfeedrss_2                     0.01%     70.62MiB / 7.667GiB
    nats-news-analysis_grafana_1                         0.17%     35.95MiB / 7.667GiB
    nats-news-analysis_keyword-matcher-go_1              0.00%     8.051MiB / 7.667GiB
    nats-news-analysis_keyword-matcher-go_2              0.00%     8.422MiB / 7.667GiB
    nats-news-analysis_keyword-matcher-go_3              0.00%     8.781MiB / 7.667GiB
    nats-news-analysis_keyword-matcher-go_4              0.00%     8.059MiB / 7.667GiB
    nats-news-analysis_keyword-matcher-python_1          0.00%     22.64MiB / 7.667GiB
    nats-news-analysis_keyword-matcher-python_2          0.00%     23.21MiB / 7.667GiB
    nats-news-analysis_keyword-matcher-python_3          0.00%     24.23MiB / 7.667GiB
    nats-news-analysis_keyword-matcher-python_4          0.00%     23.8MiB / 7.667GiB
    nats-news-analysis_loadbalancer_1                    0.00%     2.316MiB / 7.667GiB
    nats-news-analysis_nats-server_1                     1.34%     92.97MiB / 7.667GiB
    nats-news-analysis_natsexporter_1                    0.03%     7.41MiB / 7.667GiB
    nats-news-analysis_pocket-integration_1              0.00%     18.41MiB / 7.667GiB
    nats-news-analysis_prometheus_1                      0.00%     37.22MiB / 7.667GiB
    nats-news-analysis_rss-article-url-feeder-go-1st_1   0.05%     15.32MiB / 7.667GiB
    nats-news-analysis_rss-article-url-feeder-go-2nd_1   11.46%    12.95MiB / 7.667GiB

Here are some interesting stats from Docker and Loki, collected during regular operation:

| Metric             | Python  | Golang  | Comparison                      |
| ------------------ | ------- | ------- | ------------------------------- |
| Docker image size  | 424MB   | 6.09MB  | Go impl. is ~70x smaller        |
| Memory consumption | 23,8MiB | 8,33MiB | Go impl. needs ~3x less memory  |
| LoC                | 447     | 485     | Python impl. has ~8% less lines |

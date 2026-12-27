---
Title: Persönliche Nachrichtenanalyse
summary: Findet automatisch relevante Nachrichten aus dem Web.
---

Fragt systematisch Online-Nachrichtenartikel ab, sucht nach Schlagworten und Vorlieben, lässt Treffer von lokalen KI-Modellen analysieren und sendet sie zu [raindrop.io](https://raindrop.io/). Alle Komponenten sind lose mit [NATS.io](https://nats.io/) queues gekoppelt, was es auch erlaubt, Single-Core-CPU-intensive Komponenten einfach zu skalieren.

![](architecture.drawio.svg)

[In Draw.io öffnen](https://app.diagrams.net/?url=https://raw.githubusercontent.com/heussd/nats-news-analysis/main/architecture.drawio.svg)

Das System hat die folgenden NATS-Queues:

1. `feed-urls` - URLs von RSS-Feeds.
1. `article-urls` - URLs einzelner Artikel aus RSS-Feeds.
1. `news` - Nachrichtentexte und ihre Metadaten.
1. `matches` - Positiv gematchte Artikel: URL, gefundene Schlagworte und Nachricht.
1. `enhanced-matches` - Treffer mit KI-Analyse.
1. `bookmarks` - In Raindrop.io gespeicherte Treffer.

Die Ergebnisse dieses Systems sind:

1. Eine Raindrop.io-Collection mit Artikeln, die auf Schlagworte oder Vorlieben passen.
1. Eine Webseite zum Lesen der Nachrichten und Bookmarks.
1. Ein Qdrant-Index, vorbereitet für hybride Suche auf Nachrichten.
1. Eine Webseite und REST-API, um den Suchindex zu durchsuchen.
1. Grafana-Dashboards mit Metriken, Logs und Traces.

## Beteiligte Services

Die Services sind in `compose.yml` beschrieben. Der Autoscaler ([autoscaler/autoscale.sh](autoscaler/autoscale.sh)) startet sie auf Apple `container`: Alle 30s skaliert er jeden Service nach der Zahl der wartenden Nachrichten seines NATS-Consumers, zwischen 0 und einem Maximum. Der feed-feeder läuft immer mit genau einer Instanz. Die nginx-Load-Balancer von defuddle und like-model-server laufen nur, solange news-feeder bzw. like-model-matcher laufen. Beim Beenden stoppt der Autoscaler alle diese Services.

| Service                             | Maximum | Wartende Nachrichten pro Instanz |
| ----------------------------------- | ------- | -------------------------------- |
| article-feeder, keyword-matcher     | 4       | 20                               |
| news-feeder                         | 4       | 10                               |
| news-indexer                        | 3       | 10                               |
| like-model-matcher, like-model-server | 3     | 10                               |
| defuddle                            | 2       | 10                               |
| match-enhancer                      | 1       | 10                               |
| raindrop-integration                | 1       | 10                               |

### Eigene Services

| Service | Sprache | Beschreibung |
| ------------------------------------------------------------------------------------- | ------- | ------------------------------------------------------------------------------------------------ |
| [feed-feeder](https://ghcr.io/heussd/nats-news-analysis/feed-feeder) | Golang | Liest RSS-Feed-URLs aus einer Textdatei ein. |
| [article-feeder](https://ghcr.io/heussd/nats-news-analysis/article-feeder) | Golang | Liefert Artikel-URLs aus RSS-Feeds. |
| [news-feeder](https://ghcr.io/heussd/nats-news-analysis/news-feeder) | Golang | Ruft Nachrichten ab und liefert Artikelinhalt samt Metadaten. |
| [keyword-matcher](https://ghcr.io/heussd/nats-news-analysis/keyword-matcher)           | Golang  | Gleicht gegen eine Schlagwortliste ab.                                                           |
| [like-model-matcher](https://ghcr.io/heussd/nats-news-analysis/like-model-matcher)     | Golang  | Findet mit dem like-model-server Nachrichten, die den Vorlieben entsprechen.                     |
| [like-model-server](https://ghcr.io/heussd/like-model-server)                          | Python  | Bewertet Nachrichten mit einem trainierten Modell.                                               |
| [match-enhancer](https://ghcr.io/heussd/nats-news-analysis/match-enhancer)             | Golang  | Analysiert Treffer mit lokalen Ollama-Modellen (`OLLAMA_MODELS`, eine Analyse je Modell) und veröffentlicht sie in `enhanced-matches`. |
| [news-indexer](https://ghcr.io/heussd/nats-news-analysis/news-indexer)                 | Golang  | Indexiert Nachrichten und ihre Metadaten in Qdrant, in Stapeln von `NATS_CONSUMER_BATCH_SIZE` (Standard 5). Eingebettet werden nur etwa die ersten 8.000 Zeichen. |
| [raindrop-integration](https://ghcr.io/heussd/nats-news-analysis/raindrop-integration) | Golang  | Veröffentlicht Treffer auf [raindrop.io](https://raindrop.io/).                                  |
| [message-browser](https://ghcr.io/heussd/nats-news-analysis/message-browser)           | Golang  | „Timm’s Daily Digest“ auf Port 8002: die Queue `bookmarks`, neueste zuerst, nach Tagen gruppiert, mit endlosem Scrollen und Gelesen-Markierungen im Browser. Leertaste und Umschalt+Leertaste springen zwischen Bookmarks, die Eingabetaste öffnet eines. Bei Bookmarks mit mehreren Analysen kann zwischen den Modellen gewechselt werden. Verlinkt auf `news-search` und je Bookmark auf verwandte News (`NEWS_SEARCH_URL`). Nur lesend und zustandslos. |
| [defuddle-server](https://ghcr.io/heussd/defuddle-server)                              | Node    | Extrahiert den Volltext von Webseiten.                                                           |
| [news-search](https://ghcr.io/heussd/nats-news-analysis/news-search) | Golang | Webseite und REST-API auf Port 8001 für die hybride Suche im Qdrant-Index oder nach News, die einem indexierten Artikel ähneln (`like=<Artikel-URL>`), beides optional auf eine Website eingeschränkt (`u=<Host>`, auf der Seite `site:<Host>`), mit endlosem Scrollen. Nur lesend und zustandslos. |

### Fremd-Services

- [docker.io/nats](https://hub.docker.com/_/nats) - Event-Queue, Key-Value-Store und Deduplizierung.
- [Qdrant](https://qdrant.tech/) - Vektordatenbank für die hybride Suche.
- [Ollama](https://ollama.com/) - Führt die KI-Modelle lokal aus.
- [NGINX](https://www.nginx.com/) - Einfacher Load Balancer / Reverse Proxy.
- [Prometheus NATS Exporter](https://github.com/nats-io/prometheus-nats-exporter) - Macht NATS-Metriken für Prometheus verfügbar.
- [Prometheus](https://prometheus.io/) - Metriken & Monitoring.
- [Grafana Alloy](https://grafana.com/oss/alloy-opentelemetry-collector/) - Sammelt Logs, Metriken und Traces.
- [Grafana Loki](https://grafana.com/oss/loki/) - Log-Aggregation.
- [Grafana Tempo](https://grafana.com/oss/tempo/) - Traces.
- [Grafana](https://grafana.com/grafana/) - Dashboard für Metriken und Statistiken.

## Message Queue zum Skalieren

Statt die Anwendung mit einer Single-Core-Schlagwortsuche zu blockieren oder ein komplexes Multi-Threading zu bauen, lassen wir mehrere Single-Core-Komponenten parallel laufen, verbunden über die Message Queue. So bleiben die einzelnen Komponenten sehr einfach und leicht wartbar.

### Hochskalierte keyword-matcher-Container

![](docs/containers.png)

### Ein Core pro Schlagwortsuche

![](docs/cpu-cores.png)

## Observability

Ein typischer Prometheus-Loki-Grafana-Stack überwacht Anwendungsmetriken und Statistiken.

![](docs/dashboard.png)

NATS-Server-Statistiken werden über den [Prometheus NATS Exporter](https://github.com/nats-io/prometheus-nats-exporter) für Prometheus verfügbar gemacht.

Die Go-Services (mit `log/slog`) schicken ihre Logs wie ihre Traces per OpenTelemetry (OTLP) an Alloy, das sie an Loki und Tempo weiterleitet. Die Ausgaben von defuddle und like-model-server leitet der Autoscaler weiter. Ziel ist `OTEL_EXPORTER_OTLP_ENDPOINT`.

Die Grafana-Dashboards sind im Repository enthalten.

## Python im Vergleich zu Golang

Als eine der Kernkomponenten für die eigentliche Analyse wurde der keyword-matcher aus Spaß und zu Forschungszwecken von Python nach Golang portiert. Beide Implementierungen können nebeneinander laufen oder gegeneinander antreten:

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

Einige interessante Zahlen aus Docker und Loki, erhoben im regulären Betrieb:

| Metrik             | Python  | Golang  | Vergleich                          |
| ------------------ | ------- | ------- | ---------------------------------- |
| Docker-Image-Größe | 424MB   | 6.09MB  | Go-Impl. ist ~70x kleiner          |
| Speicherverbrauch  | 23,8MiB | 8,33MiB | Go-Impl. braucht ~3x weniger RAM   |
| LoC                | 447     | 485     | Python-Impl. hat ~8% weniger Zeilen |

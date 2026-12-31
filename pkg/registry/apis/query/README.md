# Query service

This query service aims to replace the existing /api/ds/query, while preserving the same parsing and expression handling as `/api/ds/query`

### Rule query requests

The querier increments `grafana_ds_querier_rule_requests_total` once per prepared request with `FromAlert: true`, before choosing a response format.
A streaming fallback counts once. Retries that reach the querier count as separate requests.

| Label | Meaning |
| --- | --- |
| `rule_type` | `alerting` or `recording` from `X-Rule-Type`, or `unknown` if missing or unrecognized |
| `datasource_count` | Distinct resolved datasource UIDs, bucketed as `0`, `1`, `2`, or `3+` |
| `query_count` | Datasource queries including hidden inputs, bucketed as `0` through `4` or `5+` |
| `expression_count` | Explicit Grafana expression nodes including repeated operations, bucketed as `0` through `4` or `5+` |
| `query_type` | `instant`, `range`, `mixed` for different modes or both Prometheus flags, or `other` for unknown or absent modes |
| `datasource_type` | `prometheus`, `loki`, `other` for all other plugins, `mixed` for multiple categories, or `none` for no datasource queries |

For example, the following query shows the percentage of recording requests with one instant Prometheus input and no explicit expressions.
It includes joins executed in PromQL. The percentage describes the request shape regardless of whether the response streamed.

```promql
100 * sum(rate(grafana_ds_querier_rule_requests_total{rule_type="recording",datasource_type="prometheus",datasource_count="1",query_type="instant",query_count="1",expression_count="0"}[5m]))
  / sum(rate(grafana_ds_querier_rule_requests_total{rule_type="recording"}[5m]))
```

For requests with at least one expression or more than one datasource query, the querier samples one in 10,000 on average.
The `Rule query shape` info log includes exact counts, elapsed dispatch time in milliseconds, and lists of datasource types, query modes, expression commands and reducers in request order.
The lists cover the first 20 nodes and `truncated=true` indicates additional nodes. Unknown operations and reducers appear as `unknown`.
Use the counter for traffic shares because log retention and sampling can vary.

### Current /api/ds/query workflow

```mermaid
sequenceDiagram
    autonumber
    actor User as User or Process
    participant api as /api/ds/query
    participant db as Storage<br/>(SQL)
    participant ds as Datasource<br/>Plugin
    participant expr as Expression<br/>Engine

    User->>api: POST Query
    loop Each query
        api->>api: Parse query
        api->>db: Get ds config<br>and secrets
        db->>api: 
    end
    alt No expressions
      alt Single datasource
          api->>ds: QueryData
      else Multiple datasources
        loop Each datasource (concurrently)
          api->>ds: QueryData
        end
        api->>api: Wait for results
      end
    else Expressions exist
        api->>expr: Calculate expressions graph
        loop Each node (eg, refID)
          alt Is query
              expr->>ds: QueryData
          else Is expression
            expr->>expr: Process
          end
        end
    end
    api->>User: return results
```



### /apis/datasource.grafana.app (in single tenant grafana)

```mermaid
sequenceDiagram
    autonumber
    actor User as User or Process
    participant api as /apis/datasource.grafana.app
    participant db as Storage<br/>(CloudConfig)
    participant ds as Datasource<br/>Plugin
    participant expr as Expression<br/>Engine

    User->>api: POST Query
    loop Each query
        api->>api: Parse query
        api->>db: Get ds config<br>and secrets
        db->>api: 
    end
    alt Expressions exist
        api->>expr: Calculate expressions graph
        loop Each node (eg, refID)
          alt Is query
              expr->>ds: QueryData
          else Is expression
            expr->>expr: Process
          end
        end
    else No expressions
      alt Single datasource
          api->>ds: QueryData
      else Multiple datasources
        loop Each datasource (concurrently)
          api->>ds: QueryData
        end
        api->>api: Wait for results
      end
    end
    api->>User: return results
```

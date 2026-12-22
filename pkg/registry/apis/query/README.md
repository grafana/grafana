# Query service

This query service aims to replace the existing /api/ds/query, while preserving the same parsing and expression handling as `/api/ds/query`

### Rule query requests

The querier increments `grafana_ds_querier_rule_requests_total` once per prepared request with `FromAlert: true`, before choosing a response format.
A streaming fallback counts once. Retries that reach the querier count as separate requests.

| Label | Meaning |
| --- | --- |
| `rule_type` | `alerting` or `recording` from `X-Rule-Type`, or `unknown` if missing or unrecognized |
| `inputs` | Datasource queries, including hidden inputs, grouped as `none`, `single_prometheus_instant`, `single_prometheus_other`, `single_other`, or `multiple` |
| `expression` | `none` for no explicit server-side expressions, the command name for one distinct command type, `unknown` for unrecognized nodes, or `mixed` for several types |

For example, the following query shows the percentage of recording requests with one instant Prometheus input and no explicit expressions.
It includes joins executed in PromQL. The percentage describes the request shape regardless of whether the response streamed.

```promql
100 * sum(rate(grafana_ds_querier_rule_requests_total{rule_type="recording",inputs="single_prometheus_instant",expression="none"}[5m]))
  / sum(rate(grafana_ds_querier_rule_requests_total{rule_type="recording"}[5m]))
```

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

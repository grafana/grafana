# Tempo with span pruning

Starts a Tempo with span pruning turned on and a generator that sends a new test trace every 1-3 seconds. Use it to try span pruning in the trace view: the **Pruned** badge in the header and the **Show N spans** drawer.

```
make devenv sources=tempo_span_pruning
```

The provisioned `gdev-tempo` data source already points at `localhost:3200`, so there is nothing to configure. Start Grafana as usual and wait about 30 seconds for traces to be stored.

This block and the `tempo` block both use ports 3200 and 4317, so use one or the other.

## Traces to look at

In **Explore**, select `gdev-tempo`, open the **TraceQL** tab, run a query, and open a trace from the results.

| Query | Trace | What you should see |
|---|---|---|
| `{ rootName = "checkout" }` | Stored raw, and pruned by Tempo when read. 20 `fetch-article` spans and 12 `charge-item` spans each collapse into one summary span. | **Pruned** badge. Select a summary span to see **Show N spans**, which opens a drawer with the original spans. |
| `{ rootName = "checkout-prepruned" }` | Already pruned before it reached Tempo, so the original spans were never stored. | **Pruned on write** badge, and no **Show N spans** button. This needs the Tempo data source to report the prune status (grafana-tempo-datasource#327). Without it you see the generic **Pruned** badge and the button. |

## How it works

- `tempo.yaml` sets `query_frontend.trace_by_id.span_pruning_enabled_by_default: true`. A request can override it with `span_pruning=false`, which is what the drawer does to fetch the original spans.
- `k6-span-pruning.js` generates the two trace shapes above.
- Span pruning needs Tempo 3.1 or later.

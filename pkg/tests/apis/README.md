# K8s integration tests

These integration tests exercise Grafana's Kubernetes API services.

Shared test clients disable client-side throttling. Server-side rate limits still apply.

When Zanzana reconciliation is enabled, the test server harness uses a 100 ms interval unless a shorter interval is configured. Set `GF_ZANZANA_RECONCILER_INTERVAL` to override the interval.

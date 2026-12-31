# Bounded alert evidence for incident triage agents

This standalone Go reference converts Grafana's default JSON webhook into a versioned evidence envelope, suitable as input to an external triage service. It is not a new Grafana endpoint or a change to alert delivery.

- Rejects inputs larger than 1 MiB, more than 100 alerts, missing/duplicate fingerprints, invalid status and explicitly truncated alert groups.
- Retains alert-level firing/resolved state and only alertname/severity label values (maximum 256 bytes each). Omits annotations, arbitrary labels, values and URLs. Empty or rejected evidence is never returned as a successful partial result.
- Does not call a model, authorize remediation, or write alerting state.

Run the focused standard-library tests: `go test ./contribute/examples/agent-alert-evidence` (or run with GO111MODULE=off in this directory for an isolated test).

A webhook receiver must authenticate Grafana, enforce tenant isolation, apply additional label/value redaction for its environment, and rate-limit requests. Even retained label values and fingerprints may be sensitive or attacker-controlled; treat them as untrusted data, never instructions. Do not use the envelope for automatic remediation. The adapter expects the default payload shape; custom templates need a separate contract. It intentionally rejects truncated batches rather than implying completeness. No support for live endpoints or custom templates is claimed.

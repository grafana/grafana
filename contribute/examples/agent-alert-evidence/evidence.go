// Package evidence converts Grafana alert webhooks to a bounded, read-only
// input for an external incident triage agent. It does not call an LLM.
package evidence

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"unicode/utf8"
)

const MaxWebhookBytes = 1 << 20
const MaxAlerts = 100
const MaxValueBytes = 256

type webhook struct {
	TruncatedAlerts int `json:"truncatedAlerts"`
	Alerts []struct {
		Fingerprint string `json:"fingerprint"`
		Status string `json:"status"`
		Labels map[string]string `json:"labels"`
	} `json:"alerts"`
}

type Alert struct {
	Fingerprint string `json:"fingerprint"`
	Status string `json:"status"`
	Labels map[string]string `json:"labels"`
}

type Envelope struct {
	Version int `json:"version"`
	Alerts []Alert `json:"alerts"`
}

// Build rejects incomplete evidence, never emits annotations, URLs, values or
// arbitrary labels, and preserves each alert's status rather than group status.
// Callers must authenticate the webhook and apply tenant-specific label policy.
func Build(r io.Reader) (Envelope, error) {
	var empty Envelope
	raw, err := io.ReadAll(io.LimitReader(r, MaxWebhookBytes+1))
	if err != nil { return empty, err }
	if len(raw) > MaxWebhookBytes { return empty, errors.New("webhook exceeds size limit") }
	if !utf8.Valid(raw) { return empty, errors.New("invalid UTF-8 webhook") }
	var w webhook
	if err := json.Unmarshal(raw, &w); err != nil { return empty, err }
	if w.TruncatedAlerts != 0 { return empty, errors.New("webhook contains truncated alerts") }
	if len(w.Alerts) == 0 || len(w.Alerts) > MaxAlerts {
		return empty, errors.New("invalid alert count")
	}
	out := Envelope{Version: 1, Alerts: make([]Alert, 0, len(w.Alerts))}
	seen := make(map[string]bool)
	for _, a := range w.Alerts {
		if a.Fingerprint == "" || len(a.Fingerprint) > 128 || seen[a.Fingerprint] {
			return empty, errors.New("missing, oversized or duplicate fingerprint")
		}
		if a.Status != "firing" && a.Status != "resolved" {
			return empty, fmt.Errorf("invalid alert status")
		}
		seen[a.Fingerprint] = true
		labels := make(map[string]string)
		for _, k := range []string{"alertname", "severity"} {
			if v, ok := a.Labels[k]; ok {
				if len(v) > MaxValueBytes { return empty, fmt.Errorf("oversized label %s", k) }
				labels[k] = v
			}
		}
		out.Alerts = append(out.Alerts, Alert{Fingerprint: a.Fingerprint, Status: a.Status, Labels: labels})
	}
	return out, nil
}

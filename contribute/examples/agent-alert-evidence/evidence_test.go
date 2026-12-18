package evidence

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBuild(t *testing.T) {
	input := `{"status":"firing","alerts":[{"fingerprint":"a","status":"resolved","labels":{"alertname":"CPU","severity":"critical","secret":"private"},"annotations":{"message":"sensitive"},"generatorURL":"http://internal"},{"fingerprint":"b","status":"firing"}]}`
	got, err := Build(strings.NewReader(input))
	if err != nil { t.Fatal(err) }
	if got.Version != 1 || len(got.Alerts) != 2 || got.Alerts[0].Status != "resolved" || got.Alerts[0].Labels["alertname"] != "CPU" || got.Alerts[0].Labels["severity"] != "critical" {
		t.Fatalf("unexpected envelope: %+v", got)
	}
	raw, err := json.Marshal(got)
	if err != nil { t.Fatal(err) }
	for _, forbidden := range []string{"secret", "private", "sensitive", "http://internal"} {
		if strings.Contains(string(raw), forbidden) { t.Fatalf("leaked %q", forbidden) }
	}
}

func TestRejectInvalid(t *testing.T) {
	for _, input := range []string{
		`{}`, `{"alerts":[]}`, `{"truncatedAlerts":1,"alerts":[{"fingerprint":"a","status":"firing"}]}`,
		`{"alerts":[{"fingerprint":"a","status":"unknown"}]}`,
		`{"alerts":[{"fingerprint":"a","status":"firing"},{"fingerprint":"a","status":"firing"}]}`,
		`{"alerts":[{"status":"firing"}]}`,
		`{"alerts":[{"fingerprint":"a","status":"firing","labels":{"alertname":"`+strings.Repeat("x",MaxValueBytes+1)+`"}}]}`,
		strings.Repeat(" ", MaxWebhookBytes+1),
		`{"alerts":[{"fingerprint":"a","status":"firing"}]} {}`,
	} {
		got, err := Build(strings.NewReader(input))
		if err == nil || got.Version != 0 || len(got.Alerts) != 0 { t.Fatalf("accepted invalid input of length %d",len(input)) }
	}
}

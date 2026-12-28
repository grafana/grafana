package api

import (
	"testing"

	"github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
)

func BenchmarkContactPointJSON(b *testing.B) {
	for _, tc := range []struct {
		kind     string
		settings string
	}{
		{"email", `{"addresses":"a@example.com;b@example.com","subject":"Alert","message":"{{ .CommonAnnotations.summary }}","singleEmail":true}`},
		{"pushover", `{"userKey":"user","apiToken":"token","priority":"2","okPriority":0,"retry":"30","expire":"3600","message":"Alert"}`},
		{"webhook", `{"url":"https://example.com","maxAlerts":"100","httpMethod":"POST","authorization_scheme":"Bearer","authorization_credentials":"token"}`},
		{"jira", `{"api_url":"https://example.com","project":"TEST","issue_type":"Bug","fields":{"labels":["alert"],"priority":{"name":"High"},"customfield":42}}`},
		{"slack", `{"recipient":"#alerts","token":"token","title":"Alert","text":"{{ .CommonAnnotations.summary }}"}`},
	} {
		b.Run(tc.kind, func(b *testing.B) {
			export := definitions.ContactPointExport{Name: "benchmark", Receivers: []definitions.ReceiverExport{{Type: tc.kind, Settings: definitions.RawMessage(tc.settings)}}}
			cp, err := ContactPointFromContactPointExport(export)
			if err != nil {
				b.Fatal(err)
			}
			if _, err := ContactPointToContactPointExport(cp); err != nil {
				b.Fatal(err)
			}
			b.Run("decode", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := ContactPointFromContactPointExport(export); err != nil {
						b.Fatal(err)
					}
				}
			})
			b.Run("encode", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := ContactPointToContactPointExport(cp); err != nil {
						b.Fatal(err)
					}
				}
			})
		})
	}
}

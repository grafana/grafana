package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
)

func TestContactPointJSONNumbers(t *testing.T) {
	for _, field := range []struct {
		kind, name string
		strict     bool
		get        func(definitions.ContactPoint) *int64
	}{
		{"pushover", "priority", true, func(cp definitions.ContactPoint) *int64 { return cp.Pushover[0].AlertingPriority }},
		{"pushover", "okPriority", true, func(cp definitions.ContactPoint) *int64 { return cp.Pushover[0].OKPriority }},
		{"pushover", "retry", false, func(cp definitions.ContactPoint) *int64 { return cp.Pushover[0].Retry }},
		{"pushover", "expire", false, func(cp definitions.ContactPoint) *int64 { return cp.Pushover[0].Expire }},
		{"webhook", "maxAlerts", false, func(cp definitions.ContactPoint) *int64 { return cp.Webhook[0].MaxAlerts }},
		{"oncall", "maxAlerts", false, func(cp definitions.ContactPoint) *int64 { return cp.OnCall[0].MaxAlerts }},
		{"mqtt", "qos", false, func(cp definitions.ContactPoint) *int64 { return cp.Mqtt[0].QoS }},
	} {
		for _, tc := range []struct {
			value                  string
			want                   *int64
			invalid, invalidString bool
		}{
			{`0`, new(int64(0)), false, false},
			{`-1`, new(int64(-1)), false, false},
			{`9007199254740993`, new(int64(9007199254740993)), false, false},
			{`9223372036854775807`, new(int64(9223372036854775807)), false, false},
			{`-9223372036854775808`, new(int64(-9223372036854775808)), false, false},
			{`"+2"`, new(int64(2)), false, false},
			{`"01"`, new(int64(1)), false, false},
			{`"9223372036854775807"`, new(int64(9223372036854775807)), false, false},
			{`null`, nil, false, false},
			{`""`, nil, false, false},
			{`"null"`, nil, false, false},
			{`"invalid"`, nil, false, true},
			{`"9223372036854775808"`, nil, false, true},
			{`"1.5"`, nil, false, true},
			{`"\u0032"`, nil, false, true},
			{`"\"2\""`, nil, true, false},
			{`9223372036854775808`, nil, true, false},
			{`-9223372036854775809`, nil, true, false},
			{`1.0`, nil, true, false},
			{`1e2`, nil, true, false},
			{`true`, nil, true, false},
			{`[]`, nil, true, false},
			{`{}`, nil, true, false},
		} {
			for _, duplicate := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s=%s/duplicate=%v", field.kind, field.name, tc.value, duplicate), func(t *testing.T) {
					prefix := ""
					if duplicate {
						prefix = fmt.Sprintf(`%q:7,`, field.name)
					}
					cp, err := ContactPointFromContactPointExport(definitions.ContactPointExport{
						Receivers: []definitions.ReceiverExport{{Type: field.kind, Settings: definitions.RawMessage(fmt.Sprintf(`{%s%q:%s}`, prefix, field.name, tc.value))}},
					})
					if tc.invalid || (tc.invalidString && field.strict) {
						require.Error(t, err)
						return
					}
					require.NoError(t, err)
					want := tc.want
					if duplicate && want == nil {
						want = new(int64(7))
					}
					assert.Equal(t, want, field.get(cp))
				})
			}
		}
	}
}

func TestContactPointJSONFieldMatching(t *testing.T) {
	cp, err := ContactPointFromContactPointExport(definitions.ContactPointExport{
		Receivers: []definitions.ReceiverExport{
			{Type: "EMAIL", DisableResolveMessage: true, Settings: definitions.RawMessage(`{"ADDRESSES":"a@example.com;b@example.com","a_ddresses":42,"MESSAGE":"\uD800 <>&","m-essage":42}`)},
			{Type: "webhook", Settings: definitions.RawMessage(`{"MAXALERTS":"12","max_alerts":false,"url":"https://example.com"}`)},
			{Type: "jira", Settings: definitions.RawMessage(`{"FIELDS":{"n":1,"n":2,"label":"한글😀"},"f_ields":false}`)},
		},
	})
	require.NoError(t, err)
	require.Len(t, cp.Email, 1)
	assert.Equal(t, []string{"a@example.com", "b@example.com"}, cp.Email[0].Addresses)
	assert.Equal(t, new(true), cp.Email[0].DisableResolveMessage)
	assert.Equal(t, new("\uFFFD <>&"), cp.Email[0].Message)
	assert.Equal(t, new(int64(12)), cp.Webhook[0].MaxAlerts)
	assert.Equal(t, new(`{"label":"한글😀","n":2}`), cp.Jira[0].Fields)

	export, err := ContactPointToContactPointExport(cp)
	require.NoError(t, err)
	assert.True(t, export.Integrations[0].DisableResolveMessage)
	assert.Contains(t, string(export.Integrations[0].Settings), `\u003c\u003e\u0026`)
	assert.NotContains(t, string(export.Integrations[0].Settings), "disableResolveMessage")

	// The legacy conversions must not change the public models' regular JSON encoding.
	data, err := json.Marshal(cp.Email[0])
	require.NoError(t, err)
	assert.Contains(t, string(data), `"addresses":["a@example.com","b@example.com"]`)
}

func TestContactPointJSONJiraFields(t *testing.T) {
	for _, tc := range []struct {
		fields  *string
		want    string
		wantErr bool
	}{
		{nil, `{}`, false},
		{new(""), `{}`, false},
		{new(`null`), `{"fields":null}`, false},
		{new(`{"b":2,"a":1}`), `{"fields":{"a":1,"b":2}}`, false},
		{new(`{"n":9007199254740993}`), `{"fields":{"n":9007199254740992}}`, false},
		{new(`[]`), `{"fields":[]}`, false},
		{new(`{`), "", true},
		{new(`{} {}`), "", true},
	} {
		name := "nil"
		if tc.fields != nil {
			name = *tc.fields
		}
		t.Run(name, func(t *testing.T) {
			export, err := ContactPointToContactPointExport(definitions.ContactPoint{Jira: []definitions.JiraIntegration{{Fields: tc.fields}}})
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Len(t, export.Integrations, 1)
			assert.JSONEq(t, tc.want, string(export.Integrations[0].Settings))
		})
	}
}

func TestContactPointJSONMalformedSettings(t *testing.T) {
	for _, kind := range []string{"email", "pushover", "webhook", "oncall", "mqtt", "jira", "slack"} {
		t.Run(kind, func(t *testing.T) {
			input := `{"unknown":{"nested":[1,"\uD800"]}}`
			for end := 0; end < len(input); end++ {
				_, err := ContactPointFromContactPointExport(definitions.ContactPointExport{Receivers: []definitions.ReceiverExport{{Type: kind, Settings: definitions.RawMessage(input[:end])}}})
				require.Error(t, err, "accepted truncated settings at byte %d", end)
			}
			for _, input := range []string{input + ` {}`, input + ` garbage`, `{"unknown":"\x"}`} {
				_, err := ContactPointFromContactPointExport(definitions.ContactPointExport{Receivers: []definitions.ReceiverExport{{Type: kind, Settings: definitions.RawMessage(input)}}})
				require.Error(t, err)
			}
		})
	}
}

func TestContactPointJSONAccumulatesErrors(t *testing.T) {
	cp, err := ContactPointFromContactPointExport(definitions.ContactPointExport{
		Name: "test",
		Receivers: []definitions.ReceiverExport{
			{UID: "bad-email", Type: "email", Settings: definitions.RawMessage(`{"addresses":[]}`)},
			{UID: "valid", Type: "email", Settings: definitions.RawMessage(`{"addresses":"a@example.com"}`)},
			{UID: "bad-number", Type: "pushover", Settings: definitions.RawMessage(`{"priority":"invalid"}`)},
		},
	})
	require.ErrorContains(t, err, "bad-email")
	require.ErrorContains(t, err, "bad-number")
	require.Len(t, cp.Email, 1)
	assert.Equal(t, []string{"a@example.com"}, cp.Email[0].Addresses)
	assert.Empty(t, cp.Pushover)
}

func TestContactPointJSONFailedAppend(t *testing.T) {
	cp := definitions.ContactPoint{Email: make([]definitions.EmailIntegration, 1, 4)}
	cp.Email[0].Addresses = []string{"original@example.com"}
	err := parseIntegration(&cp, "email", true, json.RawMessage(`{"subject":"discard me","addresses":[]}`))
	require.Error(t, err)
	require.Len(t, cp.Email, 1)
	assert.Equal(t, []string{"original@example.com"}, cp.Email[0].Addresses)
	assert.Equal(t, make([]definitions.EmailIntegration, 3), cp.Email[:cap(cp.Email)][1:])

	err = parseIntegration(&cp, "email", false, json.RawMessage(`{"addresses":"next@example.com"}`))
	require.NoError(t, err)
	require.Len(t, cp.Email, 2)
	assert.Equal(t, definitions.EmailIntegration{Addresses: []string{"next@example.com"}}, cp.Email[1])
}

func TestContactPointJSONConcurrent(t *testing.T) {
	for i := range 8 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			for range 10 {
				cp, err := ContactPointFromContactPointExport(definitions.ContactPointExport{Receivers: []definitions.ReceiverExport{
					{Type: "email", Settings: definitions.RawMessage(`{"addresses":"a@example.com,b@example.com"}`)},
					{Type: "webhook", Settings: definitions.RawMessage(`{"maxAlerts":"12"}`)},
				}})
				require.NoError(t, err)
				export, err := ContactPointToContactPointExport(cp)
				require.NoError(t, err)
				assert.Contains(t, string(export.Integrations[0].Settings), strings.Join(cp.Email[0].Addresses, ";"))
				assert.Equal(t, new(int64(12)), cp.Webhook[0].MaxAlerts)
			}
		})
	}
}

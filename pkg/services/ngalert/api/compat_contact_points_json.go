package api

import (
	"bytes"
	jsonv1 "encoding/json"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strconv"
	"strings"

	"github.com/grafana/alerting/receivers"

	"github.com/grafana/grafana/pkg/services/ngalert/api/tooling/definitions"
)

// Keep legacy field matching (including significant delimiters), nulls, escaping,
// and Unicode replacement when converting existing stored settings.
// V2 error handling avoids validating the settings twice before decoding them.
var contactPointJSONOptions = json.JoinOptions(jsonv1.DefaultOptionsV1(), jsonv1.ReportErrorsWithLegacySemantics(false))

func marshalContactPointSettings(integration any) ([]byte, error) {
	switch i := integration.(type) {
	case *definitions.EmailIntegration:
		integration = struct {
			*definitions.EmailIntegration
			Addresses string `json:"addresses"`
		}{i, strings.Join(i.Addresses, ";")}
	case *definitions.JiraIntegration:
		// A pointer keeps explicit JSON null distinct from an omitted fields value.
		var fields *any
		if i.Fields != nil && *i.Fields != "" {
			fields = new(any)
			if err := json.Unmarshal([]byte(*i.Fields), fields, contactPointJSONOptions); err != nil {
				return nil, fmt.Errorf("invalid JSON in Jira fields: %w", err)
			}
		}
		integration = struct {
			*definitions.JiraIntegration
			Fields *any `json:"fields,omitempty"`
		}{i, fields}
	}
	return json.Marshal(integration, contactPointJSONOptions)
}

func unmarshalContactPointSettings(data []byte, integration any) error {
	// Shadow only the fields whose stored representation differs from the API model.
	switch i := integration.(type) {
	case *definitions.EmailIntegration:
		integration = &struct {
			*definitions.EmailIntegration
			Addresses contactPointAddresses `json:"addresses"`
		}{i, contactPointAddresses{&i.Addresses}}
	case *definitions.PushoverIntegration:
		integration = &struct {
			*definitions.PushoverIntegration
			Priority   contactPointNumber `json:"priority"`
			OKPriority contactPointNumber `json:"okPriority"`
			Retry      contactPointNumber `json:"retry"`
			Expire     contactPointNumber `json:"expire"`
		}{i, contactPointNumber{&i.AlertingPriority, false}, contactPointNumber{&i.OKPriority, false}, contactPointNumber{&i.Retry, true}, contactPointNumber{&i.Expire, true}}
	case *definitions.WebhookIntegration:
		integration = &struct {
			*definitions.WebhookIntegration
			MaxAlerts contactPointNumber `json:"maxAlerts"`
		}{i, contactPointNumber{&i.MaxAlerts, true}}
	case *definitions.OnCallIntegration:
		integration = &struct {
			*definitions.OnCallIntegration
			MaxAlerts contactPointNumber `json:"maxAlerts"`
		}{i, contactPointNumber{&i.MaxAlerts, true}}
	case *definitions.MqttIntegration:
		integration = &struct {
			*definitions.MqttIntegration
			QoS contactPointNumber `json:"qos"`
		}{i, contactPointNumber{&i.QoS, true}}
	case *definitions.JiraIntegration:
		integration = &struct {
			*definitions.JiraIntegration
			Fields contactPointFields `json:"fields"`
		}{i, contactPointFields{&i.Fields}}
	}
	return json.Unmarshal(data, integration, contactPointJSONOptions)
}

type contactPointAddresses struct {
	value *[]string
}

func (a *contactPointAddresses) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	token, err := dec.ReadToken()
	if err != nil {
		return err
	}
	var value string
	switch token.Kind() {
	case jsontext.KindString:
		value = token.String()
	case jsontext.KindNull:
	default:
		return fmt.Errorf("expected an address string, got %v", token.Kind())
	}
	*a.value = strings.FieldsFunc(strings.Trim(value, "\""), func(r rune) bool {
		return r == ',' || r == ';' || r == '\n'
	})
	return nil
}

type contactPointNumber struct {
	value       **int64
	ignoreError bool
}

func (n *contactPointNumber) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	raw, err := dec.ReadValue()
	if err != nil {
		return err
	}
	var value int64
	switch raw.Kind() {
	case jsontext.KindNull:
		return nil
	case jsontext.KindNumber:
		value, err = strconv.ParseInt(string(raw), 10, 64)
	case jsontext.KindString:
		var number receivers.OptionalNumber
		// Legacy optional numbers interpret the string's bytes without unescaping.
		if bytes.IndexByte(raw[1:len(raw)-1], '"') >= 0 {
			return fmt.Errorf("escaped quotes are not supported in optional numbers")
		}
		if err := number.UnmarshalJSON(raw[1 : len(raw)-1]); err != nil {
			return err
		}
		if number.String() == "" {
			return nil
		}
		value, err = number.Int64()
		if err != nil && n.ignoreError {
			return nil
		}
	default:
		return fmt.Errorf("expected a number or string, got %v", raw.Kind())
	}
	if err != nil {
		return fmt.Errorf("invalid integer: %w", err)
	}
	*n.value = new(value)
	return nil
}

type contactPointFields struct {
	value **string
}

func (f *contactPointFields) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var fields map[string]any
	if err := json.UnmarshalDecode(dec, &fields); err != nil {
		return err
	}
	if fields == nil {
		*f.value = nil
		return nil
	}
	data, err := json.Marshal(fields, contactPointJSONOptions)
	if err != nil {
		return err
	}
	*f.value = new(string(data))
	return nil
}

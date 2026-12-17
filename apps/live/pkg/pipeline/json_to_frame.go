package pipeline

import (
	"bytes"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/data"
)

type doc struct {
	path       []string
	decoder    *jsontext.Decoder
	fields     []*data.Field
	fieldNames map[string]struct{}
	fieldTips  map[string]Field
}

func (d *doc) next() error {
	token, err := d.decoder.ReadToken()
	if err != nil {
		return err
	}
	switch token.Kind() {
	case '"':
		d.addString(token.String())
	case '0':
		value, err := token.Float()
		if err != nil {
			return err
		}
		d.addNumber(value)
	case 't', 'f':
		d.addBool(token.Kind() == 't')
	case 'n':
		d.addNil()
	case '[':
		size := len(d.path)
		for index := 0; d.decoder.PeekKind() != ']'; index++ {
			d.path = append(d.path, fmt.Sprintf("[%d]", index))
			if err := d.next(); err != nil {
				return err
			}
			d.path = d.path[:size]
		}
		_, err := d.decoder.ReadToken()
		return err
	case '{':
		size := len(d.path)
		for d.decoder.PeekKind() != '}' {
			name, err := d.decoder.ReadToken()
			if err != nil {
				return err
			}
			if size > 0 {
				d.path = append(d.path, ".")
			}
			d.path = append(d.path, name.String())
			if err := d.next(); err != nil {
				return err
			}
			d.path = d.path[:size]
		}
		_, err := d.decoder.ReadToken()
		return err
	default:
		return fmt.Errorf("unexpected JSON token %s", token.Kind())
	}
	return nil
}

func (d *doc) key() string {
	return strings.Join(d.path, "")
}

func (d *doc) addString(v string) {
	f := data.NewFieldFromFieldType(data.FieldTypeNullableString, 1)
	f.Name = d.key()
	f.SetConcrete(0, v)
	d.fields = append(d.fields, f)
	d.fieldNames[d.key()] = struct{}{}
}

func (d *doc) addNumber(v float64) {
	f := data.NewFieldFromFieldType(data.FieldTypeNullableFloat64, 1)
	f.Name = d.key()
	f.SetConcrete(0, v)
	d.fields = append(d.fields, f)
	d.fieldNames[d.key()] = struct{}{}
}

func (d *doc) addBool(v bool) {
	f := data.NewFieldFromFieldType(data.FieldTypeNullableBool, 1)
	f.Name = d.key()
	f.SetConcrete(0, v)
	d.fields = append(d.fields, f)
	d.fieldNames[d.key()] = struct{}{}
}

func (d *doc) addNil() {
	if tip, ok := d.fieldTips[d.key()]; ok {
		f := data.NewFieldFromFieldType(tip.Type, 1)
		f.Name = d.key()
		f.Set(0, nil)
		d.fields = append(d.fields, f)
		d.fieldNames[d.key()] = struct{}{}
	} else {
		logger.Warn("Skip nil field", "key", d.key())
	}
}

func jsonDocToFrame(name string, body []byte, fields map[string]Field, nowTimeFunc func() time.Time) (*data.Frame, error) {
	d := doc{
		decoder:    jsontext.NewDecoder(bytes.NewReader(body), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true)),
		path:       make([]string, 0),
		fieldTips:  fields,
		fieldNames: map[string]struct{}{},
	}

	f := data.NewFieldFromFieldType(data.FieldTypeTime, 1)
	f.Name = "Time"
	f.Set(0, nowTimeFunc())
	d.fields = append(d.fields, f)

	err := d.next()
	if err != nil {
		return nil, err
	}

	if _, err := d.decoder.ReadToken(); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("unexpected trailing JSON value")
	}

	if len(d.fields) < 2 {
		return nil, fmt.Errorf("no fields found")
	}

	for name, tip := range fields {
		if _, ok := d.fieldNames[name]; ok {
			continue
		}
		f := data.NewFieldFromFieldType(tip.Type, 1)
		f.Name = name
		f.Set(0, nil)
		f.Config = tip.Config
		d.fields = append(d.fields, f)
	}

	return data.NewFrame(name, d.fields...), nil
}

package testdatasource

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/grafana/grafana-plugin-sdk-go/experimental"
	"github.com/stretchr/testify/require"
)

func TestCSVFileScenario(t *testing.T) {
	s := &Service{}

	t.Run("loadCsvFile", func(t *testing.T) {
		files := []string{"simple", "mixed", "labels"}
		for _, name := range files {
			t.Run("Should load CSV Text: "+name, func(t *testing.T) {
				filePath := filepath.Join("testdata", name+".csv")
				// Can ignore gosec G304 here, because this is a constant defined above
				// nolint:gosec
				fileReader, err := os.Open(filePath)
				require.NoError(t, err)

				defer func() {
					_ = fileReader.Close()
				}()

				frame, err := LoadCsvContent(fileReader, name)
				require.NoError(t, err)
				require.NotNil(t, frame)

				dr := &backend.DataResponse{
					Frames: data.Frames{frame},
				}
				experimental.CheckGoldenJSONResponse(t, "testdata", name+".golden", dr, true)
			})
		}

		t.Run("Should not allow non file name chars", func(t *testing.T) {
			_, err := s.loadCsvFile("../population_by_state.csv")
			require.Error(t, err)
		})
	})
}

func TestReadCSV(t *testing.T) {
	fBool, err := csvLineToField("T, F,F,T  ,")
	require.NoError(t, err)

	fBool2, err := csvLineToField("true,false,T,F,F")
	require.NoError(t, err)

	fNum, err := csvLineToField("1,null,,4,5")
	require.NoError(t, err)

	fStr, err := csvLineToField("a,b,,,c")
	require.NoError(t, err)

	frame := data.NewFrame("", fBool, fBool2, fNum, fStr)
	out, err := data.FrameToJSON(frame, data.IncludeAll)
	require.NoError(t, err)

	require.JSONEq(t, `{"schema":{
		"fields":[
			{"type":"boolean","typeInfo":{"frame":"bool","nullable":true}},
			{"type":"boolean","typeInfo":{"frame":"bool","nullable":true}},
			{"type":"number","typeInfo":{"frame":"int64","nullable":true}},
			{"type":"string","typeInfo":{"frame":"string","nullable":true}}
		]},"data":{
			"values":[
				[true,false,false,true,null],
				[true,false,true,false,false],
				[1,null,null,4,5],
				["a","b",null,null,"c"]
		]}}`, string(out))
}

func TestCsvValuesToFieldBoolInference(t *testing.T) {
	tests := []struct {
		name      string
		input     []string
		wantField string
		wantVals  string
	}{
		{
			name:      "mixed codes starting with F",
			input:     []string{"F", "A", "B", "T"},
			wantField: `{"type":"string","typeInfo":{"frame":"string","nullable":true}}`,
			wantVals:  `[["F","A","B","T"]]`,
		},
		{
			name:      "mixed codes starting with A",
			input:     []string{"A", "F", "B", "T"},
			wantField: `{"type":"string","typeInfo":{"frame":"string","nullable":true}}`,
			wantVals:  `[["A","F","B","T"]]`,
		},
		{
			name:      "mixed bool and number",
			input:     []string{"T", "1"},
			wantField: `{"type":"string","typeInfo":{"frame":"string","nullable":true}}`,
			wantVals:  `[["T","1"]]`,
		},
		{
			name:      "mixed bool word and text",
			input:     []string{"false", "maybe", "true"},
			wantField: `{"type":"string","typeInfo":{"frame":"string","nullable":true}}`,
			wantVals:  `[["false","maybe","true"]]`,
		},
		{
			name:      "mixed bool uppercase NULL and text",
			input:     []string{"T", "NULL", "A"},
			wantField: `{"type":"string","typeInfo":{"frame":"string","nullable":true}}`,
			wantVals:  `[["T","NULL","A"]]`,
		},
		{
			name:      "leading null and empty before bools",
			input:     []string{"null", "", "T", "F"},
			wantField: `{"type":"boolean","typeInfo":{"frame":"bool","nullable":true}}`,
			wantVals:  `[[null,null,true,false]]`,
		},
		{
			name:      "leading uppercase NULL before bool",
			input:     []string{"NULL", "T"},
			wantField: `{"type":"boolean","typeInfo":{"frame":"bool","nullable":true}}`,
			wantVals:  `[[null,true]]`,
		},
		{
			name:      "valid bools with uppercase NULL",
			input:     []string{"TRUE", "NULL", "false"},
			wantField: `{"type":"boolean","typeInfo":{"frame":"bool","nullable":true}}`,
			wantVals:  `[[true,null,false]]`,
		},
		{
			name:      "single bool value",
			input:     []string{"T"},
			wantField: `{"type":"boolean","typeInfo":{"frame":"bool","nullable":true}}`,
			wantVals:  `[[true]]`,
		},
		{
			name:      "single null value",
			input:     []string{"null"},
			wantField: `{"type":"string","typeInfo":{"frame":"string","nullable":true}}`,
			wantVals:  `[[null]]`,
		},
		{
			name:      "only null and empty values",
			input:     []string{"null", ""},
			wantField: `{"type":"string","typeInfo":{"frame":"string","nullable":true}}`,
			wantVals:  `[[null,null]]`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			field, err := csvValuesToField(tc.input)
			require.NoError(t, err)

			out, err := data.FrameToJSON(data.NewFrame("", field), data.IncludeAll)
			require.NoError(t, err)

			want := `{"schema":{"fields":[` + tc.wantField + `]},"data":{"values":` + tc.wantVals + `}}`
			require.JSONEq(t, want, string(out))
		})
	}
}

func TestLoadCsvContentMixedBoolColumn(t *testing.T) {
	t.Run("preserves text codes when F comes first", func(t *testing.T) {
		csvInput := "Row,Code\n1,F\n2,A\n3,B\n4,T"
		frame, err := LoadCsvContent(strings.NewReader(csvInput), "test")
		require.NoError(t, err)

		out, err := data.FrameToJSON(frame, data.IncludeAll)
		require.NoError(t, err)

		require.JSONEq(t, `{"schema":{
			"name":"test",
			"fields":[
				{"name":"Row","type":"number","typeInfo":{"frame":"int64","nullable":true}},
				{"name":"Code","type":"string","typeInfo":{"frame":"string","nullable":true}}
			]},"data":{
				"values":[
					[1,2,3,4],
					["F","A","B","T"]
			]}}`, string(out))
	})

	t.Run("trims whitespace around boolean values", func(t *testing.T) {
		csvInput := "Flag\n T \n F "
		frame, err := LoadCsvContent(strings.NewReader(csvInput), "test")
		require.NoError(t, err)

		out, err := data.FrameToJSON(frame, data.IncludeAll)
		require.NoError(t, err)

		require.JSONEq(t, `{"schema":{
			"name":"test",
			"fields":[
				{"name":"Flag","type":"boolean","typeInfo":{"frame":"bool","nullable":true}}
			]},"data":{
				"values":[
					[true,false]
			]}}`, string(out))
	})
}

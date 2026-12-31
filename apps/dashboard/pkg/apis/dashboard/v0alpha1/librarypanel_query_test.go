package v0alpha1

import (
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/require"

	data "github.com/grafana/grafana-plugin-sdk-go/experimental/apis/datasource/v0alpha1"
)

// The SDK reads GF_PLUGIN_JSON_V2 once at process startup.
func TestLibraryPanelSDKDecoders(t *testing.T) {
	exe, err := os.Executable()
	require.NoError(t, err)
	for _, v2 := range []string{"false", "true"} {
		t.Run("GF_PLUGIN_JSON_V2="+v2, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestLibraryPanelQuery")
			cmd.Env = append(os.Environ(), "GF_PLUGIN_JSON_V2="+v2)
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, "%s", out)
		})
	}
}

func TestLibraryPanelQueryKeepsAlphaContract(t *testing.T) {
	for _, input := range []string{
		`{"refId":"A","datasource":"$source","intervalMs":1.5,"extra":{"unset":null}}`,
		`{"refId":"A","datasource":"prom","maxDataPoints":"42"}`,
		`{"refId":"B","datasource":{"uid":"u","type":"prometheus","apiVersion":"v0alpha1"},"maxDataPoints":23}`,
		`{"refId":"A","hide":"not a boolean"}`,
		`{"refId":"A","maxDataPoints":null,"hide":"not a boolean"}`,
		`{"maxDataPoints":"not a number"}`,
	} {
		var sdk data.DataQuery
		var panel LibraryPanelQuery
		sdkErr := json.Unmarshal([]byte(input), &sdk)
		err := json.Unmarshal([]byte(input), &panel)
		if sdkErr != nil {
			require.Error(t, err, "SDK rejected %s", input)
			continue
		}
		require.NoError(t, err, "SDK accepted %s", input)
		expected, err := json.Marshal(sdk)
		require.NoError(t, err)
		actual, err := json.Marshal(panel)
		require.NoError(t, err)
		require.JSONEq(t, string(expected), string(actual), "input: %s", input)
	}
	require.Equal(t, data.DataQuery{}.OpenAPIModelName(), LibraryPanelQuery{}.OpenAPIModelName())
}

func TestLibraryPanelQueryPreservesExplicitAndOmittedFields(t *testing.T) {
	for _, input := range []string{
		`{}`,
		`{"refId":"A","resultAssertions":{"maxFrames":2,"futureOption":true},"timeRange":{"from":"now-5m","extra":42}}`,
		`{"refId":"B","hide":false,"maxDataPoints":0,"intervalMs":0}`,
	} {
		var query LibraryPanelQuery
		require.NoError(t, json.Unmarshal([]byte(input), &query))
		got, err := json.Marshal(query)
		require.NoError(t, err)
		require.JSONEq(t, input, string(got))
	}
}

func TestLibraryPanelQueryOmitsClearedLimitForOlderAlphaReaders(t *testing.T) {
	var query LibraryPanelQuery
	require.NoError(t, json.Unmarshal([]byte(`{"refId":"C","maxDataPoints":null,"hide":false,"plugin":{"maxDataPoints":null}}`), &query))
	got, err := json.Marshal(query)
	require.NoError(t, err)

	var legacy data.DataQuery
	require.NoError(t, json.Unmarshal(got, &legacy))
	require.JSONEq(t, `{"refId":"C","hide":false,"plugin":{"maxDataPoints":null}}`, string(got))
}

func TestLibraryPanelQueryCopyPreservesPluginIntegers(t *testing.T) {
	const n = int64(9007199254740993)
	var original LibraryPanelQuery
	require.NoError(t, json.Unmarshal([]byte(`{"refId":"A","maxDataPoints":9007199254740993,"plugin":{"ids":[9007199254740993,-9007199254740993,9223372036854775807,-9223372036854775808]}}`), &original))
	clone := original.DeepCopy()
	original.Fields.Object["plugin"].(map[string]any)["ids"].([]any)[0] = int64(0)
	output, err := json.Marshal(clone)
	require.NoError(t, err)
	var stored struct {
		MaxDataPoints int64 `json:"maxDataPoints"`
		Plugin        struct {
			IDs []int64 `json:"ids"`
		} `json:"plugin"`
	}
	require.NoError(t, json.Unmarshal(output, &stored))
	require.Equal(t, n, stored.MaxDataPoints)
	require.Equal(t, []int64{n, -n, math.MaxInt64, math.MinInt64}, stored.Plugin.IDs)
}

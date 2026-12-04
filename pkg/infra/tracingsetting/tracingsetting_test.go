package tracingsetting

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"

	"github.com/grafana/grafana/pkg/configprovider"
	"github.com/grafana/grafana/pkg/infra/log/logtest"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/setting"
)

// TODO(zserge) Add proper tests for opentelemetry

func TestSplitCustomAttribs(t *testing.T) {
	tests := []struct {
		input    string
		expected []attribute.KeyValue
	}{
		{
			input:    "key1:value:1",
			expected: []attribute.KeyValue{attribute.String("key1", "value:1")},
		},
		{
			input: "key1:value1,key2:value2",
			expected: []attribute.KeyValue{
				attribute.String("key1", "value1"),
				attribute.String("key2", "value2"),
			},
		},
		{
			input:    "",
			expected: []attribute.KeyValue{},
		},
	}

	for _, test := range tests {
		attribs, err := splitCustomAttribs(test.input)
		assert.NoError(t, err)
		assert.EqualValues(t, test.expected, attribs)
	}
}

func TestSplitCustomAttribs_Malformed(t *testing.T) {
	tests := []struct {
		input string
	}{
		{input: "key1=value1"},
		{input: "key1"},
	}

	for _, test := range tests {
		_, err := splitCustomAttribs(test.input)
		assert.Error(t, err)
	}
}

func TestTracingConfig_FileExporter(t *testing.T) {
	parse := func(t *testing.T, ini string) *tracing.TracingConfig {
		t.Helper()
		cfg := setting.NewCfg()
		require.NoError(t, cfg.Raw.Append([]byte(ini)))
		cfgProvider, err := configprovider.ProvideService(cfg)
		require.NoError(t, err)
		tc, err := ProvideTracingConfig(cfgProvider)
		require.NoError(t, err)
		return tc
	}

	t.Run("path enables the file exporter with defaults and always-on sampling", func(t *testing.T) {
		tc := parse(t, `
		[tracing.opentelemetry.file]
		path = /tmp/traces.json
		`)
		assert.Equal(t, tracing.FileExporter, tc.Exporter)
		assert.Equal(t, "/tmp/traces.json", tc.FilePath)
		assert.Equal(t, tracing.DefaultTraceFileMaxSize, tc.FileMaxSize)
		assert.Equal(t, tracing.DefaultTraceCaptureDuration, tc.FileCaptureDuration)
		// Capturing should sample everything by default so the file isn't empty.
		assert.Equal(t, "const", tc.Sampler)
		assert.Equal(t, 1.0, tc.SamplerParam)
	})

	t.Run("max_file_size_bytes and capture_duration are parsed", func(t *testing.T) {
		tc := parse(t, `
		[tracing.opentelemetry.file]
		path = /tmp/traces.json
		max_file_size_bytes = 2048
		capture_duration = 90s
		`)
		assert.Equal(t, int64(2048), tc.FileMaxSize)
		assert.Equal(t, 90*time.Second, tc.FileCaptureDuration)
	})

	t.Run("an explicitly configured sampler is not overridden", func(t *testing.T) {
		tc := parse(t, `
		[tracing.opentelemetry]
		sampler_type = probabilistic
		sampler_param = 0.25
		[tracing.opentelemetry.file]
		path = /tmp/traces.json
		`)
		assert.Equal(t, tracing.FileExporter, tc.Exporter)
		assert.Equal(t, "probabilistic", tc.Sampler)
		assert.Equal(t, 0.25, tc.SamplerParam)
	})

	t.Run("an otlp endpoint takes precedence over the file exporter", func(t *testing.T) {
		tc := parse(t, `
		[tracing.opentelemetry.otlp]
		address = otlp.example.com:4317
		[tracing.opentelemetry.file]
		path = /tmp/traces.json
		`)
		assert.Equal(t, tracing.OTLPExporter, tc.Exporter)
		assert.Empty(t, tc.FilePath)
	})

	t.Run("no path leaves the file exporter disabled", func(t *testing.T) {
		tc := parse(t, `[tracing.opentelemetry.file]`)
		assert.Equal(t, tracing.NoopExporter, tc.Exporter)
		assert.Empty(t, tc.FilePath)
	})
}

func TestTracingConfig(t *testing.T) {
	for _, test := range []struct {
		Name               string
		Cfg                string
		Env                map[string]string
		ExpectedExporter   string
		ExpectedAddress    string
		ExpectedInsecure   bool
		ExpectedPropagator string
		ExpectedAttrs      []attribute.KeyValue

		ExpectedSampler           string
		ExpectedSamplerParam      float64
		ExpectedSamplingServerURL string
	}{
		{
			Name:             "default config uses noop exporter",
			Cfg:              "",
			ExpectedExporter: tracing.NoopExporter,
			ExpectedInsecure: true,
			ExpectedAttrs:    []attribute.KeyValue{},
		},
		{
			Name: "custom attributes are parsed",
			Cfg: `
			[tracing.opentelemetry]
			custom_attributes = key1:value1,key2:value2
			`,
			ExpectedExporter: tracing.NoopExporter,
			ExpectedInsecure: true,
			ExpectedAttrs:    []attribute.KeyValue{attribute.String("key1", "value1"), attribute.String("key2", "value2")},
		},
		{
			Name: "jaeger address is parsed",
			Cfg: `
			[tracing.opentelemetry.jaeger]
			address = jaeger.example.com:6831
			`,
			ExpectedExporter: tracing.JaegerExporter,
			ExpectedAddress:  "jaeger.example.com:6831",
			ExpectedAttrs:    []attribute.KeyValue{},
		},
		{
			Name: "OTLP address is parsed",
			Cfg: `
			[tracing.opentelemetry.otlp]
			address = otlp.example.com:4317
			`,
			ExpectedExporter: tracing.OTLPExporter,
			ExpectedAddress:  "otlp.example.com:4317",
			ExpectedInsecure: true,
			ExpectedAttrs:    []attribute.KeyValue{},
		},
		{
			Name: "OTLP insecure is parsed",
			Cfg: `
			[tracing.opentelemetry.otlp]
			address = otlp.example.com:4317
			insecure = false
			`,
			ExpectedExporter: tracing.OTLPExporter,
			ExpectedAddress:  "otlp.example.com:4317",
			ExpectedInsecure: false,
			ExpectedAttrs:    []attribute.KeyValue{},
		},
		{
			Name: "legacy config format is supported",
			Cfg: `
			[tracing.jaeger]
			address = jaeger.example.com:6831
			`,
			ExpectedExporter: tracing.JaegerExporter,
			ExpectedAddress:  "jaeger.example.com:6831",
			ExpectedAttrs:    []attribute.KeyValue{},
		},
		{
			Name: "legacy env variables are supported",
			Cfg:  `[tracing.jaeger]`,
			Env: map[string]string{
				"JAEGER_AGENT_HOST": "example.com",
				"JAEGER_AGENT_PORT": "12345",
			},
			ExpectedExporter: tracing.JaegerExporter,
			ExpectedAddress:  "example.com:12345",
			ExpectedAttrs:    []attribute.KeyValue{},
		},
		{
			Name: "opentelemetry config format is prioritised over legacy jaeger",
			Cfg: `
			[tracing.jaeger]
			address = foo.com:6831
			custom_tags = a:b
			sampler_param = 0
			[tracing.opentelemetry]
			custom_attributes = c:d
			sampler_param = 1
			[tracing.opentelemetry.jaeger]
			address = bar.com:6831
			`,
			ExpectedExporter:     tracing.JaegerExporter,
			ExpectedAddress:      "bar.com:6831",
			ExpectedAttrs:        []attribute.KeyValue{attribute.String("c", "d")},
			ExpectedSamplerParam: 1.0,
		},
		{
			Name: "remote sampler config is parsed from otel config",
			Cfg: `
			[tracing.opentelemetry]
			sampler_type = remote
			sampler_param = 0.5
			sampling_server_url = http://example.com:5778/sampling
			[tracing.opentelemetry.otlp]
			address = otlp.example.com:4317
			`,
			ExpectedExporter:          tracing.OTLPExporter,
			ExpectedAddress:           "otlp.example.com:4317",
			ExpectedInsecure:          true,
			ExpectedAttrs:             []attribute.KeyValue{},
			ExpectedSampler:           "remote",
			ExpectedSamplerParam:      0.5,
			ExpectedSamplingServerURL: "http://example.com:5778/sampling",
		},
	} {
		t.Run(test.Name, func(t *testing.T) {
			// export environment variables
			if test.Env != nil {
				for k, v := range test.Env {
					t.Setenv(k, v)
				}
			}
			// parse config sections
			cfg := setting.NewCfg()
			err := cfg.Raw.Append([]byte(test.Cfg))
			assert.NoError(t, err)
			// create tracingConfig
			cfgProvider, err := configprovider.ProvideService(cfg)
			assert.NoError(t, err)
			tracingConfig, err := ProvideTracingConfig(cfgProvider)
			assert.NoError(t, err)
			// make sure tracker is properly configured
			assert.Equal(t, test.ExpectedExporter, tracingConfig.Exporter)
			assert.Equal(t, test.ExpectedAddress, tracingConfig.Address)
			assert.Equal(t, test.ExpectedPropagator, tracingConfig.Propagation)
			assert.Equal(t, test.ExpectedAttrs, tracingConfig.CustomAttribs)
			assert.Equal(t, test.ExpectedInsecure, tracingConfig.Insecure)

			if test.ExpectedSampler != "" {
				assert.Equal(t, test.ExpectedSampler, tracingConfig.Sampler)
				assert.Equal(t, test.ExpectedSamplerParam, tracingConfig.SamplerParam)
				assert.Equal(t, test.ExpectedSamplingServerURL, tracingConfig.SamplerRemoteURL)
			}
		})
	}
}

func TestTracingConfig_JaegerDeprecationWarning(t *testing.T) {
	for _, test := range []struct {
		name               string
		cfg                string
		env                map[string]string
		expectedConfigured string
	}{
		{
			name: "tracing.opentelemetry.jaeger address",
			cfg: `
			[tracing.opentelemetry.jaeger]
			address = http://jaeger.example.com:14268/api/traces
			`,
			expectedConfigured: "tracing.opentelemetry.jaeger.address",
		},
		{
			name: "legacy tracing.jaeger address",
			cfg: `
			[tracing.jaeger]
			address = jaeger.example.com:6831
			`,
			expectedConfigured: "tracing.jaeger.address",
		},
		{
			name: "legacy env variables",
			cfg:  `[tracing.jaeger]`,
			env: map[string]string{
				"JAEGER_AGENT_HOST": "example.com",
				"JAEGER_AGENT_PORT": "12345",
			},
			expectedConfigured: "JAEGER_AGENT_HOST/JAEGER_AGENT_PORT",
		},
		{
			name: "tracing.opentelemetry.jaeger is reported over legacy config",
			cfg: `
			[tracing.jaeger]
			address = foo.com:6831
			[tracing.opentelemetry.jaeger]
			address = bar.com:6831
			`,
			expectedConfigured: "tracing.opentelemetry.jaeger.address",
		},
		{
			name: "no warning for OTLP",
			cfg: `
			[tracing.opentelemetry.otlp]
			address = otlp.example.com:4317
			`,
		},
		{
			name: "no warning for jaeger propagation without a jaeger address",
			cfg: `
			[tracing.opentelemetry.jaeger]
			propagation = jaeger
			[tracing.opentelemetry.otlp]
			address = otlp.example.com:4317
			`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			for k, v := range test.env {
				t.Setenv(k, v)
			}
			logger := &logtest.Fake{}
			cfg := setting.NewCfg()
			cfg.Logger = logger
			require.NoError(t, cfg.Raw.Append([]byte(test.cfg)))

			_, err := ParseTracingConfig(cfg)
			require.NoError(t, err)

			if test.expectedConfigured == "" {
				assert.Zero(t, logger.WarnLogs.Calls)
				return
			}
			assert.Equal(t, 1, logger.WarnLogs.Calls)
			assert.Contains(t, logger.WarnLogs.Message, "[Deprecated]")
			assert.Contains(t, logger.WarnLogs.Message, "Grafana 14")
			assert.Contains(t, logger.WarnLogs.Message, "[tracing.opentelemetry.otlp]")
			assert.Equal(t, []any{"configuredBy", test.expectedConfigured}, logger.WarnLogs.Ctx)
		})
	}
}

func TestTracingConfig_FilterOperationalEndpoints(t *testing.T) {
	parse := func(t *testing.T, ini string) *tracing.TracingConfig {
		t.Helper()
		cfg := setting.NewCfg()
		require.NoError(t, cfg.Raw.Append([]byte(ini)))
		cfgProvider, err := configprovider.ProvideService(cfg)
		require.NoError(t, err)
		tc, err := ProvideTracingConfig(cfgProvider)
		require.NoError(t, err)
		return tc
	}

	t.Run("defaults to false when unset (backwards compatible)", func(t *testing.T) {
		assert.False(t, parse(t, "").FilterOperationalEndpoints)
	})

	t.Run("can be enabled", func(t *testing.T) {
		tc := parse(t, `
		[tracing.opentelemetry]
		filter_operational_endpoints = true
		`)
		assert.True(t, tc.FilterOperationalEndpoints)
	})
}

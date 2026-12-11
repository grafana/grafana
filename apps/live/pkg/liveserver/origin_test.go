package liveserver

import (
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gobwas/glob"
	"github.com/stretchr/testify/require"
)

func TestCheckOrigin(t *testing.T) {
	testCases := []struct {
		name                  string
		origin                string
		appURL                string
		allowedOrigins        []string
		csrfAdditionalHeaders []string
		requestHeaders        map[string]string
		success               bool
		host                  string
	}{
		{
			name:    "empty_origin",
			origin:  "",
			appURL:  "http://localhost:3000/",
			success: true,
		},
		{
			name:    "valid_origin",
			origin:  "http://localhost:3000",
			appURL:  "http://localhost:3000/",
			success: true,
		},
		{
			name:    "valid_origin_no_port",
			origin:  "https://www.example.com",
			appURL:  "https://www.example.com:443/grafana/",
			success: true,
		},
		{
			name:    "unauthorized_origin",
			origin:  "http://localhost:8000",
			appURL:  "http://localhost:3000/",
			success: false,
		},
		{
			name:    "bad_origin",
			origin:  ":::http://localhost:8000",
			appURL:  "http://localhost:3000/",
			success: false,
		},
		{
			name:    "different_scheme",
			origin:  "http://example.com",
			appURL:  "https://example.com",
			success: false,
		},
		{
			name:    "authorized_case_insensitive",
			origin:  "https://examplE.com",
			appURL:  "https://example.com",
			success: true,
		},
		{
			name:           "authorized_allowed_origins",
			origin:         "https://test.example.com",
			appURL:         "http://localhost:3000/",
			allowedOrigins: []string{"https://test.example.com"},
			success:        true,
		},
		{
			name:           "authorized_allowed_origins_pattern",
			origin:         "https://test.example.com",
			appURL:         "http://localhost:3000/",
			allowedOrigins: []string{"https://*.example.com"},
			success:        true,
		},
		{
			name:           "authorized_allowed_origins_all",
			origin:         "https://test.example.com",
			appURL:         "http://localhost:3000/",
			allowedOrigins: []string{"*"},
			success:        true,
		},
		{
			name:    "request_host_matches_origin_host",
			origin:  "http://example.com",
			appURL:  "https://example.com",
			success: true,
			host:    "example.com",
		},
		{
			name:                  "valid_origin_with_x_forwarded_host",
			origin:                "https://example.com",
			appURL:                "http://localhost:3000/",
			csrfAdditionalHeaders: []string{"X-Forwarded-Host"},
			requestHeaders:        map[string]string{"X-Forwarded-Host": "ExAmPlE.CoM"},
			success:               true,
			host:                  "localhost:3000",
		},
		{
			name:                  "valid_origin_with_x_forwarded_host_with_port",
			origin:                "https://example.com:443",
			appURL:                "http://localhost:3000/",
			csrfAdditionalHeaders: []string{"X-Forwarded-Host"},
			requestHeaders:        map[string]string{"X-Forwarded-Host": "ExAmPlE.CoM:8443"},
			success:               true,
			host:                  "localhost:3000",
		},
		{
			name:                  "valid_ipv6_origin_with_x_forwarded_host",
			origin:                "https://[2001:db8::1]:443",
			appURL:                "http://localhost:3000/",
			csrfAdditionalHeaders: []string{"X-Forwarded-Host"},
			requestHeaders:        map[string]string{"X-Forwarded-Host": "[2001:db8::1]"},
			success:               true,
			host:                  "localhost:3000",
		},
		{
			name:                  "valid_origin_with_multiple_headers_first_matches",
			origin:                "https://example.com",
			appURL:                "http://localhost:3000/",
			csrfAdditionalHeaders: []string{"X-Forwarded-Host", "X-Original-Host"},
			requestHeaders:        map[string]string{"X-Forwarded-Host": "example.com", "X-Original-Host": "other.com"},
			success:               true,
			host:                  "localhost:3000",
		},
		{
			name:                  "valid_origin_with_multiple_headers_second_matches",
			origin:                "https://example.com",
			appURL:                "http://localhost:3000/",
			csrfAdditionalHeaders: []string{"X-Forwarded-Host", "X-Original-Host"},
			requestHeaders:        map[string]string{"X-Forwarded-Host": "other.com", "X-Original-Host": "example.com"},
			success:               true,
			host:                  "localhost:3000",
		},
		{
			name:                  "mismatch_origin_with_x_forwarded_host",
			origin:                "https://example.com",
			appURL:                "http://localhost:3000/",
			csrfAdditionalHeaders: []string{"X-Forwarded-Host"},
			requestHeaders:        map[string]string{"X-Forwarded-Host": "other.com"},
			success:               false,
			host:                  "localhost:3000",
		},
		{
			name:           "header_present_but_not_configured",
			origin:         "https://example.com",
			appURL:         "http://localhost:3000/",
			requestHeaders: map[string]string{"X-Forwarded-Host": "example.com"},
			success:        false,
			host:           "localhost:3000",
		},
		{
			name:                  "empty_header_value",
			origin:                "https://example.com",
			appURL:                "http://localhost:3000/",
			csrfAdditionalHeaders: []string{"X-Forwarded-Host"},
			requestHeaders:        map[string]string{"X-Forwarded-Host": ""},
			success:               false,
			host:                  "localhost:3000",
		},
		{
			name:                  "invalid_header_value_format",
			origin:                "https://example.com",
			appURL:                "http://localhost:3000/",
			allowedOrigins:        []string{"https://example.com"},
			csrfAdditionalHeaders: []string{"X-Forwarded-Host"},
			requestHeaders:        map[string]string{"X-Forwarded-Host": ":::"},
			success:               false,
			host:                  "localhost:3000",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			appURL, err := url.Parse(tc.appURL)
			require.NoError(t, err)

			originGlobs := make([]glob.Glob, 0, len(tc.allowedOrigins))
			for _, pattern := range tc.allowedOrigins {
				originGlobs = append(originGlobs, glob.MustCompile(pattern))
			}

			checkOrigin := CheckOriginFunc(appURL, tc.allowedOrigins, originGlobs, tc.csrfAdditionalHeaders)

			r := httptest.NewRequest("GET", tc.appURL, nil)
			r.Host = tc.host
			r.Header.Set("Origin", tc.origin)
			for key, value := range tc.requestHeaders {
				r.Header.Set(key, value)
			}
			require.Equal(t, tc.success, checkOrigin(r),
				"origin %s, appURL: %s, headers: %v", tc.origin, tc.appURL, tc.requestHeaders,
			)
		})
	}
}

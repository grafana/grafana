package dashboard

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkReadDashboard(b *testing.B) {
	for _, name := range []string{
		"../../../../../devenv/dev-dashboards/all-panels.json",
		"testdata/k8s-wrapper.json",
		"testdata/v2-elements.json",
		"testdata/repeated-datasource-variables.json",
	} {
		b.Run(filepath.Base(name), func(b *testing.B) {
			data, err := os.ReadFile(name) //nolint:gosec // G304: paths come from the hardcoded benchmark fixture list.
			if err != nil {
				b.Fatal(err)
			}
			lookup := dsLookupForTests()
			b.ReportAllocs()
			b.SetBytes(int64(len(data)))
			b.ResetTimer()
			for b.Loop() {
				if _, err := ReadDashboard(bytes.NewReader(data), lookup); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

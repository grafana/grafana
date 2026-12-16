package dashboard

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadDevenvDashboards(t *testing.T) {
	testReadDashboardCorpus(t, "../../../../../devenv/dev-dashboards")
}

func TestReadMigrationInputDashboards(t *testing.T) {
	testReadDashboardCorpus(t, "../../../../../apps/dashboard/pkg/migration/testdata/input")
}

func testReadDashboardCorpus(t *testing.T, root string) {
	t.Helper()
	lookup := dsLookupForTests()
	count := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || filepath.Ext(path) != ".json" {
			return nil
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		count++
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(path) //nolint:gosec // G304: paths are discovered under hardcoded repository fixture directories.
			require.NoError(t, err)
			dash, err := ReadDashboard(bytes.NewReader(data), lookup)
			require.NoError(t, err)
			require.NotNil(t, dash)
		})
		return nil
	})
	require.NoError(t, err)
	require.Positive(t, count, "no dashboards found in %s", root)
	t.Logf("checked %d dashboards in %s", count, root)
}

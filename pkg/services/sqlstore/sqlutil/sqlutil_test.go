package sqlutil

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSQLTestDatabaseName(t *testing.T) {
	for _, tc := range []struct {
		driver, defaultName, prefix, suffix string
	}{
		{"mysql", "grafana_tests", ")/", "?"},
		{"postgres", "grafanatest", " dbname=", " "},
	} {
		t.Run(tc.driver, func(t *testing.T) {
			for _, name := range []string{"", "grafanaci123", "grafanaci456"} {
				t.Setenv("GRAFANA_TEST_DB_NAME", name)
				if name == "" {
					name = tc.defaultName
				}
				db, err := GetTestDB(tc.driver)
				require.NoError(t, err)
				require.Equal(t, name, db.Database)
				require.Contains(t, db.ConnStr, tc.prefix+name+tc.suffix)
			}

			for _, invalid := range []string{"unrelated", "grafanaci123?other=settings"} {
				t.Setenv("GRAFANA_TEST_DB_NAME", invalid)
				_, err := GetTestDB(tc.driver)
				require.Error(t, err)
			}
		})
	}
}

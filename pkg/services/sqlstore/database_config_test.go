package sqlstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/sqlstore/migrator"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/util/testutil"
)

type databaseConfigTest struct {
	name       string
	dbType     string
	dbHost     string
	dbURL      string
	dbUser     string
	dbPwd      string
	expConnStr string
	features   featuremgmt.FeatureToggles
	err        error
}

var databaseConfigTestCases = []databaseConfigTest{
	{
		name:       "MySQL IPv4",
		dbType:     "mysql",
		dbHost:     "1.2.3.4:5678",
		expConnStr: ":@tcp(1.2.3.4:5678)/test_db?collation=utf8mb4_unicode_ci&allowNativePasswords=true&clientFoundRows=true&parseTime=true&sql_mode=ANSI_QUOTES",
	},
	{
		name:       "Postgres IPv4",
		dbType:     "postgres",
		dbHost:     "1.2.3.4:5678",
		expConnStr: "user='' host=1.2.3.4 port=5678 dbname=test_db sslmode='' sslcert='' sslkey='' sslrootcert=''",
	},
	{
		name:       "Postgres IPv4 (Default Port)",
		dbType:     "postgres",
		dbHost:     "1.2.3.4",
		expConnStr: "user='' host=1.2.3.4 port=5432 dbname=test_db sslmode='' sslcert='' sslkey='' sslrootcert=''",
	},
	{
		name:       "Postgres username and password",
		dbType:     "postgres",
		dbHost:     "1.2.3.4",
		dbUser:     "grafana",
		dbPwd:      "password",
		expConnStr: "user=grafana host=1.2.3.4 port=5432 dbname=test_db sslmode='' sslcert='' sslkey='' sslrootcert='' password=password",
	},
	{
		name:       "Postgres username no password",
		dbType:     "postgres",
		dbHost:     "1.2.3.4",
		dbUser:     "grafana",
		dbPwd:      "",
		expConnStr: "user=grafana host=1.2.3.4 port=5432 dbname=test_db sslmode='' sslcert='' sslkey='' sslrootcert=''",
	},
	{
		name:       "MySQL IPv4 (Default Port)",
		dbType:     "mysql",
		dbHost:     "1.2.3.4",
		expConnStr: ":@tcp(1.2.3.4)/test_db?collation=utf8mb4_unicode_ci&allowNativePasswords=true&clientFoundRows=true&parseTime=true&sql_mode=ANSI_QUOTES",
	},
	{
		name:       "MySQL IPv6",
		dbType:     "mysql",
		dbHost:     "[fe80::24e8:31b2:91df:b177]:1234",
		expConnStr: ":@tcp([fe80::24e8:31b2:91df:b177]:1234)/test_db?collation=utf8mb4_unicode_ci&allowNativePasswords=true&clientFoundRows=true&parseTime=true&sql_mode=ANSI_QUOTES",
	},
	{
		name:       "Postgres IPv6",
		dbType:     "postgres",
		dbHost:     "[fe80::24e8:31b2:91df:b177]:1234",
		expConnStr: "user='' host=fe80::24e8:31b2:91df:b177 port=1234 dbname=test_db sslmode='' sslcert='' sslkey='' sslrootcert=''",
	},
	{
		name:       "MySQL IPv6 (Default Port)",
		dbType:     "mysql",
		dbHost:     "[::1]",
		expConnStr: ":@tcp([::1])/test_db?collation=utf8mb4_unicode_ci&allowNativePasswords=true&clientFoundRows=true&parseTime=true&sql_mode=ANSI_QUOTES",
	},
	{
		name:       "Postgres IPv6 (Default Port)",
		dbType:     "postgres",
		dbHost:     "[::1]",
		expConnStr: "user='' host=::1 port=5432 dbname=test_db sslmode='' sslcert='' sslkey='' sslrootcert=''",
	},
	{
		name:  "Invalid database URL",
		dbURL: "://invalid.com/",
		err:   errDatabaseURL,
	},
}

func TestIntegrationSQLConnectionString(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	for _, testCase := range databaseConfigTestCases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := makeDatabaseTestConfig(t, testCase)
			dbCfg, err := NewDatabaseConfig(cfg, testCase.features)
			require.Equal(t, testCase.err, err)
			if testCase.expConnStr != "" {
				assert.Equal(t, testCase.expConnStr, dbCfg.ConnectionString)
			}
		})
	}
}

func makeDatabaseTestConfig(t *testing.T, tc databaseConfigTest) *setting.Cfg {
	t.Helper()

	if tc.features == nil {
		tc.features = featuremgmt.WithFeatures()
	}
	// nolint:staticcheck
	cfg := setting.NewCfgWithFeatures(tc.features.IsEnabledGlobally)

	sec, err := cfg.Raw.NewSection("database")
	require.NoError(t, err)
	_, err = sec.NewKey("type", tc.dbType)
	require.NoError(t, err)
	_, err = sec.NewKey("host", tc.dbHost)
	require.NoError(t, err)
	_, err = sec.NewKey("url", tc.dbURL)
	require.NoError(t, err)
	_, err = sec.NewKey("user", tc.dbUser)
	require.NoError(t, err)
	_, err = sec.NewKey("name", "test_db")
	require.NoError(t, err)
	_, err = sec.NewKey("password", tc.dbPwd)
	require.NoError(t, err)

	return cfg
}
func TestBuildConnectionStringPostgres(t *testing.T) {
	testCases := []struct {
		name            string
		dbCfg           *DatabaseConfig
		expectedConnStr string
	}{
		{
			name: "Postgres with sslmode disable",
			dbCfg: &DatabaseConfig{
				Type:    migrator.Postgres,
				User:    "grafana",
				Pwd:     "password",
				Host:    "127.0.0.1:5432",
				Name:    "grafana_test",
				SslMode: "disable",
			},
			expectedConnStr: "user=grafana host=127.0.0.1 port=5432 dbname=grafana_test sslmode=disable sslcert='' sslkey='' sslrootcert='' password=password",
		},
		{
			name: "Postgres with sslmode verify-ca",
			dbCfg: &DatabaseConfig{
				Type:           migrator.Postgres,
				User:           "grafana",
				Pwd:            "password",
				Host:           "127.0.0.1:5432",
				Name:           "grafana_test",
				SslMode:        "verify-ca",
				CaCertPath:     "/path/to/ca_cert",
				ClientKeyPath:  "/path/to/client_key",
				ClientCertPath: "/path/to/client_cert",
			},
			expectedConnStr: "user=grafana host=127.0.0.1 port=5432 dbname=grafana_test sslmode=verify-ca sslcert=/path/to/client_cert sslkey=/path/to/client_key sslrootcert=/path/to/ca_cert password=password",
		},
		{
			name: "Postgres with sslmode verify-ca without SNI",
			dbCfg: &DatabaseConfig{
				Type:           migrator.Postgres,
				User:           "grafana",
				Pwd:            "password",
				Host:           "127.0.0.1:5432",
				Name:           "grafana_test",
				SslMode:        "verify-ca",
				CaCertPath:     "/path/to/ca_cert",
				ClientKeyPath:  "/path/to/client_key",
				ClientCertPath: "/path/to/client_cert",
				SSLSNI:         "0",
			},
			expectedConnStr: "user=grafana host=127.0.0.1 port=5432 dbname=grafana_test sslmode=verify-ca sslcert=/path/to/client_cert sslkey=/path/to/client_key sslrootcert=/path/to/ca_cert sslsni=0 password=password",
		},
		{
			name: "Postgres with sslmode verify-ca with SNI",
			dbCfg: &DatabaseConfig{
				Type:           migrator.Postgres,
				User:           "grafana",
				Pwd:            "password",
				Host:           "127.0.0.1:5432",
				Name:           "grafana_test",
				SslMode:        "verify-ca",
				CaCertPath:     "/path/to/ca_cert",
				ClientKeyPath:  "/path/to/client_key",
				ClientCertPath: "/path/to/client_cert",
				SSLSNI:         "1",
			},
			expectedConnStr: "user=grafana host=127.0.0.1 port=5432 dbname=grafana_test sslmode=verify-ca sslcert=/path/to/client_cert sslkey=/path/to/client_key sslrootcert=/path/to/ca_cert sslsni=1 password=password",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.dbCfg.buildConnectionString(&setting.Cfg{}, nil)
			assert.NoError(t, err)
			assert.Equal(t, tc.expectedConnStr, tc.dbCfg.ConnectionString)
		})
	}
}

func TestMySQLDriverOptions(t *testing.T) {
	mysqlKeys := databaseConfigTest{dbType: "mysql", dbHost: "1.2.3.4:5678"}
	mysqlURL := databaseConfigTest{dbURL: "mysql://grafana:secret@1.2.3.4:5678/test_db"}
	for name, tc := range map[string]struct {
		db                databaseConfigTest
		interpolate       string
		maxAllowedPacket  string
		expInterpolate    bool
		expMaxAllowedPckt int
	}{
		"unset keeps driver defaults":     {db: mysqlKeys, expMaxAllowedPckt: 64 << 20},
		"interpolate, packet from server": {db: mysqlKeys, interpolate: "true", maxAllowedPacket: "0", expInterpolate: true},
		"url form":                        {db: mysqlURL, interpolate: "true", maxAllowedPacket: "0", expInterpolate: true},
		"explicit packet size":            {db: mysqlKeys, maxAllowedPacket: "16777216", expMaxAllowedPckt: 16 << 20},
		// Interpolation alone must not keep the 64 MiB default: escaped values could exceed a smaller server limit.
		"interpolate defaults packet to server": {db: mysqlKeys, interpolate: "true", expInterpolate: true},
		"interpolate keeps explicit packet":     {db: mysqlKeys, interpolate: "true", maxAllowedPacket: "16777216", expInterpolate: true, expMaxAllowedPckt: 16 << 20},
		// A url that already enables interpolation, without the new settings, keeps its old behaviour.
		"url-only interpolateParams keeps driver default": {
			db:             databaseConfigTest{dbURL: "mysql://grafana:secret@1.2.3.4:5678/test_db?interpolateParams=true"},
			expInterpolate: true, expMaxAllowedPckt: 64 << 20,
		},
		// The setting only adds the implicit packet limit when it is what turns interpolation on.
		"url and setting both enable interpolation": {
			db:          databaseConfigTest{dbURL: "mysql://grafana:secret@1.2.3.4:5678/test_db?interpolateParams=true"},
			interpolate: "true", expInterpolate: true, expMaxAllowedPckt: 64 << 20,
		},
		"surrounding whitespace is ignored": {db: mysqlKeys, interpolate: " true ", expInterpolate: true},
		"url opt-out skips implicit packet default": {
			db:          databaseConfigTest{dbURL: "mysql://grafana:secret@1.2.3.4:5678/test_db?interpolateParams=false"},
			interpolate: "true", expMaxAllowedPckt: 64 << 20,
		},
		"url query params take precedence": {
			db:          databaseConfigTest{dbURL: "mysql://grafana:secret@1.2.3.4:5678/test_db?interpolateParams=false&maxAllowedPacket=1048576"},
			interpolate: "true", maxAllowedPacket: "0", expMaxAllowedPckt: 1 << 20,
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := makeDatabaseTestConfig(t, tc.db)
			sec := cfg.Raw.Section("database")
			sec.Key("mysql_interpolate_params").SetValue(tc.interpolate)
			sec.Key("mysql_max_allowed_packet").SetValue(tc.maxAllowedPacket)
			dbCfg, err := NewDatabaseConfig(cfg, nil)
			require.NoError(t, err)

			parsed, err := mysql.ParseDSN(dbCfg.ConnectionString)
			require.NoError(t, err)
			assert.Equal(t, "test_db", parsed.DBName)
			assert.Equal(t, "ANSI_QUOTES", parsed.Params["sql_mode"])
			assert.Equal(t, tc.expInterpolate, parsed.InterpolateParams)
			assert.Equal(t, tc.expMaxAllowedPckt, parsed.MaxAllowedPacket)
			assert.LessOrEqual(t, strings.Count(dbCfg.ConnectionString, "interpolateParams="), 1)
			assert.LessOrEqual(t, strings.Count(dbCfg.ConnectionString, "maxAllowedPacket="), 1)
		})
	}

	t.Run("invalid interpolate value fails", func(t *testing.T) {
		cfg := makeDatabaseTestConfig(t, mysqlKeys)
		cfg.Raw.Section("database").Key("mysql_interpolate_params").SetValue("ture")
		_, err := NewDatabaseConfig(cfg, nil)
		require.ErrorContains(t, err, "mysql_interpolate_params")
	})

	t.Run("connection_string bypasses the settings", func(t *testing.T) {
		cfg := makeDatabaseTestConfig(t, mysqlKeys)
		sec := cfg.Raw.Section("database")
		sec.Key("connection_string").SetValue("grafana:secret@tcp(1.2.3.4:5678)/test_db")
		// Shared config values are not validated when the raw DSN is used.
		sec.Key("mysql_interpolate_params").SetValue("ture")
		sec.Key("mysql_max_allowed_packet").SetValue("16MB")
		dbCfg, err := NewDatabaseConfig(cfg, nil)
		require.NoError(t, err)
		assert.Equal(t, "grafana:secret@tcp(1.2.3.4:5678)/test_db", dbCfg.ConnectionString)
	})

	t.Run("url values win over invalid lower-priority settings", func(t *testing.T) {
		cfg := makeDatabaseTestConfig(t, databaseConfigTest{dbURL: "mysql://grafana:secret@1.2.3.4:5678/test_db?interpolateParams=false&maxAllowedPacket=1048576"})
		sec := cfg.Raw.Section("database")
		sec.Key("mysql_interpolate_params").SetValue("ture")
		sec.Key("mysql_max_allowed_packet").SetValue("16MB")
		dbCfg, err := NewDatabaseConfig(cfg, nil)
		require.NoError(t, err)
		parsed, err := mysql.ParseDSN(dbCfg.ConnectionString)
		require.NoError(t, err)
		assert.False(t, parsed.InterpolateParams)
		assert.Equal(t, 1<<20, parsed.MaxAllowedPacket)
	})

	t.Run("invalid packet size fails", func(t *testing.T) {
		for _, v := range []string{"-1", "16MB"} {
			cfg := makeDatabaseTestConfig(t, mysqlKeys)
			cfg.Raw.Section("database").Key("mysql_max_allowed_packet").SetValue(v)
			_, err := NewDatabaseConfig(cfg, nil)
			require.ErrorContains(t, err, "mysql_max_allowed_packet")
		}
	})

	t.Run("ignored for other databases, even when invalid", func(t *testing.T) {
		for _, dbType := range []string{"postgres", "sqlite3"} {
			cfg := makeDatabaseTestConfig(t, databaseConfigTest{dbType: dbType, dbHost: "1.2.3.4:5678"})
			sec := cfg.Raw.Section("database")
			sec.Key("path").SetValue(filepath.Join(t.TempDir(), "grafana.db"))
			sec.Key("mysql_interpolate_params").SetValue("ture")
			sec.Key("mysql_max_allowed_packet").SetValue("16MB")
			dbCfg, err := NewDatabaseConfig(cfg, nil)
			require.NoError(t, err, dbType)
			assert.NotContains(t, dbCfg.ConnectionString, "interpolateParams", dbType)
			assert.NotContains(t, dbCfg.ConnectionString, "maxAllowedPacket", dbType)
		}
	})
}

func TestMySQLDriverOptionsFromCommandLine(t *testing.T) {
	home, err := filepath.Abs("../../..")
	require.NoError(t, err)
	// Check only the shipped defaults: no conf/custom.ini and no inherited GF_DATABASE_* overrides.
	emptyConfig := filepath.Join(t.TempDir(), "empty.ini")
	require.NoError(t, os.WriteFile(emptyConfig, nil, 0o600))
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "GF_DATABASE_") {
			t.Setenv(name, "")
		}
	}
	cfg, err := setting.NewCfgFromArgs(setting.CommandLineArgs{HomePath: home, Config: emptyConfig, Args: []string{
		"cfg:default.database.type=mysql",
		"cfg:default.database.host=1.2.3.4:5678",
		"cfg:default.database.mysql_interpolate_params=true",
		"cfg:default.database.mysql_max_allowed_packet=1048576",
	}})
	require.NoError(t, err)
	dbCfg, err := NewDatabaseConfig(cfg, nil)
	require.NoError(t, err)

	parsed, err := mysql.ParseDSN(dbCfg.ConnectionString)
	require.NoError(t, err)
	assert.True(t, parsed.InterpolateParams)
	assert.Equal(t, 1<<20, parsed.MaxAllowedPacket)
}

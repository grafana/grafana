package sqlstore

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-sql-driver/mysql"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/sqlstore/migrator"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/util"
)

type DatabaseConfig struct {
	Type                        string
	Host                        string
	Name                        string
	User                        string
	Pwd                         string
	Path                        string
	SslMode                     string
	SSLSNI                      string
	CaCertPath                  string
	ClientKeyPath               string
	ClientCertPath              string
	ServerCertName              string
	ConnectionString            string
	IsolationLevel              string
	MaxOpenConn                 int
	MaxIdleConn                 int
	ConnMaxLifetime             int
	CacheMode                   string
	WALEnabled                  bool
	UrlQueryParams              map[string][]string
	MySQLMaxAllowedPacket       *int
	MySQLInterpolateParams      bool
	SkipMigrations              bool
	EnsureDefaultOrgAndUser     bool
	MigrationLock               bool
	MigrationLockAttemptTimeout int
	LogQueries                  bool
	DeleteAutoGenIDs            bool
	// SQLite only
	QueryRetries int
	// SQLite only
	TransactionRetries int
	// MySQL only: sign in with a Microsoft Entra ID access token for the identity
	// configured in [azure] instead of a password. Open engines with OpenEngine.
	AzureEntraAuth bool

	// Set by NewDatabaseConfig when AzureEntraAuth is true.
	azureEntraToken azureEntraTokenFunc
}

var errDatabaseURL = errors.New("invalid database url: check its syntax, and percent-encode special characters in the user name and password")

func NewDatabaseConfig(cfg *setting.Cfg, features featuremgmt.FeatureToggles) (*DatabaseConfig, error) {
	if cfg == nil {
		return nil, errors.New("cfg cannot be nil")
	}

	dbCfg := &DatabaseConfig{}
	if err := dbCfg.readConfig(cfg); err != nil {
		return nil, err
	}

	if err := dbCfg.configureAzureEntraAuth(cfg); err != nil {
		return nil, fmt.Errorf("[database] azure_entra_auth_enabled: %w", err)
	}

	if err := dbCfg.buildConnectionString(cfg, features); err != nil {
		return nil, err
	}

	return dbCfg, nil
}

func (dbCfg *DatabaseConfig) readConfig(cfg *setting.Cfg) error {
	sec := cfg.Raw.Section("database")

	cfgURL := sec.Key("url").String()
	if len(cfgURL) != 0 {
		dbURL, err := url.Parse(cfgURL)
		if err != nil {
			// Parse errors quote the url, or parts of it such as the password,
			// so return a fixed message.
			return errDatabaseURL
		}
		dbCfg.Type = dbURL.Scheme
		dbCfg.Host = dbURL.Host

		pathSplit := strings.Split(dbURL.Path, "/")
		if len(pathSplit) > 1 {
			dbCfg.Name = pathSplit[1]
		}

		userInfo := dbURL.User
		if userInfo != nil {
			dbCfg.User = userInfo.Username()
			dbCfg.Pwd, _ = userInfo.Password()
		}

		dbCfg.UrlQueryParams = dbURL.Query()
	} else {
		dbCfg.Type = sec.Key("type").String()
		dbCfg.Host = sec.Key("host").String()
		if port := sec.Key("port").String(); port != "" {
			dbCfg.Host = dbCfg.Host + ":" + port
		}
		dbCfg.Name = sec.Key("name").String()
		dbCfg.User = sec.Key("user").String()
		dbCfg.ConnectionString = sec.Key("connection_string").String()
		dbCfg.Pwd = sec.Key("password").String()
	}

	dbCfg.MaxOpenConn = sec.Key("max_open_conn").MustInt(0)
	dbCfg.MaxIdleConn = sec.Key("max_idle_conn").MustInt(2)
	dbCfg.ConnMaxLifetime = sec.Key("conn_max_lifetime").MustInt(14400)

	dbCfg.SslMode = sec.Key("ssl_mode").String()
	dbCfg.SSLSNI = sec.Key("ssl_sni").String()
	dbCfg.CaCertPath = sec.Key("ca_cert_path").String()
	dbCfg.ClientKeyPath = sec.Key("client_key_path").String()
	dbCfg.ClientCertPath = sec.Key("client_cert_path").String()
	dbCfg.ServerCertName = sec.Key("server_cert_name").String()
	dbCfg.Path = sec.Key("path").MustString("data/grafana.db")
	dbCfg.IsolationLevel = sec.Key("isolation_level").String()
	// MySQL-only, so a shared config can't break other databases, and unused
	// when a raw connection_string replaces the generated DSN. A url query
	// param takes precedence over its setting, so the setting is not read then.
	_, urlSetsInterpolate := dbCfg.UrlQueryParams["interpolateParams"]
	_, urlSetsMaxAllowedPacket := dbCfg.UrlQueryParams["maxAllowedPacket"]
	if dbCfg.Type == migrator.MySQL && dbCfg.ConnectionString == "" {
		if raw := sec.Key("mysql_interpolate_params").String(); !urlSetsInterpolate && strings.TrimSpace(raw) != "" {
			b, ok := parseINIBool(strings.TrimSpace(raw))
			if !ok {
				return fmt.Errorf("invalid mysql_interpolate_params %q: must be true or false", raw)
			}
			dbCfg.MySQLInterpolateParams = b
		}
		// 0 reads max_allowed_packet from the server.
		if v := strings.TrimSpace(sec.Key("mysql_max_allowed_packet").String()); !urlSetsMaxAllowedPacket && v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 {
				return fmt.Errorf("invalid mysql_max_allowed_packet %q: must be a non-negative number of bytes", v)
			}
			dbCfg.MySQLMaxAllowedPacket = &n
		}
	}

	dbCfg.CacheMode = sec.Key("cache_mode").MustString("private")
	dbCfg.WALEnabled = sec.Key("wal").MustBool(false)
	dbCfg.SkipMigrations = sec.Key("skip_migrations").MustBool()
	dbCfg.EnsureDefaultOrgAndUser = sec.Key("ensure_default_org_and_user").MustBool(true)
	dbCfg.MigrationLock = sec.Key("migration_locking").MustBool(true)
	dbCfg.MigrationLockAttemptTimeout = sec.Key("locking_attempt_timeout_sec").MustInt()

	dbCfg.QueryRetries = sec.Key("query_retries").MustInt()
	dbCfg.TransactionRetries = sec.Key("transaction_retries").MustInt(10)

	dbCfg.LogQueries = sec.Key("log_queries").MustBool(false)
	dbCfg.DeleteAutoGenIDs = sec.Key("delete_auto_gen_ids").MustBool(false)

	dbCfg.AzureEntraAuth = sec.Key("azure_entra_auth_enabled").MustBool(false)

	return nil
}

// configureAzureEntraAuth checks that the configuration can be used with Microsoft Entra
// ID authentication and sets up the token source.
func (dbCfg *DatabaseConfig) configureAzureEntraAuth(cfg *setting.Cfg) error {
	if !dbCfg.AzureEntraAuth {
		return nil
	}

	if dbCfg.Type != migrator.MySQL {
		return fmt.Errorf("only supported with database type %q, not %q", migrator.MySQL, dbCfg.Type)
	}
	if dbCfg.ConnectionString != "" {
		return errors.New("can't be combined with connection_string; use host, name and user")
	}
	if dbCfg.Pwd != "" {
		return errors.New("remove the database password: Grafana signs in with an access token instead")
	}
	// The access token is sent in cleartext, so it must only ever travel over TLS.
	switch dbCfg.SslMode {
	case "true":
	case "skip-verify":
		azureEntraLog.Warn("ssl_mode is skip-verify: the database server's certificate is not verified, so anyone who can intercept the connection can capture the access token. Use ssl_mode = true")
	default:
		return errors.New("requires ssl_mode = true, because the access token is sent as a cleartext password")
	}

	getToken, err := newAzureEntraTokenFunc(cfg.Azure)
	if err != nil {
		return err
	}
	dbCfg.azureEntraToken = getToken
	return nil
}

func (dbCfg *DatabaseConfig) buildConnectionString(cfg *setting.Cfg, features featuremgmt.FeatureToggles) error {
	if dbCfg.ConnectionString != "" {
		return nil
	}

	cnnstr := ""

	switch dbCfg.Type {
	case migrator.MySQL:
		protocol := "tcp"
		if strings.HasPrefix(dbCfg.Host, "/") {
			protocol = "unix"
		}

		cnnstr = fmt.Sprintf("%s:%s@%s(%s)/%s?collation=utf8mb4_unicode_ci&allowNativePasswords=true&clientFoundRows=true&parseTime=true",
			dbCfg.User, dbCfg.Pwd, protocol, dbCfg.Host, dbCfg.Name)

		if dbCfg.SslMode == "true" || dbCfg.SslMode == "skip-verify" {
			tlsCert, err := makeCert(dbCfg)
			if err != nil {
				return err
			}
			if err := mysql.RegisterTLSConfig("custom", tlsCert); err != nil {
				return err
			}

			cnnstr += "&tls=custom"
		}

		if isolation := dbCfg.IsolationLevel; isolation != "" {
			val := url.QueryEscape(fmt.Sprintf("'%s'", isolation))
			cnnstr += fmt.Sprintf("&transaction_isolation=%s", val)
		}

		cnnstr += "&sql_mode=ANSI_QUOTES"
		// Query params of the url form take precedence, so each option is
		// emitted once.
		_, urlSetsInterpolate := dbCfg.UrlQueryParams["interpolateParams"]
		_, urlMaxAllowedPacket := dbCfg.UrlQueryParams["maxAllowedPacket"]
		// interpolateParams sends each parameterized statement as one query
		// instead of prepare, execute and close.
		enableInterpolate := dbCfg.MySQLInterpolateParams && !urlSetsInterpolate
		if enableInterpolate {
			cnnstr += "&interpolateParams=true"
		}
		switch {
		case urlMaxAllowedPacket:
		case dbCfg.MySQLMaxAllowedPacket != nil:
			cnnstr += "&maxAllowedPacket=" + strconv.Itoa(*dbCfg.MySQLMaxAllowedPacket)
		case enableInterpolate:
			// Only when this setting turns interpolation on, so existing url
			// configs keep the driver default.
			// The driver only falls back to prepared statements above its own
			// packet limit (64 MiB by default), and escaping makes interpolated
			// values larger, so without the server's limit a write that fits as
			// a prepared statement could fail with Error 1153.
			cnnstr += "&maxAllowedPacket=0"
		}
		cnnstr += buildExtraConnectionString('&', dbCfg.UrlQueryParams)
	case migrator.Postgres:
		addr, err := util.SplitHostPortDefault(dbCfg.Host, "127.0.0.1", "5432")
		if err != nil {
			return fmt.Errorf("invalid host specifier '%s': %w", dbCfg.Host, err)
		}

		args := []any{dbCfg.User, addr.Host, addr.Port, dbCfg.Name, dbCfg.SslMode, dbCfg.ClientCertPath,
			dbCfg.ClientKeyPath, dbCfg.CaCertPath}

		for i, arg := range args {
			if arg == "" {
				args[i] = "''"
			}
		}
		cnnstr = fmt.Sprintf("user=%s host=%s port=%s dbname=%s sslmode=%s sslcert=%s sslkey=%s sslrootcert=%s", args...)
		if dbCfg.SSLSNI != "" {
			cnnstr += fmt.Sprintf(" sslsni=%s", dbCfg.SSLSNI)
		}
		if dbCfg.Pwd != "" {
			cnnstr += fmt.Sprintf(" password=%s", dbCfg.Pwd)
		}

		cnnstr += buildExtraConnectionString(' ', dbCfg.UrlQueryParams)
	case migrator.SQLite:
		// special case for tests
		if !filepath.IsAbs(dbCfg.Path) {
			dbCfg.Path = filepath.Join(cfg.DataPath, dbCfg.Path)
		}
		if err := os.MkdirAll(path.Dir(dbCfg.Path), 0o750); err != nil {
			return err
		}

		cnnstr = fmt.Sprintf("file:%s?cache=%s&mode=rwc", dbCfg.Path, dbCfg.CacheMode)

		// SQLite keeps the journal mode in the database file, so a database that was once
		// opened with WAL stays in WAL until we ask for something else.
		if dbCfg.WALEnabled {
			cnnstr += "&_journal_mode=WAL"
		} else {
			cnnstr += "&_journal_mode=DELETE"
		}

		cnnstr += buildExtraConnectionString('&', dbCfg.UrlQueryParams)
	default:
		return fmt.Errorf("unknown database type: %s", dbCfg.Type)
	}

	dbCfg.ConnectionString = cnnstr

	return nil
}

func buildExtraConnectionString(sep rune, urlQueryParams map[string][]string) string {
	if urlQueryParams == nil {
		return ""
	}

	var sb strings.Builder
	for key, values := range urlQueryParams {
		for _, value := range values {
			sb.WriteRune(sep)
			sb.WriteString(key)
			sb.WriteRune('=')
			sb.WriteString(value)
		}
	}
	return sb.String()
}

// parseINIBool accepts the same spellings as gopkg.in/ini.v1's Key.Bool.
func parseINIBool(v string) (value, ok bool) {
	switch v {
	case "1", "t", "T", "true", "TRUE", "True", "YES", "yes", "Yes", "y", "ON", "on", "On":
		return true, true
	case "0", "f", "F", "false", "FALSE", "False", "NO", "no", "No", "n", "OFF", "off", "Off":
		return false, true
	}
	return false, false
}

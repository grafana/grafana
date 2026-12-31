#!/usr/bin/env bash
set -euo pipefail

# The migration lock tests switch between the two databases created by devenv.
# Reserve those default names for that package alone.
unset GRAFANA_TEST_DB_NAME
if [[ $PWD == */pkg/services/sqlstore/migrations ]]; then
    exec "$@"
fi

# Base names such as api.test can occur in multiple packages in one shard.
database="grafanaci$$"
cleanup="DROP DATABASE $database"
case ${GRAFANA_TEST_DB:-sqlite3} in
    mysql)
        admin() {
            MYSQL_PWD="${MYSQL_PASSWORD:-rootpass}" mysql --protocol=TCP \
                -h "${MYSQL_HOST:-127.0.0.1}" -P "${MYSQL_PORT:-3306}" -u "${MYSQL_USER:-root}" -e "$1"
        }
        ;;
    postgres)
        # PostgreSQL can still have active sessions after the test process exits.
        cleanup+=" WITH (FORCE)"
        admin() {
            PGPASSWORD="${PGPASSWORD:-grafanatest}" psql -X -w -q -v ON_ERROR_STOP=1 \
                -h "${POSTGRES_HOST:-127.0.0.1}" -p "${POSTGRES_PORT:-5432}" -U grafanatest -d grafanatest -c "$1"
        }
        ;;
    sqlite3) exec "$@" ;;
    *) echo "Unsupported test database: $GRAFANA_TEST_DB" >&2; exit 1 ;;
esac

admin "CREATE DATABASE $database"
trap 'admin "$cleanup"' EXIT
if [[ $GRAFANA_TEST_DB == mysql ]]; then
    admin "GRANT ALL PRIVILEGES ON $database.* TO 'grafana'@'%'"
    # MySQL keeps database-level privileges after DROP DATABASE.
    cleanup="REVOKE ALL PRIVILEGES ON $database.* FROM 'grafana'@'%'; $cleanup"
fi

GRAFANA_TEST_DB_NAME="$database" "$@"

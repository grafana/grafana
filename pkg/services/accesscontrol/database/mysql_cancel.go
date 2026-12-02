package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/VividCortex/mysqlerr"
	"github.com/go-sql-driver/mysql"
)

// The MySQL driver closes the search connection on cancellation. After it has
// returned, any statement still executing with this tag belongs to that
// discarded connection. A pooled connection ID alone could identify other work.
func interruptMySQLPermissionSearch(ctx context.Context, pool *sql.DB, searchPrefix string) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()

	// Look up and interrupt the statement on the same server.
	conn, err := pool.Conn(cleanup)
	if err != nil {
		return err
	}
	defer conn.Close()

	var id uint64
	err = conn.QueryRowContext(cleanup, `SELECT ID FROM information_schema.PROCESSLIST
		WHERE DB = DATABASE() AND ID <> CONNECTION_ID() AND LOCATE(?, INFO) = 1`, searchPrefix).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	_, err = conn.ExecContext(cleanup, fmt.Sprintf("KILL QUERY %d", id))
	if mysqlErr, ok := errors.AsType[*mysql.MySQLError](err); ok && mysqlErr.Number == mysqlerr.ER_NO_SUCH_THREAD {
		// The disconnected search finished between lookup and interruption.
		return nil
	}
	return err
}

# Use the proxy database provider

Use `proxydb` to provide legacy SQL sessions and transactions through the single-tenant database proxy.
The [shared API and SQL driver](../../dbproxy/README.md) live in Grafana's `dbproxy` module.
This package adds the `legacysql.LegacyDatabaseProvider` and xorm interface that legacy stores use.

## Register the driver and open a provider

Create one authenticated proxy connection and bind its SQL driver once during service startup.
Import `client`, `sqldriver`, and `api/dbproxy/v1` from `github.com/grafana/grafana/pkg/storage/dbproxy`.
`proxydb.NewProvider` opens an xorm pool and returns a `legacysql.LegacyDatabaseProvider` plus its engine.
Close the engine before the shared gRPC connection.

```go
conn, err := client.NewConn(target, transportCredentials, tokenExchanger)
if err != nil {
    return err
}
defer conn.Close()

proxyClient := dbproxyv1.NewDatabaseProxyServiceClient(conn)
provider, engine, err := proxydb.NewProvider(sqldriver.New(proxyClient), proxydb.WithEventBus(events))
if err != nil {
    return err
}
defer engine.Close()
```

Pass transport credentials selected for the connection and an `authn.TokenExchanger` to `client.NewConn`.
The exchanger authenticates the caller separately from the transport, and requests a service token for audience `single-tenant-db-proxy` and namespace `*`.
Plaintext transport credentials do not encrypt traffic or verify the server's identity.
`NewProvider` binds the process-wide driver name, `grafana-dbproxy-mysql`. Reuse the provider across consumers; binding another driver returns an error.
`NewProvider` performs no remote query, so connection and authorization failures appear when you query.

The provider uses xorm's MySQL dialect and the proxy SQL driver behind the existing legacy interface.
Existing xorm query code can keep its SQL and scanning behavior.
The driver name and DSN select the SQL parser; they carry no tenant or proxy credentials.

## Attribute each session

Put the current Kubernetes stack namespace and a stable query name on the context.
`WithDbSession` and `WithTransactionalDbSession` check both before any SQL runs, then close their xorm session after the callback.

```go
ctx = request.WithNamespace(ctx, "stacks-123")
ctx = sqldriver.WithQueryName(ctx, "usageinsights.dashboard_stats.list")

helper, err := provider(ctx)
if err != nil {
    return err
}
var dashboards []Dashboard
err = helper.DB.WithDbSession(ctx, func(sess *sqlstore.DBSession) error {
    return sess.SQL("SELECT dashboard_uid FROM dashboard_usage_sums WHERE org_id = ?", int64(1)).Find(&dashboards)
})
```

For direct `GetEngine`, `GetSqlxSession`, or `NewDB` queries, supply both fields with `sqldriver.WithQuery`.
Those direct paths do not add namespace or query name for you.

## Run a transaction

`WithTransactionalDbSession` opens one proxy transaction for the namespace in the context.
Every statement in it uses the context's query name.
The proxy server must implement `Exec` and `Transaction`; older servers return `UNIMPLEMENTED`.

- A callback error rolls the transaction back and is returned unwrapped.
- A commit whose outcome is unknown returns an error that matches `sqldriver.ErrOutcomeUnknown`. The write may have committed: read the state back before acting again. The provider never retries.
- Events queued with `PublishAfterCommit` are published after a successful commit to the bus from `WithEventBus`. Without a bus they are dropped.
- `SELECT ... FOR UPDATE` is unsupported. Use conditional updates and check the affected rows instead.

`InTransaction`, and sessions started inside a context that already carries a transaction, are unsupported.
That transaction could belong to another database.

## Handle stream limits

`Ping` is unsupported.
For direct `database/sql` iteration, check `Rows.Err()` after reading rows; a late stream error means the result is incomplete.
Closing rows early cancels the stream and does not confirm complete results.
Close any extra pools created with `engine.NewDB()` before closing the engine and shared gRPC connection.

The provider is opt-in; this package does not change current consumer wiring.
For standalone `database/sql` usage, follow the [SQL driver guide](../../dbproxy/sql-driver.md) and the [write contract](../../dbproxy/write-contract.md).

## Verify migration status against a real proxy

Use a local proxy backed by disposable MySQL with two stack schemas. In one schema, create `unifiedstorage_migration_log (migration_id VARCHAR(255), success BOOLEAN)` and insert `('librarypanels migration', TRUE)`. In the other schema, omit the table. Configure the proxy to route both stacks and use a test access token authorized for both.

Set `FOLDER_COUNTS_TEST_PROXY_ADDRESS`, `FOLDER_COUNTS_TEST_PROXY_TOKEN`, `FOLDER_COUNTS_TEST_MIGRATED_STACK`, and `FOLDER_COUNTS_TEST_MISSING_LOG_STACK`, then run:

```sh
go test -count=1 ./pkg/storage/legacysql/proxydb -run '^TestMigrationStatusThroughRealProxy$'
```

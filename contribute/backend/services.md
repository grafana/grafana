# Services

A Grafana _service_ encapsulates and exposes application logic to the rest of the application through a set of related operations.

Grafana uses [Wire](https://github.com/google/wire), which is a code generation tool that automates connecting components using [dependency injection](https://en.wikipedia.org/wiki/Dependency_injection). Wire represents dependencies between components as function parameters, which encourages explicit initialization instead of global variables.

Even though the services in Grafana do different things, they share a number of patterns. To better understand how a service works, let's build one from scratch!

Before a service can start communicating with the rest of Grafana, it needs to be registered with Wire. Refer to the `ProvideService` factory method in the following service example and note how it's being referenced in the shared provider set below.

When you run Wire, it inspects the parameters of `ProvideService` and makes sure that all its dependencies have been wired up and initialized properly.

**Service example:**

```go
package example

// Service service is the service responsible for X, Y and Z.
type Service struct {
    logger   log.Logger
    cfg      *setting.Cfg
    sqlStore db.DB
}

// ProvideService provides Service as dependency for other services.
func ProvideService(cfg *setting.Cfg, sqlStore db.DB) (*Service, error) {
    s := &Service{
        logger:     log.New("service"),
        cfg:        cfg,
        sqlStore:   sqlStore,
    }

    if s.IsDisabled() {
        // skip certain initialization logic
        return s, nil
    }

    if err := s.init(); err != nil {
        return nil, err
    }

    return s, nil
}

func (s *Service) init() error {
    // additional initialization logic...
    return nil
}

// IsDisabled returns true if the service is disabled.
//
// Satisfies the registry.CanBeDisabled interface that guarantees
// that Run() isn't called if the service is disabled.
func (s *Service) IsDisabled() bool {
	return !s.cfg.IsServiceEnabled()
}

// Run runs the service in the background.
//
// Satisfies the registry.BackgroundService interface which
// guarantees that the service can be registered as a background service.
func (s *Service) Run(ctx context.Context) error {
    // background service logic...
    <-ctx.Done()
    return ctx.Err()
}
```

Add the provider to the appropriate [shared Wire set](/pkg/server/bootstrap/wire/sets.go).
For example, to make it available to both the server and CLI, add it to `Basic`.

```go
var Basic = wire.NewSet(
    // Other providers...
    example.ProvideService,
)
```

## Background services

A background service runs in the background of the lifecycle between Grafana startup and shutdown. To run your service in the background, it must satisfy the `registry.BackgroundService` interface. Pass it through to the `NewBackgroundServiceRegistry` call in the [ProvideBackgroundServiceRegistry](/pkg/registry/backgroundsvcs/background_services.go) function to register it.

For an example of the `Run` method, see the previous example.

## Disabled services

If you want to guarantee that a background service is not run by Grafana when certain criteria are met, or if a service is disabled, your service must satisfy the `registry.CanBeDisabled` interface. When the `service.IsDisabled` method returns `true`, Grafana won't call the `service.Run` method.

If you want to run certain initialization code whether service is disabled or not, you need to handle this in the service factory method.

For an example of the `IsDisabled` method and custom initialization code when the service is disabled, see the previous implementation code.

## Run Wire (generate code)

Run `make gen-go` to generate the OSS injectors in `pkg/server/bootstrap/wire` and `pkg/server`.
When a shared set changes, run `make gen-go` in the Enterprise checkout as well.

Wire reuses Go's current cached type information for dependencies. It loads source for injector packages, Wire itself, packages importing Wire, and their importers so provider sets remain available for analysis. Cache misses are checked from source without compiling dependencies; generation failures retry with all dependency source to support function aliases and preserve diagnostics. Go validates the cached type information against the current sources and build configuration on every run.

Wire uses Go's type checker for name resolution and skips the parser's deprecated object resolution pass. It retains comments only in files importing Wire, where injector documentation may be copied into generated code. Generated files are written only when their contents change, preserving timestamps on repeated runs.

Package loading already parses files and type-checks independent packages concurrently. Its CPU worker limit is initialized from [`GOMAXPROCS`](https://pkg.go.dev/runtime#GOMAXPROCS) when Wire starts. Generation uses the Go runtime's default unless you set `GOMAXPROCS` explicitly:

```bash
GOMAXPROCS=4 make gen-go
```

Choose the count using timings on your machine. More workers can add scheduling and allocation contention, so the fastest setting depends on the hardware and workload.

## OSS vs. Enterprise

Grafana OSS and Grafana Enterprise share code and dependencies. Grafana Enterprise overrides or extends certain OSS services.

Define OSS bindings in [wireext/oss.go](/pkg/server/wireext/oss.go) and Enterprise
bindings in `grafana-enterprise/pkg/wire/providers.go`. To extend a background
service, inject an interface into [ProvideBackgroundServiceRegistry](/pkg/registry/backgroundsvcs/background_services.go)
and bind it to the appropriate implementation in each edition.

## Methods

Any public method of a service should take `context.Context` as its first argument. If the method calls the bus, it will propagate other services or the database context, if possible.

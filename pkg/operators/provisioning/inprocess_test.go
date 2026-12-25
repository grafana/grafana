package provisioning

import (
	"context"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/grafana/dskit/services"
	"github.com/grafana/grafana-app-sdk/resourcebus"
	sdknats "github.com/grafana/grafana-app-sdk/resourcebus/nats"
	natsserver "github.com/nats-io/nats-server/v2/server"
	natsclient "github.com/nats-io/nats.go"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	clientrest "k8s.io/client-go/rest"

	apisprovisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/connection"
	"github.com/grafana/grafana/apps/provisioning/pkg/generated/clientset/versioned"
	"github.com/grafana/grafana/pkg/infra/nats"
	"github.com/grafana/grafana/pkg/infra/tracing"
	"github.com/grafana/grafana/pkg/operators/inprocess"
	"github.com/grafana/grafana/pkg/operators/runner"
	provisioningapis "github.com/grafana/grafana/pkg/registry/apis/provisioning"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/controller"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/informer"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/jobs"
	keysapi "github.com/grafana/grafana/pkg/services/apiserver/keys"
	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/storage/unified/resourcewatch"
)

const testTimeout = 10 * time.Second

func TestProvisioningServices(t *testing.T) {
	type service interface {
		IsDisabled() bool
		ServiceName() string
	}
	host := func(cfg *setting.Cfg, builder *provisioningapis.APIBuilder) ServerHost {
		reg := prometheus.NewRegistry()
		return ProvideServerHost(cfg, builder, reg, nil, provisioningapis.ProvideInformerMetrics(reg))
	}
	provide := map[string]func(cfg *setting.Cfg, builder *provisioningapis.APIBuilder) service{
		provisioningapis.RepositoryControllerServiceName: func(cfg *setting.Cfg, builder *provisioningapis.APIBuilder) service {
			return ProvideRepositoryControllerService(host(cfg, builder), nil, nil, tracing.NewNoopTracerService())
		},
		provisioningapis.ConnectionControllerServiceName: func(cfg *setting.Cfg, builder *provisioningapis.APIBuilder) service {
			return ProvideConnectionControllerService(host(cfg, builder), nil, tracing.NewNoopTracerService())
		},
		provisioningapis.JobQueueServiceName: func(cfg *setting.Cfg, builder *provisioningapis.APIBuilder) service {
			return ProvideJobQueueService(host(cfg, builder), nil, tracing.NewNoopTracerService(), nil, nil)
		},
		provisioningapis.JobsServiceName: func(cfg *setting.Cfg, builder *provisioningapis.APIBuilder) service {
			return ProvideJobsService(host(cfg, builder), tracing.NewNoopTracerService())
		},
	}

	for name, provide := range provide {
		t.Run(name, func(t *testing.T) {
			// The background service manager orders services by module name;
			// any other name would start the operator after Core.
			svc := provide(setting.NewCfg(), &provisioningapis.APIBuilder{})
			require.Equal(t, name, svc.ServiceName())
			require.False(t, svc.IsDisabled())

			require.True(t, provide(setting.NewCfg(), nil).IsDisabled(), "must be disabled without the provisioning API")
			require.True(t, provide(&setting.Cfg{DisableControllers: true}, &provisioningapis.APIBuilder{}).IsDisabled(), "must be disabled with the controllers")
		})
	}
}

func TestProvisioningSettingsComeFromTheServerConfig(t *testing.T) {
	t.Run("repository settings keep the server defaults", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.ProvisioningMinSyncInterval = 10 * time.Second
		cfg.ProvisioningAllowImageRendering = true
		cfg.ProvisioningMaxIncrementalChanges = 15

		require.Equal(t, RepositorySettings{
			AllowImageRendering:           true,
			MaxIncrementalChanges:         15,
			ParallelOperations:            10,
			MinSyncInterval:               10 * time.Second,
			WebhookSecretRotationInterval: defaultWebhookSecretRotationInterval,
		}, serverRepositorySettings(cfg))

		cfg.ProvisioningWebhookSecretRotationInterval = time.Hour
		require.Equal(t, time.Hour, serverRepositorySettings(cfg).WebhookSecretRotationInterval)
	})

	t.Run("job queue polls on job_poll_interval", func(t *testing.T) {
		cfg := setting.NewCfg()
		require.Equal(t, setting.ProvisioningJobPollIntervalDefault, serverJobQueueConfig(cfg).JobInterval)

		cfg.ProvisioningJobPollInterval = time.Minute
		cfg.ProvisioningAllowImageRendering = true
		got := serverJobQueueConfig(cfg)
		require.Equal(t, time.Minute, got.JobInterval)
		require.True(t, got.AllowImageRendering)
		require.Equal(t, jobs.ClaimExpiry/3, got.LeaseRenewalInterval)
	})

	t.Run("jobs clean history only when it is recorded through the API", func(t *testing.T) {
		cfg := setting.NewCfg()
		cfg.ProvisioningHistoryExpiration = time.Hour
		api := newFakeProvisioningAPI(t, nil)
		api.history = nil
		h := newTestServerHost(api)
		h.cfg = cfg
		require.Equal(t, JobsSettings{ClaimExpiry: jobs.ClaimExpiry, HistoryExpiration: time.Hour}, h.jobsSettings())

		h.api = newFakeProvisioningAPI(t, nil)
		require.Equal(t, JobsSettings{ClaimExpiry: jobs.ClaimExpiry}, h.jobsSettings(), "Loki-backed history stores no HistoricJobs to clean")
	})

	t.Run("history expiration", func(t *testing.T) {
		cfg := setting.NewCfg()
		require.Equal(t, setting.ProvisioningHistoryExpirationDefault, serverHistoryExpiration(cfg))

		cfg.ProvisioningHistoryExpiration = time.Hour
		require.Equal(t, time.Hour, serverHistoryExpiration(cfg))
	})

	t.Run("controller resync", func(t *testing.T) {
		cfg := setting.NewCfg()
		require.Equal(t, setting.ProvisioningControllerResyncIntervalDefault, serverControllerSettings(cfg).Resync)

		cfg.ProvisioningControllerResyncInterval = 5 * time.Minute
		require.Equal(t, 5*time.Minute, serverControllerSettings(cfg).Resync)
	})
}

func TestConnectionControllerService_Run(t *testing.T) {
	t.Run("runs the standalone connection operator on the loopback config", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			api := &fakeConnectionsAPI{listed: make(chan string, 1)}
			loopbackReady := make(chan struct{})
			svc := newTestConnectionControllerService(t, func(ctx context.Context) (*clientrest.Config, error) {
				select {
				case <-loopbackReady:
					return &clientrest.Config{Host: "https://loopback", Transport: api}, nil
				case <-ctx.Done():
					return nil, context.Cause(ctx)
				}
			})

			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()
			require.Empty(t, api.listed, "operator started before the provisioning API was served")

			close(loopbackReady)
			synctest.Wait()
			require.Equal(t, "loopback", <-api.listed, "the controller must read connections through the loopback config")

			svc.StopAsync()
			require.NoError(t, <-runErr)
			require.Equal(t, services.Terminated, svc.State())
		})
	})

	t.Run("stops cleanly before the provisioning API is served", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			svc := newTestConnectionControllerService(t, func(ctx context.Context) (*clientrest.Config, error) {
				<-ctx.Done()
				return nil, context.Cause(ctx)
			})

			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()

			svc.StopAsync()
			require.NoError(t, <-runErr)
			require.Equal(t, services.Terminated, svc.State())
		})
	})
}

func TestConnectionControllerSDKBusPilot(t *testing.T) {
	for _, tc := range []struct {
		name       string
		withKeys   bool
		keysError  error
		projection string
	}{
		{name: "no keys lister", projection: "full"},
		{name: "keys", withKeys: true, projection: "keys"},
		{name: "keys unsupported", withKeys: true, keysError: keysapi.ErrUnsupported, projection: "full"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				reg := prometheus.NewRegistry()
				api := &fakeConnectionsAPI{listed: make(chan string, 1), read: make(chan string, 1)}
				subscriber := &connectionPilotSubscriber{
					messages: make(chan func(context.Context, resourcebus.Event), 1),
					ready:    make(chan struct{}),
				}
				var keys sdkPilotKeysLister
				keys.err = tc.keysError
				if tc.projection == "keys" {
					keys.items = []keysapi.Key{{Namespace: "listed-namespace", Name: "listed-connection", ResourceVersion: "1"}}
				}
				const resync = time.Minute
				const listedConnectionPath = "/apis/provisioning.grafana.app/v0alpha1/namespaces/listed-namespace/connections/listed-connection"
				config := &clientrest.Config{Host: "https://loopback", Transport: api}
				client, err := versioned.NewForConfig(config)
				require.NoError(t, err)
				_, freshness := informer.NewControllerMetrics(reg).Get()
				deps := controller.ConnectionControllerDeps{
					Deps:              controller.Deps{Client: client, Registry: reg, Tracer: tracing.NewNoopTracerService()},
					Informer:          controller.Informer{FreshnessMetrics: freshness, ResyncInterval: resync},
					ConnectionFactory: connection.NewMockFactory(t),
				}
				if tc.withKeys {
					deps.Keys = &keys
				}
				provisioning := &ProvisioningRunner{
					Runtime:             &runner.Runtime{Registerer: reg, Options: runner.Options{Workers: 1}},
					provisioningRESTCfg: config,
				}
				ctx, cancel := context.WithCancel(t.Context())
				done := make(chan error, 1)
				go func() { done <- runSDKConnectionController(ctx, provisioning, deps, subscriber, func() {}) }()
				defer func() {
					cancel()
					require.NoError(t, <-done)
				}()
				synctest.Wait()
				require.Empty(t, api.listed, "LIST must wait for subscription readiness")
				require.Zero(t, keys.calls.Load(), "keys LIST must wait for subscription readiness")
				require.Len(t, subscriber.messages, 1)
				handler := <-subscriber.messages
				require.Equal(t, apisprovisioning.ConnectionResourceInfo.GroupVersionResource(), subscriber.gvr)
				require.Empty(t, subscriber.namespace)

				close(subscriber.ready)
				synctest.Wait()
				if tc.withKeys {
					require.EqualValues(t, 1, keys.calls.Load())
				}
				if tc.projection == "full" {
					require.Len(t, api.listed, 1, "fallback LIST must use the operator API client")
					require.Equal(t, "loopback", <-api.listed)
				} else {
					require.Empty(t, api.listed, "supported projection must use the host's keys lister")
					require.Len(t, api.read, 1, "the listed key must start reconciliation before any live event")
					require.Equal(t, listedConnectionPath, <-api.read)
				}

				handler(ctx, resourcebus.Event{
					Verb: resourcebus.VerbAdded, Namespace: "default", Name: "connection",
					ResourceVersion: strconv.FormatInt(time.Now().Add(-time.Second).UnixMicro(), 10),
				})
				synctest.Wait()
				require.Len(t, api.read, 1, "the live event must start reconciliation")
				require.Equal(t, "connection", path.Base(<-api.read))
				require.Empty(t, api.listed, "the live event did not need another LIST")

				if tc.projection == "keys" {
					// The SDK jitters the scheduled LIST by up to ten percent.
					time.Sleep(resync + resync/10)
					synctest.Wait()
					require.EqualValues(t, 2, keys.calls.Load(), "periodic recovery uses keys too")
					require.Empty(t, api.listed)
					require.Len(t, api.read, 1, "the scheduled LIST must reconcile the listed key again")
					require.Equal(t, listedConnectionPath, <-api.read)
				}
			})
		})
	}
}

func TestConnectionControllerSDKBusPilotListsAfterSubscriptionDenial(t *testing.T) {
	conn := connectConnectionPilotBroker(t, startConnectionPilotBroker(t, &natsserver.Permissions{
		Subscribe: &natsserver.SubjectPermission{Deny: []string{">"}},
	}))
	bus, err := sdknats.NewSubscriber(conn, resourcewatch.Subject, func(string, []byte) (resourcebus.Event, error) {
		return resourcebus.Event{}, nil
	})
	require.NoError(t, err)
	api := &fakeConnectionsAPI{listed: make(chan string, 1)}
	ready, done := runConnectionPilotTest(t, api, bus, 100*time.Millisecond)
	receive(t, ready, done)
	require.Len(t, api.listed, 1, "the initial LIST must complete before readiness")
	<-api.listed
	require.Equal(t, "loopback", receive(t, api.listed, done), "LISTs continue after the denial")
}

func TestConnectionRecoveryIgnoresDenialFromDiscardedSubscription(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		initial := &connectionPilotAttempt{}
		discarded := &connectionPilotAttempt{}
		healthy := &connectionPilotAttempt{}
		var initialDenial func(error)
		var attempts int
		bus := connectionPilotSubscribeFunc(func(config resourcebus.SubscribeConfig) resourcebus.Subscription {
			attempts++
			switch attempts {
			case 1:
				initialDenial = config.OnTerminalError
				return initial
			case 2:
				discarded.waitReady = func() error {
					// A reconnect denial ends this subscription before WaitReady observes it.
					config.OnTerminalError(natsclient.ErrPermissionViolation)
					return context.Canceled
				}
				return discarded
			default:
				return healthy
			}
		})
		reconnected := make(chan struct{}, 1)
		recovery := connectionRecoverySubscriber{bus}
		sub, err := recovery.Subscribe(t.Context(), apisprovisioning.ConnectionResourceInfo.GroupVersionResource(), "",
			func(context.Context, resourcebus.Event) {},
			resourcebus.WithOnReconnect(func() { reconnected <- struct{}{} }))
		require.NoError(t, err)
		defer func() { require.NoError(t, sub.Close()) }()
		require.NoError(t, sub.WaitReady(t.Context()))
		initialDenial(natsclient.ErrPermissionViolation)

		select {
		case <-reconnected:
		case <-time.After(15 * time.Second):
			t.Fatal("the healthy replacement never became active")
		}
		synctest.Wait()
		require.True(t, discarded.closed.Load())
		require.False(t, healthy.closed.Load(), "a discarded subscription's denial must not close its replacement")
	})
}

type connectionPilotSubscribeFunc func(resourcebus.SubscribeConfig) resourcebus.Subscription

func (f connectionPilotSubscribeFunc) Subscribe(_ context.Context, _ schema.GroupVersionResource, _ string,
	_ func(context.Context, resourcebus.Event), opts ...resourcebus.SubscribeOption) (resourcebus.Subscription, error) {
	return f(resourcebus.NewSubscribeConfig(opts...)), nil
}

type connectionPilotAttempt struct {
	waitReady func() error
	closed    atomic.Bool
}

func (s *connectionPilotAttempt) WaitReady(context.Context) error {
	if s.waitReady != nil {
		return s.waitReady()
	}
	return nil
}

func (s *connectionPilotAttempt) Close() error {
	s.closed.Store(true)
	return nil
}

func TestConnectionControllerSDKBusPilotRecoversAfterReconnectDenial(t *testing.T) {
	t.Run("scheduled LIST during denial", func(t *testing.T) {
		testConnectionPilotReconnectDenial(t, true)
	})
	t.Run("catch-up LIST and live delivery after access returns", func(t *testing.T) {
		testConnectionPilotReconnectDenial(t, false)
	})
}

func testConnectionPilotReconnectDenial(t *testing.T, expectWhileDenied bool) {
	t.Helper()
	allowed := startConnectionPilotBroker(t, nil)
	denied := startConnectionPilotBroker(t, &natsserver.Permissions{Subscribe: &natsserver.SubjectPermission{Deny: []string{">"}}})
	conn := connectConnectionPilotBroker(t, allowed)
	failures := make(chan error, 1)
	bus, err := sdknats.NewSubscriber(conn, resourcewatch.Subject, func(_ string, data []byte) (resourcebus.Event, error) {
		return resourcebus.Event{Verb: resourcebus.VerbAdded, Namespace: "default", Name: string(data), ResourceVersion: "4"}, nil
	}, sdknats.WithSubscriptionErrorHandler(func(err error) {
		select {
		case failures <- err:
		default:
		}
	}))
	require.NoError(t, err)
	replacementErrors := make(chan error, 1)
	api := &fakeConnectionsAPI{listed: make(chan string, 1), read: make(chan string, 1)}
	// Keep scheduled LISTs outside the catch-up test window.
	resync := time.Hour
	if expectWhileDenied {
		resync = 100 * time.Millisecond
	}
	ready, done := runConnectionPilotTest(t, api, connectionPilotReadinessRecorder{bus, replacementErrors}, resync)
	receive(t, ready, done)
	subject := resourcewatch.Subject(apisprovisioning.ConnectionResourceInfo.GroupVersionResource(), "default")
	require.NoError(t, conn.Publish(subject, []byte("before-reconnect")))
	require.Equal(t, "before-reconnect", path.Base(receive(t, api.read, done)))

	require.NoError(t, conn.SetServerPool([]string{denied.ClientURL()}))
	require.NoError(t, conn.ForceReconnect())
	require.ErrorIs(t, receive(t, failures, done), natsclient.ErrPermissionViolation)

	// Storage gains a Connection while the subscription is denied. The worker
	// can only discover it from a LIST because we never publish a notification.
	list := `{"apiVersion":"provisioning.grafana.app/v0alpha1","kind":"ConnectionList","metadata":{"resourceVersion":"3"},"items":[
		{"apiVersion":"provisioning.grafana.app/v0alpha1","kind":"Connection","metadata":{"namespace":"default","name":"missed-during-denial","resourceVersion":"3"}}
	]}`
	api.listBody.Store(&list)
	if expectWhileDenied {
		require.Equal(t, "missed-during-denial", path.Base(receive(t, api.read, done)), "a scheduled LIST reconciles while access is denied")
		require.Equal(t, denied.ClientURL(), conn.ConnectedUrl())
		return
	}

	// Keep the denied broker in place until it has also rejected a fresh SUB.
	require.ErrorIs(t, receive(t, replacementErrors, done), natsclient.ErrPermissionViolation)
	require.NoError(t, conn.SetServerPool([]string{allowed.ClientURL()}))
	require.NoError(t, conn.ForceReconnect())
	require.Equal(t, "missed-during-denial", path.Base(receive(t, api.read, done)), "restoring access triggers a catch-up LIST")
	require.NoError(t, conn.Publish(subject, []byte("after-reconnect")))
	require.Equal(t, "after-reconnect", path.Base(receive(t, api.read, done)))
}

type connectionPilotReadinessRecorder struct {
	resourcebus.Subscriber
	errors chan<- error
}

func (s connectionPilotReadinessRecorder) Subscribe(ctx context.Context, gvr schema.GroupVersionResource, namespace string,
	handler func(context.Context, resourcebus.Event), opts ...resourcebus.SubscribeOption) (resourcebus.Subscription, error) {
	sub, err := s.Subscriber.Subscribe(ctx, gvr, namespace, handler, opts...)
	if err != nil {
		return nil, err
	}
	return connectionPilotRecordedSubscription{sub, s.errors}, nil
}

type connectionPilotRecordedSubscription struct {
	resourcebus.Subscription
	errors chan<- error
}

func (s connectionPilotRecordedSubscription) WaitReady(ctx context.Context) error {
	err := s.Subscription.WaitReady(ctx)
	if err != nil {
		select {
		case s.errors <- err:
		default:
		}
	}
	return err
}

func startConnectionPilotBroker(t *testing.T, permissions *natsserver.Permissions) *natsserver.Server {
	t.Helper()
	broker, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: -1, NoLog: true, NoSigs: true,
		Users: []*natsserver.User{{Username: "grafana", Password: "test", Permissions: permissions}},
	})
	require.NoError(t, err)
	go broker.Start()
	t.Cleanup(broker.Shutdown)
	require.True(t, broker.ReadyForConnections(testTimeout))
	return broker
}

func connectConnectionPilotBroker(t *testing.T, broker *natsserver.Server) *natsclient.Conn {
	t.Helper()
	conn, err := natsclient.Connect(broker.ClientURL(), natsclient.UserInfo("grafana", "test"), natsclient.PermissionErrOnSubscribe(true))
	require.NoError(t, err)
	t.Cleanup(conn.Close)
	return conn
}

func runConnectionPilotTest(t *testing.T, api *fakeConnectionsAPI, bus resourcebus.Subscriber, resync time.Duration) (<-chan struct{}, <-chan error) {
	t.Helper()
	config := &clientrest.Config{Host: "https://loopback", Transport: api}
	client, err := versioned.NewForConfig(config)
	require.NoError(t, err)
	reg := prometheus.NewRegistry()
	deps := controller.ConnectionControllerDeps{
		Deps:              controller.Deps{Client: client, Registry: reg, Tracer: tracing.NewNoopTracerService()},
		Informer:          controller.Informer{ResyncInterval: resync},
		ConnectionFactory: connection.NewMockFactory(t),
	}
	r := &ProvisioningRunner{
		Runtime:             &runner.Runtime{Registerer: reg, Options: runner.Options{Workers: 1}},
		provisioningRESTCfg: config,
	}
	ctx, cancel := context.WithCancel(t.Context())
	ready, stopped := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		defer close(stopped)
		done <- runSDKConnectionController(ctx, r, deps, bus, func() { close(ready) })
	}()
	t.Cleanup(func() { cancel(); <-stopped })
	return ready, done
}

func TestConnectionControllerSelectsInformerFromSDKFlag(t *testing.T) {
	for _, tc := range []struct {
		name string
		flag bool
	}{
		{name: "sdk", flag: true},
		{name: "legacy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			featuremgmt.WithFlagValues(t, map[string]any{featuremgmt.FlagAppPlatformSdkNatsInformers: tc.flag})
			broker := startConnectionPilotBroker(t, nil)
			source := &connectionSelectionSubscriber{
				conn: connectConnectionPilotBroker(t, broker), selected: make(chan string, 2),
			}
			api := &fakeConnectionsAPI{listed: make(chan string, 1)}
			config := &clientrest.Config{Host: "https://loopback", Transport: api}
			client, err := versioned.NewForConfig(config)
			require.NoError(t, err)
			r := &ProvisioningRunner{
				Runtime:            &runner.Runtime{Subscriber: source, Registerer: prometheus.NewRegistry(), Tracer: tracing.NewNoopTracerService(), Options: runner.Options{Workers: 1}},
				provisioningClient: client, provisioningRESTCfg: config, connectionFactory: connection.NewMockFactory(t),
				keysLister: func(schema.GroupVersionResource) keysapi.Lister { return nil },
			}
			ctx, cancel := context.WithCancel(t.Context())
			ready, stopped := make(chan struct{}), make(chan struct{})
			done := make(chan error, 1)
			go func() {
				defer close(stopped)
				done <- runConnectionController(ctx, r, func() { close(ready) })
			}()
			t.Cleanup(func() { cancel(); <-stopped })
			receive(t, ready, done)
			require.Equal(t, tc.name, receive(t, source.selected, done))
			require.Empty(t, source.selected)
			if tc.flag {
				subject := resourcewatch.Subject(apisprovisioning.ConnectionResourceInfo.GroupVersionResource(), "default")
				subs, err := broker.Subsz(&natsserver.SubszOptions{Subscriptions: true, Test: subject})
				require.NoError(t, err)
				require.Len(t, subs.Subs, 1)
				require.Equal(t, "provisioning-informer", subs.Subs[0].Queue, "SDK and legacy workers must share one queue during rollout")
			}
		})
	}
}

type connectionSelectionSubscriber struct {
	nats.Subscriber
	conn     *natsclient.Conn
	selected chan string
}

func (*connectionSelectionSubscriber) Enabled() bool { return true }

func (s *connectionSelectionSubscriber) Connection(context.Context) (*natsclient.Conn, error) {
	s.selected <- "sdk"
	return s.conn, nil
}

func (s *connectionSelectionSubscriber) Subscribe(context.Context, string, nats.MessageHandler, ...nats.SubscribeOption) (nats.Subscription, error) {
	s.selected <- "legacy"
	return connectionSelectionSubscription{}, nil
}

type connectionSelectionSubscription struct{}

func (connectionSelectionSubscription) WaitReady(context.Context) error { return nil }
func (connectionSelectionSubscription) Unsubscribe() error              { return nil }

type sdkPilotKeysLister struct {
	calls atomic.Int64
	err   error
	items []keysapi.Key
}

func (l *sdkPilotKeysLister) ListKeys(context.Context) (int64, iter.Seq2[keysapi.Key, error]) {
	l.calls.Add(1)
	return 1, func(yield func(keysapi.Key, error) bool) {
		if l.err != nil {
			yield(keysapi.Key{}, l.err)
			return
		}
		for _, key := range l.items {
			if !yield(key, nil) {
				return
			}
		}
	}
}

type connectionPilotSubscriber struct {
	messages  chan func(context.Context, resourcebus.Event)
	ready     chan struct{}
	gvr       schema.GroupVersionResource
	namespace string
}

func (s *connectionPilotSubscriber) Subscribe(_ context.Context, gvr schema.GroupVersionResource, namespace string,
	handler func(context.Context, resourcebus.Event), _ ...resourcebus.SubscribeOption) (resourcebus.Subscription, error) {
	s.gvr, s.namespace = gvr, namespace
	s.messages <- handler
	return s, nil
}

func (s *connectionPilotSubscriber) WaitReady(ctx context.Context) error {
	select {
	case <-s.ready:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (*connectionPilotSubscriber) Close() error { return nil }

func newTestConnectionControllerService(t *testing.T, awaitStart func(context.Context) (*clientrest.Config, error)) *inprocess.Service {
	t.Helper()
	reg := prometheus.NewRegistry()
	op := NewConnectionOperator(
		WithConnectionFactory(connection.NewMockFactory(t)),
		WithKeysLister(func(gvr schema.GroupVersionResource) keysapi.Lister {
			return keysapi.NewHTTPLister(nil, gvr)
		}),
		WithInformerMetrics(informer.NewControllerMetrics(reg)),
	)
	return runInProcess(setting.NewCfg(), reg, provisioningapis.ConnectionControllerServiceName, op, awaitStart, inprocess.Options{Tracer: tracing.NewNoopTracerService()})
}

// fakeConnectionsAPI records LIST requests and holds watches open until cancelled.
type fakeConnectionsAPI struct {
	listed   chan string
	read     chan string
	listBody atomic.Pointer[string]
}

func (f *fakeConnectionsAPI) RoundTrip(req *http.Request) (*http.Response, error) {
	if f.read != nil && path.Base(req.URL.Path) != "connections" {
		select {
		case f.read <- req.URL.Path:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
		return &http.Response{
			StatusCode: http.StatusNotFound,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"apiVersion":"v1","kind":"Status","status":"Failure","reason":"NotFound","code":404}`)),
			Request:    req,
		}, nil
	}
	select {
	case f.listed <- req.URL.Host:
	default:
	}
	if req.URL.Query().Get("watch") == "true" {
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	body := `{"apiVersion":"provisioning.grafana.app/v0alpha1","kind":"ConnectionList","metadata":{"resourceVersion":"1"},"items":[]}`
	if list := f.listBody.Load(); list != nil {
		body = *list
	}
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}, nil
}

func TestJobsService_Run(t *testing.T) {
	t.Run("cleans expired jobs and historic jobs once the provisioning API is served", func(t *testing.T) {
		deleted := make(chan string, 1)
		api := startFakeJobsAPI(t, func(w http.ResponseWriter, r *http.Request) {
			deleted <- r.PathValue("name")
			writeJSON(t, w, metav1.Status{Status: metav1.StatusSuccess})
		})

		awaitStart, publish := loopbackGate()
		done := runService(t, newTestJobsService(t, awaitStart, false))

		publish(&clientrest.Config{Host: api.URL, BearerToken: "loopback-token"})
		assert.Contains(t, receive(t, api.selectors, done), jobs.LabelJobClaim+"<")
		assert.Equal(t, "expired", receive(t, deleted, done))
	})

	t.Run("cleans historic jobs only when job history is recorded through the API", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			lokiHistory bool
		}{{"API history", false}, {"Loki history", true}} {
			t.Run(tc.name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					api := &fakeJobsTransport{}
					awaitStart, publish := loopbackGate()
					svc := newTestJobsService(t, awaitStart, tc.lokiHistory)
					runErr := make(chan error, 1)
					go func() { runErr <- svc.Run(t.Context()) }()

					publish(&clientrest.Config{Host: "https://loopback", Transport: api})
					synctest.Wait()
					require.True(t, api.listed("jobs"), "expired-job cleanup must run")
					require.Equal(t, !tc.lokiHistory, api.listed("historicjobs"))

					svc.StopAsync()
					require.NoError(t, <-runErr)
				})
			})
		}
	})

	t.Run("waits for history cleanup before stopping", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			api := &fakeJobsTransport{holdHistory: make(chan struct{})}
			awaitStart, publish := loopbackGate()
			svc := newTestJobsService(t, awaitStart, false)
			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			publish(&clientrest.Config{Host: "https://loopback", Transport: api})
			synctest.Wait()

			svc.StopAsync()
			// Past the standalone shutdown timeout, which must not apply in-process.
			time.Sleep(time.Minute)
			select {
			case err := <-runErr:
				t.Fatalf("stopped while history cleanup was still running: %v", err)
			default:
			}

			close(api.holdHistory)
			require.NoError(t, <-runErr)
		})
	})

	t.Run("shutdown cancels an in-flight delete", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			sdkEnabled bool
		}{
			{name: "API server informer"},
			{name: "SDK informer", sdkEnabled: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				featuremgmt.WithFlagValues(t, map[string]any{featuremgmt.FlagAppPlatformSdkNatsInformers: tc.sdkEnabled})

				inFlight := make(chan struct{})
				aborted := make(chan struct{})
				api := startFakeJobsAPI(t, func(w http.ResponseWriter, r *http.Request) {
					// The server only notices the client going away once the body is consumed.
					_, err := io.Copy(io.Discard, r.Body)
					assert.NoError(t, err)
					close(inFlight)
					select {
					case <-r.Context().Done():
						close(aborted)
					case <-t.Context().Done():
					}
				})

				awaitStart, publish := loopbackGate()
				svc := newTestJobsService(t, awaitStart, false)
				done := runService(t, svc)
				publish(&clientrest.Config{Host: api.URL, BearerToken: "loopback-token"})

				receive(t, inFlight, done)
				svc.StopAsync()
				require.NoError(t, waitForRun(t, done))
				receive(t, aborted, nil)
			})
		}
	})

	t.Run("stops cleanly before the provisioning API is served", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			awaitStart, _ := loopbackGate()
			svc := newTestJobsService(t, awaitStart, false)
			runErr := make(chan error, 1)
			go func() { runErr <- svc.Run(t.Context()) }()
			synctest.Wait()

			svc.StopAsync()
			require.NoError(t, <-runErr)
			require.Equal(t, services.Terminated, svc.State())
		})
	})
}

// newTestJobsService hosts the jobs operator as the server does, keeping
// history for an hour unless lokiHistory says job history is recorded in Loki.
func newTestJobsService(t *testing.T, awaitStart func(context.Context) (*clientrest.Config, error), lokiHistory bool) *inprocess.Service {
	api := newFakeProvisioningAPI(t, awaitStart)
	if !lokiHistory {
		api.history = nil
	}
	h := newTestServerHost(api)
	h.cfg.ProvisioningHistoryExpiration = time.Hour
	return h.jobs(inprocess.Options{}).Service
}

// loopbackGate stands in for the provisioning API's post-start hook: the
// returned awaitStart blocks until publish hands it the loopback config.
func loopbackGate() (func(context.Context) (*clientrest.Config, error), func(*clientrest.Config)) {
	ready := make(chan *clientrest.Config, 1)
	awaitStart := func(ctx context.Context) (*clientrest.Config, error) {
		select {
		case cfg := <-ready:
			return cfg, nil
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		}
	}
	return awaitStart, func(cfg *clientrest.Config) { ready <- cfg }
}

// runService starts Run in the background and returns its result channel.
// Stopping the service is registered as a cleanup, so a failing test still
// stops it before the fake API server is closed.
func runService(t *testing.T, svc *inprocess.Service) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- svc.Run(t.Context()) }()
	t.Cleanup(func() {
		svc.StopAsync()
		_ = svc.AwaitTerminated(context.WithoutCancel(t.Context()))
	})
	return done
}

// startFakeAPI serves mux and fails the test on any request it does not route.
func startFakeAPI(t *testing.T, mux *http.ServeMux) *httptest.Server {
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		w.WriteHeader(http.StatusNotFound)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

type fakeJobsAPI struct {
	*httptest.Server
	// selectors receives the label selector of the first expired-job list.
	selectors <-chan string
}

// startFakeJobsAPI serves no jobs and one expired and one fresh HistoricJob,
// holds watches open, and hands historic-job deletes to onDelete. Blocking
// handlers must also return on t.Context() so that closing the server cannot
// hang.
func startFakeJobsAPI(t *testing.T, onDelete http.HandlerFunc) fakeJobsAPI {
	historicJob := func(name string, age time.Duration) apisprovisioning.HistoricJob {
		return apisprovisioning.HistoricJob{ObjectMeta: metav1.ObjectMeta{
			Namespace:         "ns",
			Name:              name,
			CreationTimestamp: metav1.NewTime(time.Now().Add(-age)),
		}}
	}

	mux := http.NewServeMux()
	api := fakeJobsAPI{selectors: serveExpiredJobs(t, mux)}
	serveList(t, mux, "historicjobs", apisprovisioning.HistoricJobList{
		TypeMeta: metav1.TypeMeta{APIVersion: apisprovisioning.SchemeGroupVersion.String(), Kind: "HistoricJobList"},
		ListMeta: metav1.ListMeta{ResourceVersion: "1"},
		Items:    []apisprovisioning.HistoricJob{historicJob("expired", 2*time.Hour), historicJob("fresh", time.Minute)},
	})
	mux.HandleFunc("DELETE /apis/provisioning.grafana.app/v0alpha1/namespaces/ns/historicjobs/{name}", onDelete)
	api.Server = startFakeAPI(t, mux)
	return api
}

// fakeJobsTransport serves empty job and historic-job lists, rejects streaming
// lists, holds watches open, and records which resources it served a list for,
// so a rejected streaming list does not count as the informer's initial list. When
// holdHistory is set, the historic-job watch ignores cancellation until it is
// closed, like a history pass that is still running.
type fakeJobsTransport struct {
	holdHistory chan struct{}
	mu          sync.Mutex
	resources   map[string]bool
}

func (f *fakeJobsTransport) listed(resource string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.resources[resource]
}

func (f *fakeJobsTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resource := path.Base(req.URL.Path)
	query := req.URL.Query()
	if query.Get("sendInitialEvents") == "true" {
		return jsonResponse(req, http.StatusBadRequest, `{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"BadRequest","code":400}`), nil
	}
	if query.Get("watch") == "true" {
		if f.holdHistory != nil && resource == "historicjobs" {
			<-f.holdHistory
		}
		resp := jsonResponse(req, http.StatusOK, "")
		resp.Body = watchBody{req.Context()}
		return resp, nil
	}

	f.mu.Lock()
	if f.resources == nil {
		f.resources = map[string]bool{}
	}
	f.resources[resource] = true
	f.mu.Unlock()
	body := `{"apiVersion":"provisioning.grafana.app/v0alpha1","kind":"JobList","metadata":{"resourceVersion":"1"},"items":[]}`
	if resource == "historicjobs" {
		body = `{"apiVersion":"provisioning.grafana.app/v0alpha1","kind":"HistoricJobList","metadata":{"resourceVersion":"1"},"items":[]}`
	}
	return jsonResponse(req, http.StatusOK, body), nil
}

func jsonResponse(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    req,
	}
}

// watchBody is a watch stream without events that ends cleanly once the
// request is cancelled. A failed watch would go through client-go's global error
// backoff, whose last-error time is ahead of a synctest bubble's clock.
type watchBody struct{ ctx context.Context }

func (b watchBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, io.EOF
}

func (watchBody) Close() error { return nil }

// serveExpiredJobs serves no jobs to the expired-job cleanup and returns a
// channel that receives the label selector of its first list.
func serveExpiredJobs(t *testing.T, mux *http.ServeMux) <-chan string {
	selectors := make(chan string, 1)
	mux.HandleFunc("GET /apis/provisioning.grafana.app/v0alpha1/jobs", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer loopback-token", r.Header.Get("Authorization"))
		select {
		case selectors <- r.URL.Query().Get("labelSelector"):
		default:
		}
		writeJSON(t, w, apisprovisioning.JobList{
			TypeMeta: metav1.TypeMeta{APIVersion: apisprovisioning.SchemeGroupVersion.String(), Kind: "JobList"},
		})
	})
	return selectors
}

// receive waits for a value on ch. It fails if Run returns first (when done is
// non-nil) or the deadline passes.
func receive[T any](t *testing.T, ch <-chan T, done <-chan error) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case err := <-done:
		t.Fatalf("Run returned before the expected event: %v", err)
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for the expected event")
	}
	var zero T
	return zero
}

func waitForRun(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for Run to return")
		return nil
	}
}

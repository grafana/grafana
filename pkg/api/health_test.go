package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db/dbtest"
	"github.com/grafana/grafana/pkg/infra/localcache"
	"github.com/grafana/grafana/pkg/infra/serverready"
	"github.com/grafana/grafana/pkg/services/apiserver"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/web"
)

func TestHealthAPI_Version(t *testing.T) {
	m, _ := setupHealthAPITestEnvironment(t, func(cfg *setting.Cfg) {
		cfg.BuildVersion = "7.4.0"
		cfg.BuildCommit = "59906ab1bf"
	})

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)

	require.Equal(t, 200, rec.Code)
	expectedBody := `
		{
			"database": "ok",
			"version": "7.4.0",
			"commit": "59906ab1bf"
		}
	`
	require.JSONEq(t, expectedBody, rec.Body.String())
}

func TestHealthAPI_VersionEnterprise(t *testing.T) {
	m, _ := setupHealthAPITestEnvironment(t, func(cfg *setting.Cfg) {
		cfg.BuildVersion = "7.4.0"
		cfg.EnterpriseBuildCommit = "22206ab1be"
		cfg.BuildCommit = "59906ab1bf"
	})

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)

	require.Equal(t, 200, rec.Code)
	expectedBody := `
		{
			"database": "ok",
			"enterpriseCommit": "22206ab1be",
			"version": "7.4.0",
			"commit": "59906ab1bf"
		}
	`
	require.JSONEq(t, expectedBody, rec.Body.String())
}

func TestHealthAPI_AnonymousHideVersion(t *testing.T) {
	m, hs := setupHealthAPITestEnvironment(t)
	hs.Cfg.Anonymous.HideVersion = true

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)

	require.Equal(t, 200, rec.Code)
	expectedBody := `
		{
			"database": "ok"
		}
	`
	require.JSONEq(t, expectedBody, rec.Body.String())
}

func TestHealthAPI_DatabaseHealthy(t *testing.T) {
	const cacheKey = "db-healthy"

	m, hs := setupHealthAPITestEnvironment(t)
	hs.Cfg.Anonymous.HideVersion = true

	healthy, found := hs.CacheService.Get(cacheKey)
	require.False(t, found)
	require.Nil(t, healthy)

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)

	require.Equal(t, 200, rec.Code)
	expectedBody := `
		{
			"database": "ok"
		}
	`
	require.JSONEq(t, expectedBody, rec.Body.String())

	healthy, found = hs.CacheService.Get(cacheKey)
	require.True(t, found)
	require.True(t, healthy.(bool))
}

func TestHealthAPI_DatabaseUnhealthy(t *testing.T) {
	const cacheKey = "db-healthy"

	m, hs := setupHealthAPITestEnvironment(t)
	hs.Cfg.Anonymous.HideVersion = true
	hs.SQLStore.(*dbtest.FakeDB).ExpectedError = errors.New("bad")

	healthy, found := hs.CacheService.Get(cacheKey)
	require.False(t, found)
	require.Nil(t, healthy)

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)

	require.Equal(t, 503, rec.Code)
	expectedBody := `
		{
			"database": "failing"
		}
	`
	require.JSONEq(t, expectedBody, rec.Body.String())

	healthy, found = hs.CacheService.Get(cacheKey)
	require.True(t, found)
	require.False(t, healthy.(bool))
}

func TestHealthAPI_DatabaseHealthCached(t *testing.T) {
	const cacheKey = "db-healthy"

	m, hs := setupHealthAPITestEnvironment(t)
	hs.Cfg.Anonymous.HideVersion = true

	// Mock unhealthy database in cache.
	hs.CacheService.Set(cacheKey, false, 5*time.Minute)

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)

	require.Equal(t, 503, rec.Code)
	expectedBody := `
		{
			"database": "failing"
		}
	`
	require.JSONEq(t, expectedBody, rec.Body.String())

	// Purge cache and redo request.
	hs.CacheService.Delete(cacheKey)
	rec = httptest.NewRecorder()
	m.ServeHTTP(rec, req)

	require.Equal(t, 200, rec.Code)
	expectedBody = `
		{
			"database": "ok"
		}
	`
	require.JSONEq(t, expectedBody, rec.Body.String())

	healthy, found := hs.CacheService.Get(cacheKey)
	require.True(t, found)
	require.True(t, healthy.(bool))
}

func TestHealthAPI_APIServerReadiness(t *testing.T) {
	m, hs := setupHealthAPITestEnvironment(t)
	hs.Cfg.Anonymous.HideVersion = true
	provider := &healthRestConfigProvider{}
	hs.clientConfigProvider = provider

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
	require.JSONEq(t, `{"database":"ok","apiserver":"not ready"}`, rec.Body.String())

	provider.ready.Store(true)
	rec = httptest.NewRecorder()
	m.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.JSONEq(t, `{"database":"ok"}`, rec.Body.String())
}

func TestHTTPServerWaitForReadiness(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, hs := setupHealthAPITestEnvironment(t)
		hs.serverReady = serverready.ProvideService()
		provider := &healthRestConfigProvider{}
		hs.clientConfigProvider = provider
		hs.CacheService.Set("db-healthy", false, time.Minute)

		ready := make(chan error, 1)
		go func() { ready <- hs.serverReady.Wait(t.Context()) }()
		checkerDone := make(chan struct{})
		go func() {
			hs.waitForReadiness(t.Context())
			close(checkerDone)
		}()
		synctest.Wait()
		require.Empty(t, ready)

		hs.CacheService.Set("db-healthy", true, time.Minute)
		time.Sleep(time.Second)
		synctest.Wait()
		require.Empty(t, ready)

		provider.ready.Store(true)
		time.Sleep(time.Second)
		require.NoError(t, <-ready)
		<-checkerDone

		provider.ready.Store(false)
		require.NoError(t, hs.serverReady.Wait(t.Context()))
	})
}

func TestHTTPServerWaitForReadinessCancellation(t *testing.T) {
	for _, tt := range []struct {
		name            string
		alreadyCanceled bool
	}{
		{name: "waiting"},
		{name: "before checking", alreadyCanceled: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, hs := setupHealthAPITestEnvironment(t)
				hs.serverReady = serverready.ProvideService()
				hs.CacheService.Set("db-healthy", tt.alreadyCanceled, time.Minute)
				ctx, cancel := context.WithCancel(t.Context())
				if tt.alreadyCanceled {
					cancel()
				}

				waitCtx, cancelWait := context.WithCancel(t.Context())
				defer cancelWait()
				ready := make(chan error, 1)
				go func() { ready <- hs.serverReady.Wait(waitCtx) }()
				checkerDone := make(chan struct{})
				go func() {
					hs.waitForReadiness(ctx)
					close(checkerDone)
				}()
				synctest.Wait()
				cancel()
				<-checkerDone
				synctest.Wait()
				require.Empty(t, ready)
			})
		})
	}
}

type healthRestConfigProvider struct {
	apiserver.DirectRestConfigProvider
	ready atomic.Bool
}

func (p *healthRestConfigProvider) IsReady() bool { return p.ready.Load() }

func setupHealthAPITestEnvironment(t *testing.T, cbs ...func(*setting.Cfg)) (*web.Mux, *HTTPServer) {
	t.Helper()

	m := web.New()
	cfg := setting.NewCfg()
	for _, cb := range cbs {
		cb(cfg)
	}
	hs := &HTTPServer{
		CacheService: localcache.New(5*time.Minute, 0),
		Cfg:          cfg,
		SQLStore:     dbtest.NewFakeDB(),
	}

	m.Get("/api/health", hs.apiHealthHandler)
	return m, hs
}

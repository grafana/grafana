package api

import (
	"context"
	"time"

	"github.com/grafana/grafana/pkg/infra/db"
)

func (hs *HTTPServer) healthStatus(ctx context.Context) (healthResponse, bool) {
	data := healthResponse{Database: "ok"}
	if !hs.Cfg.Anonymous.HideVersion {
		data.Version = hs.Cfg.BuildVersion
		data.Commit = hs.Cfg.BuildCommit
		if hs.Cfg.EnterpriseBuildCommit != "NA" && hs.Cfg.EnterpriseBuildCommit != "" {
			data.EnterpriseCommit = hs.Cfg.EnterpriseBuildCommit
		}
	}

	healthy := true
	if !hs.databaseHealthy(ctx) {
		data.Database = "failing"
		healthy = false
	}
	if hs.clientConfigProvider != nil && !hs.clientConfigProvider.IsReady() {
		data.APIServer = "not ready"
		healthy = false
	}
	return data, healthy
}

func (hs *HTTPServer) waitForReadiness(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		if _, healthy := hs.healthStatus(ctx); healthy {
			if ctx.Err() == nil {
				hs.serverReady.SetReady()
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (hs *HTTPServer) databaseHealthy(ctx context.Context) bool {
	const cacheKey = "db-healthy"

	if cached, found := hs.CacheService.Get(cacheKey); found {
		return cached.(bool)
	}

	err := hs.SQLStore.WithDbSession(ctx, func(session *db.Session) error {
		_, err := session.Query("SELECT 1")
		return err
	})
	healthy := err == nil

	hs.CacheService.Set(cacheKey, healthy, time.Second*5)
	return healthy
}

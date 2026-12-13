package provisioning

import (
	"context"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"

	authlib "github.com/grafana/authlib/types"
	"github.com/grafana/grafana/apps/provisioning/pkg/apis/auth"
	provisioning "github.com/grafana/grafana/apps/provisioning/pkg/apis/provisioning/v0alpha1"
	"github.com/grafana/grafana/apps/provisioning/pkg/repository"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/converge/authz"
	"github.com/grafana/grafana/pkg/registry/apis/provisioning/resources"
)

// stubDecider allows every change.
type stubDecider struct{}

func (stubDecider) Decide(_ context.Context, _ authlib.AuthInfo, cs authz.ChangeSet) (authz.Decision, error) {
	d := authz.Decision{Results: make(map[string]authz.ChangeResult, len(cs.Changes))}
	for _, c := range cs.Changes {
		d.Results[c.ID] = authz.ChangeResult{Allowed: true}
	}
	return d, nil
}

func TestFilesAuthorizerProvider_ChangeSetShadow(t *testing.T) {
	cfg := newTestRepo("my-repo", "default")
	changeSets := &filesChangeSetShadow{authorizer: stubDecider{}, metrics: resources.NewChangeSetShadowMetrics(nil), timeout: resources.DefaultChangeSetShadowTimeout}

	for name, value := range changeSetAuthzFlagValues {
		t.Run(name, func(t *testing.T) {
			withChangeSetAuthzFlag(t, value)
			access := auth.NewMockAccessChecker(t)
			fallback := auth.NewMockAccessChecker(t)
			readWriter := repository.NewMockReaderWriter(t)
			readWriter.EXPECT().Config().Return(cfg).Maybe()
			clients := resources.NewMockResourceClients(t)
			folders := resources.NewFolderManager(readWriter, &mockDynamic{}, resources.NewEmptyFolderTree(), resources.FolderKind)
			p := &filesAuthorizerProvider{access: access, fallback: fallback, changeSets: changeSets}

			got := p.FilesAuthorizer(t.Context(), cfg, readWriter, clients, folders)

			existing := resources.NewFilesAuthorizer(cfg, readWriter, access, fallback, clients, folders)
			if value == "shadow" {
				assert.NotEqual(t, existing, got, "the existing authorizer with the change set shadow")
				return
			}
			assert.Equal(t, existing, got)
		})
	}
}

func TestNewFilesChangeSetShadow(t *testing.T) {
	t.Run("without an access client there is no change set authorizer", func(t *testing.T) {
		assert.Nil(t, newFilesChangeSetShadow(APIServerDeps{}))
	})

	t.Run("each version registers its own collectors on the shared registry", func(t *testing.T) {
		registry := prometheus.NewRegistry()
		for _, version := range []string{"v0alpha1", "v1beta1"} {
			changeSets := newFilesChangeSetShadow(APIServerDeps{
				GroupVersion: schema.GroupVersion{Group: provisioning.GROUP, Version: version},
				AccessClient: authlib.FixedAccessClient(true),
				Registry:     registry,
			})
			require.NotNil(t, changeSets)
			assert.NotNil(t, changeSets.authorizer)
			assert.NotNil(t, changeSets.metrics)
			assert.Equal(t, resources.DefaultChangeSetShadowTimeout, changeSets.timeout)
		}
	})
}

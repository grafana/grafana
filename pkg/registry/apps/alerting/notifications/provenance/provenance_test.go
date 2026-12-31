package provenance

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	model "github.com/grafana/grafana/apps/alerting/notifications/pkg/apis/alertingnotifications/v1beta1"
	"github.com/grafana/grafana/pkg/apimachinery/utils"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
)

func TestSetAnnotations(t *testing.T) {
	t.Run("known manager sets manager annotations and derives the provenance", func(t *testing.T) {
		obj := &model.TimeInterval{}
		terraform := utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: "tf-id"}

		prov := SetAnnotations(obj, terraform)

		assert.Equal(t, ngmodels.ProvenanceAPI, prov)
		assert.Equal(t, string(ngmodels.ProvenanceAPI), obj.GetProvenanceStatus())
		meta, err := utils.MetaAccessor(obj)
		require.NoError(t, err)
		got, ok := meta.GetManagerProperties()
		require.True(t, ok)
		assert.Equal(t, terraform, got)
	})

	t.Run("unknown manager sets no provenance and no manager annotations", func(t *testing.T) {
		obj := &model.TimeInterval{}

		prov := SetAnnotations(obj, utils.ManagerProperties{})

		assert.Equal(t, ngmodels.ProvenanceNone, prov)
		assert.Empty(t, obj.GetProvenanceStatus())
		assert.NotContains(t, obj.GetAnnotations(), utils.AnnoKeyManagerKind)
	})
}

func TestFromAnnotations(t *testing.T) {
	t.Run("manager annotations win", func(t *testing.T) {
		obj := &model.TimeInterval{}
		terraform := utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: "tf-id"}
		SetAnnotations(obj, terraform)

		manager, err := FromAnnotations(obj)

		require.NoError(t, err)
		assert.Equal(t, terraform, manager)
	})

	t.Run("falls back to the provenance annotation", func(t *testing.T) {
		obj := &model.TimeInterval{}
		obj.SetProvenanceStatus(string(ngmodels.ProvenanceFile))

		manager, err := FromAnnotations(obj)

		require.NoError(t, err)
		assert.Equal(t, ngmodels.ProvenanceToManagerProperties(ngmodels.ProvenanceFile), manager)
	})

	t.Run("no annotations means no manager", func(t *testing.T) {
		manager, err := FromAnnotations(&model.TimeInterval{})

		require.NoError(t, err)
		assert.Equal(t, utils.ManagerProperties{}, manager)
	})

	t.Run("none from v12 means no manager", func(t *testing.T) {
		obj := &model.TimeInterval{}
		obj.SetProvenanceStatus("none")

		manager, err := FromAnnotations(obj)

		require.NoError(t, err)
		assert.Equal(t, utils.ManagerProperties{}, manager)
	})

	t.Run("none from v12 does not conflict with manager annotations", func(t *testing.T) {
		obj := &model.TimeInterval{}
		terraform := utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: "tf-id"}
		SetAnnotations(obj, terraform)
		obj.SetProvenanceStatus("none")

		manager, err := FromAnnotations(obj)

		require.NoError(t, err)
		assert.Equal(t, terraform, manager)
	})

	t.Run("rejects a provenance annotation that disagrees with the manager", func(t *testing.T) {
		obj := &model.TimeInterval{}
		SetAnnotations(obj, utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: "tf-id"})
		obj.SetProvenanceStatus(string(ngmodels.ProvenanceFile))

		_, err := FromAnnotations(obj)

		require.ErrorContains(t, err, "inconsistent")
	})

	t.Run("rejects a manager identity with a missing or unrecognized kind", func(t *testing.T) {
		for name, annotations := range map[string]map[string]string{
			"missing kind":      {utils.AnnoKeyManagerIdentity: "some-id"},
			"unrecognized kind": {utils.AnnoKeyManagerIdentity: "some-id", utils.AnnoKeyManagerKind: "bogus"},
		} {
			t.Run(name, func(t *testing.T) {
				obj := &model.TimeInterval{}
				obj.SetAnnotations(annotations)

				_, err := FromAnnotations(obj)

				require.ErrorContains(t, err, "manager kind")
			})
		}
	})

	t.Run("limits the manager identity to the stored column size", func(t *testing.T) {
		for name, tc := range map[string]struct {
			identity string
			wantErr  bool
		}{
			"at the limit":                       {strings.Repeat("a", ngmodels.ManagerIdentityMaxLength), false},
			"multi-byte characters at the limit": {strings.Repeat("é", ngmodels.ManagerIdentityMaxLength), false},
			"over the limit":                     {strings.Repeat("a", ngmodels.ManagerIdentityMaxLength+1), true},
		} {
			t.Run(name, func(t *testing.T) {
				obj := &model.TimeInterval{}
				manager := utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: tc.identity}
				SetAnnotations(obj, manager)

				got, err := FromAnnotations(obj)

				if tc.wantErr {
					require.ErrorContains(t, err, "at most 190 characters")
					return
				}
				require.NoError(t, err)
				assert.Equal(t, manager, got)
			})
		}
	})

	t.Run("rejects an unknown provenance", func(t *testing.T) {
		obj := &model.TimeInterval{}
		obj.SetProvenanceStatus("bogus")

		_, err := FromAnnotations(obj)

		require.Error(t, err)
	})
}

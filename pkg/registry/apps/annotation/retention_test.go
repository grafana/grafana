package annotation

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/ini.v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apiserver/pkg/endpoints/request"

	"github.com/grafana/grafana/pkg/setting"
)

func TestRetentionSettingsMaxCount(t *testing.T) {
	limits := func(api, dashboard int64) RetentionSettings {
		return RetentionSettings{
			API:       setting.AnnotationCleanupSettings{MaxCount: api},
			Dashboard: setting.AnnotationCleanupSettings{MaxCount: dashboard},
		}
	}

	assert.Equal(t, int64(500), limits(400, 100).MaxCount())
	assert.Zero(t, limits(0, 100).MaxCount(), "API annotations without a limit lift it")
	assert.Zero(t, limits(400, 0).MaxCount(), "dashboard annotations without a limit lift it")
}

type fakeSettingsLister struct {
	file      *ini.File
	namespace string
}

func (f *fakeSettingsLister) ListAsIni(ctx context.Context, _ metav1.LabelSelector) (*ini.File, error) {
	f.namespace, _ = request.NamespaceFrom(ctx)
	return f.file, nil
}

func TestSettingsServiceRetentionProvider(t *testing.T) {
	t.Run("reads the namespace's settings", func(t *testing.T) {
		file, err := ini.Load([]byte(`
[annotations.api]
max_annotations_to_keep = 400

[annotations.dashboard]
max_annotations_to_keep = 100
max_age = 30d
`))
		require.NoError(t, err)
		lister := &fakeSettingsLister{file: file}

		got, err := NewSettingsServiceRetentionProvider(lister).GetRetentionSettings(t.Context(), "stacks-1")
		require.NoError(t, err)
		assert.Equal(t, "stacks-1", lister.namespace)
		assert.Equal(t, int64(500), got.MaxCount())
		assert.Equal(t, 30*24*time.Hour, got.Dashboard.MaxAge)
	})

	t.Run("no settings means no limit", func(t *testing.T) {
		got, err := NewSettingsServiceRetentionProvider(&fakeSettingsLister{}).GetRetentionSettings(t.Context(), "stacks-1")
		require.NoError(t, err)
		assert.Zero(t, got.MaxCount())
	})
}

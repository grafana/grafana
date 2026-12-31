package annotationsimpl

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/annotations"
	"github.com/grafana/grafana/pkg/services/sqlstore"
	"github.com/grafana/grafana/pkg/setting"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationAnnotationCleanUp(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	fakeSQL := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore

	tests := []struct {
		name                    string
		createAnnotationsNum    int
		createOldAnnotationsNum int

		cleanupSettings               annotations.CleanupSettings
		alertAnnotationCount          int64
		annotationCleanupJobBatchSize int
		dashboardAnnotationCount      int64
		APIAnnotationCount            int64
		affectedAnnotations           int64
	}{
		{
			name:                          "default settings should not delete any annotations",
			createAnnotationsNum:          21,
			createOldAnnotationsNum:       6,
			annotationCleanupJobBatchSize: 1,
			cleanupSettings:               settingsFn(0, 0),
			alertAnnotationCount:          7,
			dashboardAnnotationCount:      7,
			APIAnnotationCount:            7,
			affectedAnnotations:           0,
		},
		{
			name:                          "should remove annotations created before cut off point",
			createAnnotationsNum:          21,
			createOldAnnotationsNum:       6,
			annotationCleanupJobBatchSize: 1,
			cleanupSettings:               settingsFn(time.Hour*48, 0),
			alertAnnotationCount:          5,
			dashboardAnnotationCount:      5,
			APIAnnotationCount:            5,
			affectedAnnotations:           6,
		},
		{
			name:                          "should only keep three annotations",
			createAnnotationsNum:          15,
			createOldAnnotationsNum:       6,
			annotationCleanupJobBatchSize: 1,
			cleanupSettings:               settingsFn(0, 3),
			alertAnnotationCount:          3,
			dashboardAnnotationCount:      3,
			APIAnnotationCount:            3,
			affectedAnnotations:           6,
		},
		{
			name:                          "running the max count delete again should not remove any annotations",
			createAnnotationsNum:          9,
			createOldAnnotationsNum:       6,
			annotationCleanupJobBatchSize: 1,
			cleanupSettings:               settingsFn(0, 3),
			alertAnnotationCount:          3,
			dashboardAnnotationCount:      3,
			APIAnnotationCount:            3,
			affectedAnnotations:           0,
		},
		{
			name:                          "should not fail if batch size is larger than SQLITE_MAX_VARIABLE_NUMBER for SQLite >= 3.32.0",
			createAnnotationsNum:          40003,
			createOldAnnotationsNum:       0,
			annotationCleanupJobBatchSize: 32767,
			cleanupSettings:               settingsFn(0, 1),
			alertAnnotationCount:          1,
			dashboardAnnotationCount:      1,
			APIAnnotationCount:            1,
			affectedAnnotations:           40000,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			createTestAnnotations(t, fakeSQL, test.createAnnotationsNum, test.createOldAnnotationsNum)
			assertAnnotationCount(t, fakeSQL, "", int64(test.createAnnotationsNum))
			assertAnnotationTagCount(t, fakeSQL, 2*int64(test.createAnnotationsNum))

			t.Cleanup(func() {
				err := fakeSQL.WithDbSession(context.WithoutCancel(t.Context()), func(session *db.Session) error {
					_, deleteAnnotationErr := session.Exec("DELETE FROM annotation WHERE true")
					_, deleteAnnotationTagErr := session.Exec("DELETE FROM annotation_tag WHERE true")
					return errors.Join(deleteAnnotationErr, deleteAnnotationTagErr)
				})
				assert.NoError(t, err)
			})

			cfg := setting.NewCfg()
			cfg.AnnotationCleanupJobBatchSize = int64(test.annotationCleanupJobBatchSize)
			cleaner := ProvideCleanupService(fakeSQL, cfg)
			affectedAnnotations, affectedAnnotationTags, err := cleaner.Run(t.Context(), test.cleanupSettings)
			require.NoError(t, err)

			assert.Equal(t, test.affectedAnnotations, affectedAnnotations)
			assert.Equal(t, test.affectedAnnotations*2, affectedAnnotationTags)

			assertAnnotationCount(t, fakeSQL, alertAnnotationType, test.alertAnnotationCount)
			assertAnnotationCount(t, fakeSQL, dashboardAnnotationType, test.dashboardAnnotationCount)
			assertAnnotationCount(t, fakeSQL, apiAnnotationType, test.APIAnnotationCount)

			// we create two records in annotation_tag for each sample annotation
			expectedAnnotationTagCount := (test.alertAnnotationCount +
				test.dashboardAnnotationCount +
				test.APIAnnotationCount) * 2
			assertAnnotationTagCount(t, fakeSQL, expectedAnnotationTagCount)
		})
	}
}

func TestIntegrationOldAnnotationsAreDeletedFirst(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	fakeSQL := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore

	t.Cleanup(func() {
		err := fakeSQL.WithDbSession(context.WithoutCancel(t.Context()), func(session *db.Session) error {
			_, err := session.Exec("DELETE FROM annotation WHERE true")
			return err
		})
		assert.NoError(t, err)
	})

	// create some test annotations
	a := annotations.Item{
		DashboardID: 1, //nolint:staticcheck // Exercise legacy field compatibility.
		OrgID:       1,
		UserID:      1,
		PanelID:     1,
		AlertID:     10,
		Text:        "",
		Created:     time.Now().AddDate(-10, 0, -10).UnixNano() / int64(time.Millisecond),
	}

	err := fakeSQL.WithDbSession(t.Context(), func(sess *db.Session) error {
		_, err := sess.Insert(a)
		require.NoError(t, err, "cannot insert annotation")
		_, err = sess.Insert(a)
		require.NoError(t, err, "cannot insert annotation")

		a.AlertID = 20
		_, err = sess.Insert(a)
		require.NoError(t, err, "cannot insert annotation")

		// run the clean up task to keep one annotation.
		cfg := setting.NewCfg()
		cfg.AnnotationCleanupJobBatchSize = 1
		cleaner := NewXormStore(cfg, log.New("annotation.test"), fakeSQL, nil, nil, prometheus.NewRegistry())
		_, err = cleaner.CleanAnnotations(t.Context(), setting.AnnotationCleanupSettings{MaxCount: 1}, alertAnnotationType)
		require.NoError(t, err)

		// assert that the last annotations were kept
		countNew, err := sess.Where("alert_id = 20").Count(&annotations.Item{})
		require.NoError(t, err)
		require.Equal(t, int64(1), countNew, "the last annotations should be kept")

		countOld, err := sess.Where("alert_id = 10").Count(&annotations.Item{})
		require.NoError(t, err)
		require.Equal(t, int64(0), countOld, "the two first annotations should have been deleted")

		return nil
	})
	require.NoError(t, err)
}

func TestIntegrationMaxAgeCleanup(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	const day = 24 * time.Hour
	settings := annotations.CleanupSettings{
		Alerting: setting.AnnotationCleanupSettings{MaxAge: 2 * day},
		API:      setting.AnnotationCleanupSettings{MaxAge: 15 * day},
		// Dashboard has no max age, so its annotations are kept.
	}

	for _, tc := range []struct {
		batchSize int64
		deleted   int64
		kept      []int64
	}{
		// One new annotation is a full batch with nothing expired, so 4, 6 and 7 are left for a later run.
		{batchSize: 1, deleted: 1, kept: []int64{1, 3, 4, 5, 6, 7}},
		{batchSize: 2, deleted: 4, kept: []int64{1, 3, 5}},
		{batchSize: 100, deleted: 4, kept: []int64{1, 3, 5}},
	} {
		t.Run("batch size "+strconv.FormatInt(tc.batchSize, 10), func(t *testing.T) {
			store := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
			// IDs and ages are deliberately not in the same order.
			insertAnnotations(t, store,
				annotations.Item{ID: 1, DashboardID: 1, Created: createdAgo(10 * day)}, //nolint:staticcheck // Exercise legacy field compatibility.
				annotations.Item{ID: 2, AlertID: 10, Created: createdAgo(10 * day)},
				annotations.Item{ID: 3, AlertID: 10, Created: createdAgo(time.Hour)},
				annotations.Item{ID: 4, AlertID: 10, Created: createdAgo(20 * day)},
				annotations.Item{ID: 5, Created: createdAgo(10 * day)},
				annotations.Item{ID: 6, Created: createdAgo(20 * day)},
				annotations.Item{ID: 7, AlertID: 10, Created: createdAgo(3 * day)},
			)

			cfg := setting.NewCfg()
			cfg.AnnotationCleanupJobBatchSize = tc.batchSize
			affected, _, err := ProvideCleanupService(store, cfg).Run(t.Context(), settings)
			require.NoError(t, err)
			assert.Equal(t, tc.deleted, affected)
			assert.Equal(t, tc.kept, annotationIDs(t, store))
		})
	}
}

func TestIntegrationMaxAgeCleanupStopsWhenNothingIsExpired(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	const day = 24 * time.Hour
	store := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	insertAnnotations(t, store,
		annotations.Item{ID: 1, AlertID: 10, Created: createdAgo(-day)},
		annotations.Item{ID: 2, AlertID: 10, Created: createdAgo(-day)},
		annotations.Item{ID: 3, AlertID: 10}, // created is set to NULL below
		annotations.Item{ID: 4, AlertID: 10, Created: createdAgo(10 * day)},
		annotations.Item{ID: 5, AlertID: 10, Created: createdAgo(time.Hour)},
		annotations.Item{ID: 6, AlertID: 10, Created: createdAgo(time.Hour)},
		annotations.Item{ID: 7, AlertID: 10, Created: createdAgo(time.Hour)},
		annotations.Item{ID: 8, AlertID: 10, Created: createdAgo(10 * day)},
	)
	err := store.WithDbSession(t.Context(), func(sess *db.Session) error {
		_, err := sess.Exec("UPDATE annotation SET created = NULL WHERE id = 3")
		return err
	})
	require.NoError(t, err)

	cfg := setting.NewCfg()
	cfg.AnnotationCleanupJobBatchSize = 2
	cleaner := NewXormStore(cfg, log.NewNopLogger(), store, nil, nil, nil)
	_, err = cleaner.CleanAnnotations(t.Context(), setting.AnnotationCleanupSettings{MaxAge: 2 * day}, alertAnnotationType)
	require.NoError(t, err)

	// 4 is deleted: future dates and NULL do not stop the cleanup. 8 is left for a later run: 6 and 7 are a batch with nothing expired.
	assert.Equal(t, []int64{1, 2, 3, 5, 6, 7, 8}, annotationIDs(t, store))
}

func TestIntegrationMaxAgeCleanupContinuesAfterLastID(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	old := createdAgo(10 * 24 * time.Hour)
	store := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore
	insertAnnotations(t, store,
		annotations.Item{ID: 2, AlertID: 10, Created: old},
		annotations.Item{ID: 3, AlertID: 10, Created: old},
	)

	cfg := setting.NewCfg()
	cfg.AnnotationCleanupJobBatchSize = 1
	maxAge := setting.AnnotationCleanupSettings{MaxAge: 24 * time.Hour}
	cleaner := NewXormStore(cfg, log.NewNopLogger(), &afterFirstBatchDB{DB: store, fn: func() {
		insertAnnotations(t, store, annotations.Item{ID: 1, AlertID: 10, Created: old})
	}}, nil, nil, nil)

	_, err := cleaner.CleanAnnotations(t.Context(), maxAge, alertAnnotationType)
	require.NoError(t, err)
	assert.Equal(t, []int64{1}, annotationIDs(t, store), "a run must not read IDs it has already passed")

	_, err = cleaner.CleanAnnotations(t.Context(), maxAge, alertAnnotationType)
	require.NoError(t, err)
	assert.Empty(t, annotationIDs(t, store), "the next run starts from the beginning")
}

// afterFirstBatchDB calls fn once, after the first batch. A batch is two sessions: select, then delete.
type afterFirstBatchDB struct {
	db.DB
	sessions int
	fn       func()
}

func (d *afterFirstBatchDB) WithDbSession(ctx context.Context, callback sqlstore.DBTransactionFunc) error {
	err := d.DB.WithDbSession(ctx, callback)
	d.sessions++
	if d.sessions == 2 {
		d.fn()
	}
	return err
}

func createdAgo(age time.Duration) int64 {
	return time.Now().Add(-age).UnixMilli()
}

func insertAnnotations(t *testing.T, store db.DB, items ...annotations.Item) {
	t.Helper()

	err := store.WithDbSession(t.Context(), func(sess *db.Session) error {
		for _, item := range items {
			item.OrgID = 1
			if _, err := sess.Insert(&item); err != nil {
				return err
			}
		}
		return nil
	})
	require.NoError(t, err)
}

func annotationIDs(t *testing.T, store db.DB) []int64 {
	t.Helper()

	ids := make([]int64, 0)
	err := store.WithDbSession(t.Context(), func(sess *db.Session) error {
		return sess.SQL("SELECT id FROM annotation ORDER BY id").Find(&ids)
	})
	require.NoError(t, err)
	return ids
}

func assertAnnotationCount(t *testing.T, fakeSQL db.DB, sql string, expectedCount int64) {
	t.Helper()

	err := fakeSQL.WithDbSession(t.Context(), func(sess *db.Session) error {
		count, err := sess.Where(sql).Count(&annotations.Item{})
		require.NoError(t, err)
		require.Equal(t, expectedCount, count)
		return nil
	})
	require.NoError(t, err)
}

func assertAnnotationTagCount(t *testing.T, fakeSQL db.DB, expectedCount int64) {
	t.Helper()

	err := fakeSQL.WithDbSession(t.Context(), func(sess *db.Session) error {
		count, err := sess.SQL("select count(*) from annotation_tag").Count()
		require.NoError(t, err)
		require.Equal(t, expectedCount, count)
		return nil
	})
	require.NoError(t, err)
}

func createTestAnnotations(t *testing.T, store db.DB, expectedCount int, oldAnnotations int) {
	t.Helper()

	cutoffDate := time.Now()

	newAnnotations := make([]*annotations.Item, 0, expectedCount)
	newAnnotationTags := make([]*annotationTag, 0, 2*expectedCount)
	for i := range expectedCount {
		a := &annotations.Item{
			ID:           int64(i + 1),
			DashboardID:  1, //nolint:staticcheck // Exercise legacy field compatibility.
			DashboardUID: "uid" + strconv.Itoa(i),
			OrgID:        1,
			UserID:       1,
			PanelID:      1,
			Text:         "",
		}

		// mark every third as an API annotation
		// that does not belong to a dashboard
		if i%3 == 1 {
			a.DashboardID = 0 // nolint: staticcheck
			a.DashboardUID = ""
		}

		// mark every third annotation as an alert annotation
		if i%3 == 0 {
			a.AlertID = 10
			a.DashboardID = 2 // nolint: staticcheck
			a.DashboardUID = "dashboard2uid"
		}

		// create epoch as int annotations.go line 40
		a.Created = cutoffDate.UnixNano() / int64(time.Millisecond)

		// set a really old date for the first six annotations
		if i < oldAnnotations {
			a.Created = cutoffDate.AddDate(-10, 0, -10).UnixNano() / int64(time.Millisecond)
		}

		newAnnotations = append(newAnnotations, a)
		newAnnotationTags = append(newAnnotationTags, &annotationTag{AnnotationID: a.ID, TagID: 1}, &annotationTag{AnnotationID: a.ID, TagID: 2})
	}

	err := store.WithDbSession(t.Context(), func(sess *db.Session) error {
		batchsize := 500
		for i := 0; i < len(newAnnotations); i += batchsize {
			_, err := sess.InsertMulti(newAnnotations[i:min(i+batchsize, len(newAnnotations))])
			require.NoError(t, err)
		}
		return nil
	})
	require.NoError(t, err)

	err = store.WithDbSession(t.Context(), func(sess *db.Session) error {
		batchsize := 500
		for i := 0; i < len(newAnnotationTags); i += batchsize {
			_, err := sess.InsertMulti(newAnnotationTags[i:min(i+batchsize, len(newAnnotationTags))])
			require.NoError(t, err)
		}
		return nil
	})
	require.NoError(t, err)
}

func settingsFn(maxAge time.Duration, maxCount int64) annotations.CleanupSettings {
	p := setting.AnnotationCleanupSettings{MaxAge: maxAge, MaxCount: maxCount}
	return annotations.CleanupSettings{Alerting: p, API: p, Dashboard: p}
}

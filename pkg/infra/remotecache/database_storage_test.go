package remotecache

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/grafana/grafana/pkg/infra/db"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/util/testutil"
)

func TestIntegrationDatabaseStorageGarbageCollection(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	sqlstore := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore

	db := &databaseCache{
		SQLStore: sqlstore,
		log:      log.New("remotecache.database"),
	}

	obj := []byte("foolbar")

	// set time.now to 2 weeks ago
	var err error
	getTime = func() time.Time { return time.Now().AddDate(0, 0, -2) }
	err = db.Set(t.Context(), "key1", obj, 1000*time.Second)
	assert.Equal(t, err, nil)

	err = db.Set(t.Context(), "key2", obj, 1000*time.Second)
	assert.Equal(t, err, nil)

	err = db.Set(t.Context(), "key3", obj, 1000*time.Second)
	assert.Equal(t, err, nil)

	// insert object that should never expire
	err = db.Set(t.Context(), "key4", obj, 0)
	assert.Equal(t, err, nil)

	getTime = time.Now
	err = db.Set(t.Context(), "key5", obj, 1000*time.Second)
	assert.Equal(t, err, nil)

	// run GC
	db.internalRunGC()

	// try to read values
	_, err = db.Get(t.Context(), "key1")
	assert.Equal(t, err, ErrCacheItemNotFound, "expected cache item not found. got: ", err)
	_, err = db.Get(t.Context(), "key2")
	assert.Equal(t, err, ErrCacheItemNotFound)
	_, err = db.Get(t.Context(), "key3")
	assert.Equal(t, err, ErrCacheItemNotFound)

	_, err = db.Get(t.Context(), "key4")
	assert.Equal(t, err, nil)
	_, err = db.Get(t.Context(), "key5")
	assert.Equal(t, err, nil)
}

func TestIntegrationSecondSet(t *testing.T) {
	testutil.SkipIntegrationTestInShortMode(t)

	var err error
	sqlstore := db.InitTestDB(t) //nolint:staticcheck // legacy shared-DB test setup; migrate to NewTestStore

	db := &databaseCache{
		SQLStore: sqlstore,
		log:      log.New("remotecache.database"),
	}

	obj := []byte("hey!")

	err = db.Set(t.Context(), "killa-gorilla", obj, 0)
	assert.Equal(t, err, nil)

	err = db.Set(t.Context(), "killa-gorilla", obj, 0)
	assert.Equal(t, err, nil)
}

package jwt

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/stretchr/testify/assert"
)

func TestGetCacheExpiration(t *testing.T) {
	ks := &keySetHTTP{cacheExpiration: 10 * time.Minute}
	type testCase struct {
		name       string
		header     string
		expiration time.Duration
	}

	testCases := []testCase{
		{
			name:       "no cache control header",
			header:     "",
			expiration: 10 * time.Minute,
		},
		{
			name:       "max-age less than cache duration",
			header:     "max-age=300",
			expiration: 5 * time.Minute,
		},
		{
			name:       "max-age greater than cache duration",
			header:     "max-age=7200",
			expiration: 10 * time.Minute,
		},
		{
			name:       "invalid max-age",
			header:     "max-age=invalid",
			expiration: 10 * time.Minute,
		},
		{
			name:       "multiple cache control directives",
			header:     "max-age=300, no-cache",
			expiration: 5 * time.Minute,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			expiration := ks.getCacheExpiration(tc.header)
			assert.Equal(t, tc.expiration, expiration)
		})
	}
}

func TestKeySetMultipleReturnsKeysFromAllSources(t *testing.T) {
	key1 := jose.JSONWebKey{KeyID: "key-1"}
	key2 := jose.JSONWebKey{KeyID: "key-1"}

	multiple := &keySetMultiple{
		keySets: []keySet{
			&keySetJWKS{
				JSONWebKeySet: jose.JSONWebKeySet{
					Keys: []jose.JSONWebKey{key1},
				},
			},
			&keySetJWKS{
				JSONWebKeySet: jose.JSONWebKeySet{
					Keys: []jose.JSONWebKey{key2},
				},
			},
		},
	}

	keys, err := multiple.Key(context.Background(), "key-1")

	assert.NoError(t, err)
	assert.Len(t, keys, 2)
	assert.Equal(t, "key-1", keys[0].KeyID)
	assert.Equal(t, "key-1", keys[1].KeyID)
}

type mockKeySet struct {
	keys []jose.JSONWebKey
	err  error
}

func (m *mockKeySet) Key(ctx context.Context, kid string) ([]jose.JSONWebKey, error) {
	if m.err != nil {
		return nil, m.err
	}

	var matchingKeys []jose.JSONWebKey
	for _, key := range m.keys {
		if key.KeyID == kid {
			matchingKeys = append(matchingKeys, key)
		}
	}

	return matchingKeys, nil
}

func TestKeySetMultipleReturnsKeysWhenOneSourceFails(t *testing.T) {
	expectedKey := jose.JSONWebKey{KeyID: "key-1"}

	multiple := &keySetMultiple{
		keySets: []keySet{
			&mockKeySet{
				keys: []jose.JSONWebKey{expectedKey},
			},
			&mockKeySet{
				err: errors.New("source unavailable"),
			},
		},
	}

	keys, err := multiple.Key(context.Background(), "key-1")

	assert.NoError(t, err)
	assert.Len(t, keys, 1)
	assert.Equal(t, "key-1", keys[0].KeyID)
}

func TestKeySetMultipleReturnsErrorWhenAllSourcesFail(t *testing.T) {
	multiple := &keySetMultiple{
		keySets: []keySet{
			&mockKeySet{err: errors.New("source 1 unavailable")},
			&mockKeySet{err: errors.New("source 2 unavailable")},
		},
	}

	keys, err := multiple.Key(context.Background(), "key-1")

	assert.Error(t, err)
	assert.Empty(t, keys)
	assert.ErrorContains(t, err, "source 1 unavailable")
	assert.ErrorContains(t, err, "source 2 unavailable")
}

func TestKeySetMultipleReturnsEmptyWhenKeyNotFound(t *testing.T) {
	multiple := &keySetMultiple{
		keySets: []keySet{
			&mockKeySet{
				keys: []jose.JSONWebKey{{KeyID: "key-2"}},
			},
			&mockKeySet{
				keys: []jose.JSONWebKey{{KeyID: "key-3"}},
			},
		},
	}

	keys, err := multiple.Key(context.Background(), "key-1")

	assert.NoError(t, err)
	assert.Empty(t, keys)
}

func TestKeySetMultipleReturnsErrorWhenKeyNotFoundAndSourceFails(t *testing.T) {
	multiple := &keySetMultiple{
		keySets: []keySet{
			&mockKeySet{
				keys: []jose.JSONWebKey{{KeyID: "key-2"}},
			},
			&mockKeySet{
				err: errors.New("source unavailable"),
			},
		},
	}

	keys, err := multiple.Key(context.Background(), "key-1")

	assert.Error(t, err)
	assert.Empty(t, keys)
	assert.ErrorContains(t, err, "source unavailable")
}

type blockingKeySet struct {
	entered chan struct{}
	release chan struct{}
}

func (m *blockingKeySet) Key(ctx context.Context, kid string) ([]jose.JSONWebKey, error) {
	m.entered <- struct{}{}
	<-m.release
	return []jose.JSONWebKey{{KeyID: kid}}, nil
}

func TestKeySetMultipleQueriesSourcesConcurrently(t *testing.T) {
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	done := make(chan struct{})

	multiple := &keySetMultiple{
		keySets: []keySet{
			&blockingKeySet{entered: entered, release: release},
			&blockingKeySet{entered: entered, release: release},
		},
	}

	go func() {
		defer close(done)
		_, _ = multiple.Key(context.Background(), "key-1")
	}()

	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(time.Second):
			close(release)
			<-done
			t.Fatal("key set sources were not queried concurrently")
		}
	}

	close(release)
	<-done
}

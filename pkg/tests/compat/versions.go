package compat

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// VersionManifest records, per resource, the API versions the phases of a round trip wrote
// or read it through. It lives in the data directory, so the other build sees it. The newer
// build must keep serving every recorded version, which also catches a version that a new
// preferred version replaced, because the reads of a phase only cover what its own build serves.
type VersionManifest struct {
	path     string
	versions map[string][]string
}

// OpenVersionManifest reads the manifest called name of this round trip, or starts an empty one.
func OpenVersionManifest(t *testing.T, name string) *VersionManifest {
	t.Helper()
	m := &VersionManifest{path: filepath.Join(Dir(t), name+".json"), versions: map[string][]string{}}
	raw, err := os.ReadFile(m.path)
	if errors.Is(err, fs.ErrNotExist) {
		return m
	}
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &m.versions))
	return m
}

// Record adds versions of a resource, each once.
func (m *VersionManifest) Record(gr schema.GroupResource, versions ...string) {
	for _, version := range versions {
		if !slices.Contains(m.versions[gr.String()], version) {
			m.versions[gr.String()] = append(m.versions[gr.String()], version)
		}
	}
}

func (m *VersionManifest) Save(t *testing.T) {
	t.Helper()
	raw, err := json.MarshalIndent(m.versions, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(m.path, raw, 0o600))
}

// Missing lists the recorded versions the served resources no longer include.
func (m *VersionManifest) Missing(served map[schema.GroupResource]Resource) []string {
	var missing []string
	for _, key := range slices.Sorted(maps.Keys(m.versions)) {
		for _, version := range m.versions[key] {
			if !slices.Contains(served[schema.ParseGroupResource(key)].Versions, version) {
				missing = append(missing, fmt.Sprintf("%s: %s", key, version))
			}
		}
	}
	return missing
}

// RequireServed fails when the newer build no longer serves a recorded version. The older
// build may lack versions the newer one recorded, which is not a regression, so it only logs.
// Without a recorded version the setup phase did not run.
func (m *VersionManifest) RequireServed(t *testing.T, served map[schema.GroupResource]Resource) {
	t.Helper()
	require.NotEmpty(t, m.versions, "run TestCompatSetup first")
	missing := m.Missing(served)
	if IsNewer() {
		require.Empty(t, missing, "the other build used versions that this newer build no longer serves")
	} else if len(missing) > 0 {
		t.Logf("this build does not serve versions the other build used: %v", missing)
	}
}

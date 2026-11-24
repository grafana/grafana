package webassets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/grafana/grafana/pkg/api/dtos"
)

const (
	// RemoteManifestFile describes the Enterprise frontend remote, which the Enterprise build writes
	// into RemoteDir. It sits beside the assets manifest and follows it everywhere the build goes:
	// the CDN, a frontend preview folder, a container image.
	RemoteManifestFile = "remote-manifest.json"

	// RemoteDir is the directory inside the build directory that holds the remote's files.
	RemoteDir = "enterprise"

	maxRemoteManifestSize = 1024 * 1024
)

// remoteManifest is the format of remote-manifest.json. File names are relative to RemoteDir.
type remoteManifest struct {
	Entry   remoteManifestFile   `json:"entry"`
	Preload []remoteManifestFile `json:"preload,omitempty"`
}

type remoteManifestFile struct {
	File      string `json:"file"`
	Integrity string `json:"integrity,omitempty"`
}

// readRemoteManifest turns a remote-manifest.json into the paths the page uses. The manifest comes
// from the same place as the assets manifest, but its file names still must stay inside the
// remote's directory, because the page loads them as code.
func readRemoteManifest(r io.Reader, buildDir string) (*dtos.EntryPointRemote, error) {
	var m remoteManifest
	if err := json.NewDecoder(io.LimitReader(r, maxRemoteManifestSize)).Decode(&m); err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", RemoteManifestFile, err)
	}

	resolve := func(f remoteManifestFile) (dtos.EntryPointAsset, error) {
		if err := validateRemoteFile(f.File); err != nil {
			return dtos.EntryPointAsset{}, err
		}
		return dtos.EntryPointAsset{
			FilePath:  path.Join(PublicPathFor(buildDir), RemoteDir, f.File),
			Integrity: f.Integrity,
		}, nil
	}

	entry, err := resolve(m.Entry)
	if err != nil {
		return nil, fmt.Errorf("invalid entry in %s: %w", RemoteManifestFile, err)
	}

	// The entry is always preloaded, and listed first, so a manifest that names no other files still works.
	preload := []dtos.EntryPointAsset{entry}
	for _, f := range m.Preload {
		asset, err := resolve(f)
		if err != nil {
			return nil, fmt.Errorf("invalid preload file in %s: %w", RemoteManifestFile, err)
		}
		if asset.FilePath != entry.FilePath {
			preload = append(preload, asset)
		}
	}

	return &dtos.EntryPointRemote{Entry: entry, Preload: preload}, nil
}

func validateRemoteFile(file string) error {
	switch {
	case file == "":
		return errors.New("empty file name")
	case strings.ContainsAny(file, `\:?#`) || strings.HasPrefix(file, "/"):
		return fmt.Errorf("file name %q must be a plain relative path", file)
	case path.Clean(file) != file || strings.HasPrefix(file, "../"):
		return fmt.Errorf("file name %q leaves the remote directory", file)
	case path.Ext(file) != ".js" && path.Ext(file) != ".mjs":
		return fmt.Errorf("file name %q is not a script", file)
	}
	return nil
}

// readRemoteManifestFromFile reads the remote beside the assets manifest at manifestPath. A build
// without a remote has no file, and a broken file is logged and ignored: the page then loads
// without Enterprise features, which beats failing every render.
func readRemoteManifestFromFile(manifestPath string) *dtos.EntryPointRemote {
	dir := filepath.Dir(manifestPath)
	//nolint:gosec
	f, err := os.Open(filepath.Join(dir, RemoteDir, RemoteManifestFile))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logger.Warn("Could not open the Enterprise remote manifest", "error", err)
		}
		return nil
	}
	defer func() { _ = f.Close() }()

	remote, err := readRemoteManifest(f, filepath.Base(dir))
	if err != nil {
		logger.Warn("Ignoring the Enterprise remote manifest", "error", err)
		return nil
	}
	return remote
}

// readRemoteManifestFromCDN is the CDN counterpart of readRemoteManifestFromFile.
func readRemoteManifestFromCDN(ctx context.Context, buildDir string, baseURL string) *dtos.EntryPointRemote {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+path.Join(PublicPathFor(buildDir), RemoteDir, RemoteManifestFile), nil)
	if err != nil {
		return nil
	}
	response, err := httpClient.Do(req)
	if err != nil {
		logger.Debug("Could not fetch the Enterprise remote manifest", "error", err)
		return nil
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode == http.StatusNotFound {
		return nil
	}
	if response.StatusCode != http.StatusOK {
		logger.Warn("Unexpected status fetching the Enterprise remote manifest", "status", response.StatusCode, "baseURL", baseURL)
		return nil
	}

	remote, err := readRemoteManifest(response.Body, buildDir)
	if err != nil {
		logger.Warn("Ignoring the Enterprise remote manifest", "error", err)
		return nil
	}
	return remote
}

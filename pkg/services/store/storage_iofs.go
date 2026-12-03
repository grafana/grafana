package store

import (
	"context"
	"errors"
	"io/fs"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/data"
	"gocloud.dev/blob/memblob"

	"github.com/grafana/grafana/pkg/infra/filestorage"
	"github.com/grafana/grafana/pkg/infra/log"
)

// newIOFSStorage serves the configured roots of fsys from an in-memory copy,
// for static files that are compiled into the binary rather than on disk.
func newIOFSStorage(ctx context.Context, meta RootStorageMeta, scfg RootStorageConfig, fsys fs.FS) *rootStorageDisk {
	cfg := scfg.Disk
	if cfg == nil {
		cfg = &StorageLocalDiskConfig{}
		scfg.Disk = cfg
	}
	scfg.Type = rootStorageTypeDisk
	meta.Config = scfg

	bucket := memblob.OpenBucket(nil)
	filter := filestorage.NewPathFilter(cfg.Roots, nil, nil, nil)
	s := &rootStorageDisk{
		settings: cfg,
		store:    filestorage.NewCdkBlobStorage(grafanaStorageLogger, bucket, "", filter),
	}

	// The storage logs every folder it creates, so load it through a quiet copy.
	loader := filestorage.NewCdkBlobStorage(log.NewNopLogger(), bucket, "", filter)
	if err := copyRootsToStorage(ctx, loader, fsys, cfg.Roots); err != nil {
		grafanaStorageLogger.Warn("Error loading storage", "prefix", scfg.Prefix, "err", err)
		meta.Notice = append(meta.Notice, data.Notice{
			Severity: data.NoticeSeverityError,
			Text:     "Failed to initialize storage",
		})
	} else {
		meta.Ready = true
	}

	s.meta = meta
	return s
}

func copyRootsToStorage(ctx context.Context, store filestorage.FileStorage, fsys fs.FS, roots []string) error {
	for _, root := range roots {
		dir := strings.Trim(root, filestorage.Delimiter)
		err := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			contents, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			return store.Upsert(ctx, &filestorage.UpsertFileCommand{
				Path:     filestorage.Delimiter + p,
				Contents: contents,
			})
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

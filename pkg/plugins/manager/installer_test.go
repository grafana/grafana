package manager

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/plugins"
	"github.com/grafana/grafana/pkg/plugins/auth"
	"github.com/grafana/grafana/pkg/plugins/config"
	"github.com/grafana/grafana/pkg/plugins/log"
	"github.com/grafana/grafana/pkg/plugins/manager/pluginfakes"
	"github.com/grafana/grafana/pkg/plugins/manager/sources"
	"github.com/grafana/grafana/pkg/plugins/repo"
	"github.com/grafana/grafana/pkg/plugins/storage"
)

const testPluginID = "test-plugin"

func TestPluginManager_Add_Remove(t *testing.T) {
	t.Run("Adding a new plugin", func(t *testing.T) {
		const (
			pluginID, v1 = "test-panel", "1.0.0"
			zipNameV1    = "test-panel-1.0.0.zip"
			v2           = "2.0.0"
			zipNameV2    = "test-panel-2.0.0.zip"
		)

		// mock a plugin to be returned automatically by the plugin loader
		pluginV1 := createPlugin(t, pluginID, plugins.ClassExternal, true, true, func(plugin *plugins.Plugin) {
			plugin.Info.Version = v1
			plugin.FS = pluginfakes.NewFakePluginFS(t.TempDir())
		})
		mockZipV1 := &zip.ReadCloser{Reader: zip.Reader{File: []*zip.File{{
			FileHeader: zip.FileHeader{Name: zipNameV1},
		}}}}

		loader := &pluginfakes.FakeLoader{
			LoadFunc: func(ctx context.Context, src plugins.PluginSource) ([]*plugins.Plugin, error) {
				return []*plugins.Plugin{pluginV1}, nil
			},
			UnloadFunc: func(_ context.Context, p *plugins.Plugin) (*plugins.Plugin, error) {
				return p, nil
			},
		}

		pluginRepo := &pluginfakes.FakePluginRepo{
			GetPluginArchiveFunc: func(_ context.Context, id, version string, _ repo.CompatOpts) (*repo.PluginArchive, error) {
				require.Equal(t, pluginID, id)
				require.Equal(t, v1, version)
				return &repo.PluginArchive{
					File: mockZipV1,
				}, nil
			},
		}

		fs := &pluginfakes.FakePluginStorage{
			ExtractFunc: func(_ context.Context, id string, _ storage.DirNameGeneratorFunc, z *zip.ReadCloser) (*storage.ExtractedPluginArchive, error) {
				require.Equal(t, pluginID, id)
				require.Equal(t, mockZipV1, z)
				return &storage.ExtractedPluginArchive{
					ID:      pluginID,
					Version: v1,
					Path:    zipNameV1,
				}, nil
			},
		}

		inst := New(&config.PluginManagementCfg{}, pluginfakes.NewFakePluginRegistry(), loader, pluginRepo, fs, storage.SimpleDirNameGeneratorFunc, &pluginfakes.FakeAuthService{}, &pluginfakes.FakeRBACCleaner{})
		err := inst.Add(context.Background(), pluginID, v1, testCompatOpts())
		require.NoError(t, err)

		t.Run("Won't add if already exists", func(t *testing.T) {
			inst.pluginRegistry = &pluginfakes.FakePluginRegistry{
				Store: map[string]*plugins.Plugin{
					pluginID: pluginV1,
				},
			}

			err = inst.Add(context.Background(), pluginID, v1, testCompatOpts())
			require.Equal(t, plugins.DuplicateError{
				PluginID: pluginV1.ID,
			}, err)
		})

		t.Run("Add from URL", func(t *testing.T) {
			url := "https://grafanaplugins.com"
			pluginRepo := &pluginfakes.FakePluginRepo{
				GetPluginArchiveByURLFunc: func(_ context.Context, archiveURL string, _ repo.CompatOpts) (*repo.PluginArchive, error) {
					require.Equal(t, pluginID, pluginID)
					require.Equal(t, url, archiveURL)
					return &repo.PluginArchive{
						File: mockZipV1,
					}, nil
				},
			}
			inst := New(&config.PluginManagementCfg{}, pluginfakes.NewFakePluginRegistry(), loader, pluginRepo, fs, storage.SimpleDirNameGeneratorFunc, &pluginfakes.FakeAuthService{}, &pluginfakes.FakeRBACCleaner{})
			err := inst.Add(context.Background(), pluginID, v1, plugins.NewAddOpts(v1, runtime.GOOS, runtime.GOARCH, url))
			require.NoError(t, err)
		})

		t.Run("Update plugin to different version", func(t *testing.T) {
			// mock a plugin to be returned automatically by the plugin loader
			pluginV2 := createPlugin(t, pluginID, plugins.ClassExternal, true, true, func(plugin *plugins.Plugin) {
				plugin.Info.Version = v2
			})

			mockZipV2 := &zip.ReadCloser{Reader: zip.Reader{File: []*zip.File{{
				FileHeader: zip.FileHeader{Name: zipNameV2},
			}}}}
			loader.LoadFunc = func(ctx context.Context, src plugins.PluginSource) ([]*plugins.Plugin, error) {
				require.Equal(t, plugins.ClassExternal, src.PluginClass(ctx))
				return []*plugins.Plugin{pluginV2}, nil
			}
			pluginRepo.GetPluginArchiveInfoFunc = func(_ context.Context, _, _ string, _ repo.CompatOpts) (*repo.PluginArchiveInfo, error) {
				return &repo.PluginArchiveInfo{
					URL: "https://grafanaplugins.com",
				}, nil
			}
			pluginRepo.GetPluginArchiveByURLFunc = func(_ context.Context, pluginZipURL string, _ repo.CompatOpts) (*repo.PluginArchive, error) {
				require.Equal(t, "https://grafanaplugins.com", pluginZipURL)
				return &repo.PluginArchive{
					File: mockZipV2,
				}, nil
			}
			pluginsDir := t.TempDir()
			fs.ExtractFunc = func(_ context.Context, pluginID string, dirNameFunc storage.DirNameGeneratorFunc, z *zip.ReadCloser) (*storage.ExtractedPluginArchive, error) {
				require.Equal(t, pluginV1.ID, pluginID)
				require.Equal(t, mockZipV2, z)
				return &storage.ExtractedPluginArchive{
					ID:      pluginID,
					Version: v2,
					Path:    extractedDir(t, pluginsDir, dirNameFunc(pluginID)),
				}, nil
			}

			err = inst.Add(context.Background(), pluginID, v2, testCompatOpts())
			require.NoError(t, err)
		})

		t.Run("Update plugin from url", func(t *testing.T) {
			url := "https://grafanaplugins.com"
			// mock a plugin to be returned automatically by the plugin loader
			pluginV2 := createPlugin(t, pluginID, plugins.ClassExternal, true, true, func(plugin *plugins.Plugin) {
				plugin.Info.Version = v2
			})

			mockZipV2 := &zip.ReadCloser{Reader: zip.Reader{File: []*zip.File{{
				FileHeader: zip.FileHeader{Name: zipNameV2},
			}}}}
			loader.LoadFunc = func(ctx context.Context, src plugins.PluginSource) ([]*plugins.Plugin, error) {
				require.Equal(t, plugins.ClassExternal, src.PluginClass(ctx))
				return []*plugins.Plugin{pluginV2}, nil
			}
			pluginRepo.GetPluginArchiveInfoFunc = func(_ context.Context, _, _ string, _ repo.CompatOpts) (*repo.PluginArchiveInfo, error) {
				return nil, errors.New("shouldn't be called")
			}
			getPluginArchiveByURLCalled := false
			pluginRepo.GetPluginArchiveByURLFunc = func(_ context.Context, pluginZipURL string, _ repo.CompatOpts) (*repo.PluginArchive, error) {
				require.Equal(t, url, pluginZipURL)
				getPluginArchiveByURLCalled = true
				return &repo.PluginArchive{
					File: mockZipV2,
				}, nil
			}
			pluginsDir := t.TempDir()
			fs.ExtractFunc = func(_ context.Context, pluginID string, dirNameFunc storage.DirNameGeneratorFunc, z *zip.ReadCloser) (*storage.ExtractedPluginArchive, error) {
				require.Equal(t, pluginV1.ID, pluginID)
				require.Equal(t, mockZipV2, z)
				return &storage.ExtractedPluginArchive{
					ID:      pluginID,
					Version: v2,
					Path:    extractedDir(t, pluginsDir, dirNameFunc(pluginID)),
				}, nil
			}

			err = inst.Add(context.Background(), pluginID, v2, plugins.NewAddOpts(v2, runtime.GOOS, runtime.GOARCH, url))
			require.NoError(t, err)
			require.True(t, getPluginArchiveByURLCalled)
		})

		t.Run("Removing an existing plugin", func(t *testing.T) {
			inst.pluginRegistry = &pluginfakes.FakePluginRegistry{
				Store: map[string]*plugins.Plugin{
					pluginID: pluginV1,
				},
			}

			var unloadedPlugins []string
			inst.pluginLoader = &pluginfakes.FakeLoader{
				UnloadFunc: func(_ context.Context, p *plugins.Plugin) (*plugins.Plugin, error) {
					unloadedPlugins = append(unloadedPlugins, p.ID)
					return p, nil
				},
			}

			err = inst.Remove(context.Background(), pluginID, v2)
			require.NoError(t, err)

			require.Equal(t, []string{pluginID}, unloadedPlugins)

			t.Run("Won't remove if not exists", func(t *testing.T) {
				inst.pluginRegistry = pluginfakes.NewFakePluginRegistry()

				err = inst.Remove(context.Background(), pluginID, v2)
				require.Equal(t, plugins.ErrPluginNotInstalled, err)
			})
		})
	})

	t.Run("Can't update core plugin", func(t *testing.T) {
		p := createPlugin(t, testPluginID, plugins.ClassCore, true, true, func(plugin *plugins.Plugin) {
			plugin.Info.Version = "1.0.0"
		})

		reg := &pluginfakes.FakePluginRegistry{
			Store: map[string]*plugins.Plugin{
				testPluginID: p,
			},
		}

		pm := New(&config.PluginManagementCfg{}, reg, &pluginfakes.FakeLoader{}, &pluginfakes.FakePluginRepo{}, &pluginfakes.FakePluginStorage{}, storage.SimpleDirNameGeneratorFunc, &pluginfakes.FakeAuthService{}, &pluginfakes.FakeRBACCleaner{})
		err := pm.Add(context.Background(), p.ID, "3.2.0", testCompatOpts())
		require.ErrorIs(t, err, plugins.ErrInstallCorePlugin)

		err = pm.Add(context.Background(), testPluginID, "", testCompatOpts())
		require.Equal(t, plugins.ErrInstallCorePlugin, err)

		t.Run("Can't uninstall core plugin", func(t *testing.T) {
			err = pm.Remove(context.Background(), p.ID, p.Info.Version)
			require.Equal(t, plugins.ErrUninstallCorePlugin, err)
		})
	})

	t.Run("Can install multiple dependency levels", func(t *testing.T) {
		const (
			p1, p1Zip = "foo-panel", "foo-panel.zip"
			p2, p2Zip = "foo-datasource", "foo-datasource.zip"
			p3, p3Zip = "foo-app", "foo-app.zip"
		)

		var loadedPaths []string
		loader := &pluginfakes.FakeLoader{
			LoadFunc: func(ctx context.Context, src plugins.PluginSource) ([]*plugins.Plugin, error) {
				// Check if this is a LocalSource and get its paths
				if localSrc, ok := src.(*sources.LocalSource); ok {
					loadedPaths = append(loadedPaths, localSrc.Paths()...)
				}
				return []*plugins.Plugin{}, nil
			},
		}

		pluginRepo := &pluginfakes.FakePluginRepo{
			GetPluginArchiveFunc: func(_ context.Context, id, version string, _ repo.CompatOpts) (*repo.PluginArchive, error) {
				return &repo.PluginArchive{File: &zip.ReadCloser{Reader: zip.Reader{File: []*zip.File{{
					FileHeader: zip.FileHeader{Name: fmt.Sprintf("%s.zip", id)},
				}}}}}, nil
			},
		}

		fs := &pluginfakes.FakePluginStorage{
			ExtractFunc: func(_ context.Context, id string, _ storage.DirNameGeneratorFunc, z *zip.ReadCloser) (*storage.ExtractedPluginArchive, error) {
				switch id {
				case p1:
					return &storage.ExtractedPluginArchive{
						ID:   p1,
						Path: p1Zip,
					}, nil
				case p2:
					return &storage.ExtractedPluginArchive{
						ID:           p2,
						Dependencies: []*storage.Dependency{{ID: p1}},
						Path:         p2Zip,
					}, nil
				case p3:
					return &storage.ExtractedPluginArchive{
						ID:           p3,
						Dependencies: []*storage.Dependency{{ID: p2}},
						Path:         p3Zip,
					}, nil
				default:
					return nil, fmt.Errorf("unknown plugin %s", id)
				}
			},
		}

		inst := New(&config.PluginManagementCfg{}, pluginfakes.NewFakePluginRegistry(), loader, pluginRepo, fs, storage.SimpleDirNameGeneratorFunc, &pluginfakes.FakeAuthService{}, &pluginfakes.FakeRBACCleaner{})
		err := inst.Add(context.Background(), p3, "", testCompatOpts())
		require.NoError(t, err)
		require.Equal(t, []string{p1Zip, p2Zip, p3Zip}, loadedPaths)
	})

	t.Run("Livelock prevented when two plugins depend on each other", func(t *testing.T) {
		const (
			p1, p1Zip = "foo-panel", "foo-panel.zip"
			p2, p2Zip = "foo-datasource", "foo-datasource.zip"
		)

		var loadedPaths []string
		loader := &pluginfakes.FakeLoader{
			LoadFunc: func(ctx context.Context, src plugins.PluginSource) ([]*plugins.Plugin, error) {
				// Check if this is a LocalSource and get its paths
				if localSrc, ok := src.(*sources.LocalSource); ok {
					loadedPaths = append(loadedPaths, localSrc.Paths()...)
				}
				return []*plugins.Plugin{}, nil
			},
		}

		pluginRepo := &pluginfakes.FakePluginRepo{
			GetPluginArchiveFunc: func(_ context.Context, id, version string, _ repo.CompatOpts) (*repo.PluginArchive, error) {
				return &repo.PluginArchive{File: &zip.ReadCloser{Reader: zip.Reader{File: []*zip.File{{
					FileHeader: zip.FileHeader{Name: fmt.Sprintf("%s.zip", id)},
				}}}}}, nil
			},
		}

		fs := &pluginfakes.FakePluginStorage{
			ExtractFunc: func(_ context.Context, id string, _ storage.DirNameGeneratorFunc, z *zip.ReadCloser) (*storage.ExtractedPluginArchive, error) {
				switch id {
				case p1:
					return &storage.ExtractedPluginArchive{
						ID:           p1,
						Dependencies: []*storage.Dependency{{ID: p2}},
						Path:         p1Zip,
					}, nil
				case p2:
					return &storage.ExtractedPluginArchive{
						ID:           p2,
						Dependencies: []*storage.Dependency{{ID: p1}},
						Path:         p2Zip,
					}, nil
				default:
					return nil, fmt.Errorf("unknown plugin %s", id)
				}
			},
		}

		inst := New(&config.PluginManagementCfg{}, pluginfakes.NewFakePluginRegistry(), loader, pluginRepo, fs, storage.SimpleDirNameGeneratorFunc, &pluginfakes.FakeAuthService{}, &pluginfakes.FakeRBACCleaner{})
		err := inst.Add(context.Background(), p1, "", testCompatOpts())
		require.NoError(t, err)
		require.Equal(t, []string{p2Zip, p1Zip}, loadedPaths)
	})

	t.Run("Plugin can successfully install even if dependency plugin is already installed", func(t *testing.T) {
		const pluginDependencyID = "test-plugin-dependency"
		reg := &pluginfakes.FakePluginRegistry{
			Store: map[string]*plugins.Plugin{
				pluginDependencyID: createPlugin(t, pluginDependencyID, plugins.ClassExternal, false, false),
			},
		}

		var loadedPaths []string
		loader := &pluginfakes.FakeLoader{
			LoadFunc: func(ctx context.Context, src plugins.PluginSource) ([]*plugins.Plugin, error) {
				// Check if this is a LocalSource and get its paths
				if localSrc, ok := src.(*sources.LocalSource); ok {
					loadedPaths = append(loadedPaths, localSrc.Paths()...)
				}
				return []*plugins.Plugin{}, nil
			},
		}

		pluginRepo := &pluginfakes.FakePluginRepo{
			GetPluginArchiveFunc: func(_ context.Context, id, version string, _ repo.CompatOpts) (*repo.PluginArchive, error) {
				return &repo.PluginArchive{File: &zip.ReadCloser{Reader: zip.Reader{File: []*zip.File{{
					FileHeader: zip.FileHeader{Name: fmt.Sprintf("%s.zip", id)},
				}}}}}, nil
			},
		}

		fs := &pluginfakes.FakePluginStorage{
			ExtractFunc: func(_ context.Context, id string, _ storage.DirNameGeneratorFunc, z *zip.ReadCloser) (*storage.ExtractedPluginArchive, error) {
				switch id {
				case testPluginID:
					return &storage.ExtractedPluginArchive{
						ID:           testPluginID,
						Dependencies: []*storage.Dependency{{ID: pluginDependencyID}},
						Path:         "test-plugin.zip",
					}, nil
				default:
					return nil, fmt.Errorf("unknown plugin %s", id)
				}
			},
		}

		inst := New(&config.PluginManagementCfg{}, reg, loader, pluginRepo, fs, storage.SimpleDirNameGeneratorFunc, &pluginfakes.FakeAuthService{}, &pluginfakes.FakeRBACCleaner{})
		err := inst.Add(context.Background(), testPluginID, "", testCompatOpts())
		require.NoError(t, err)
		require.Equal(t, []string{"test-plugin.zip"}, loadedPaths)
	})

	t.Run("Dependencies don't inherit parent plugin's URL during installation", func(t *testing.T) {
		const (
			parentPluginID = "parent-plugin"
			depPluginID    = "dependency-plugin"
			parentURL      = "https://example.com/parent-plugin.zip"
		)

		var loadedPaths []string
		loader := &pluginfakes.FakeLoader{
			LoadFunc: func(ctx context.Context, src plugins.PluginSource) ([]*plugins.Plugin, error) {
				// Check if this is a LocalSource and get its paths
				if localSrc, ok := src.(*sources.LocalSource); ok {
					loadedPaths = append(loadedPaths, localSrc.Paths()...)
				}
				return []*plugins.Plugin{}, nil
			},
		}

		// Track which methods are called to ensure dependencies use catalog, not URL
		urlMethodCalled := false
		catalogMethodCalled := false

		pluginRepo := &pluginfakes.FakePluginRepo{
			GetPluginArchiveByURLFunc: func(_ context.Context, url string, _ repo.CompatOpts) (*repo.PluginArchive, error) {
				urlMethodCalled = true
				require.Equal(t, parentURL, url, "URL method should only be called for parent plugin")
				return &repo.PluginArchive{File: &zip.ReadCloser{Reader: zip.Reader{File: []*zip.File{{
					FileHeader: zip.FileHeader{Name: "parent-plugin.zip"},
				}}}}}, nil
			},
			GetPluginArchiveFunc: func(_ context.Context, id, version string, _ repo.CompatOpts) (*repo.PluginArchive, error) {
				catalogMethodCalled = true
				require.Equal(t, depPluginID, id, "Catalog method should only be called for dependency plugin")
				return &repo.PluginArchive{File: &zip.ReadCloser{Reader: zip.Reader{File: []*zip.File{{
					FileHeader: zip.FileHeader{Name: "dependency-plugin.zip"},
				}}}}}, nil
			},
		}

		fs := &pluginfakes.FakePluginStorage{
			ExtractFunc: func(_ context.Context, id string, _ storage.DirNameGeneratorFunc, z *zip.ReadCloser) (*storage.ExtractedPluginArchive, error) {
				switch id {
				case parentPluginID:
					return &storage.ExtractedPluginArchive{
						ID:           parentPluginID,
						Dependencies: []*storage.Dependency{{ID: depPluginID}},
						Path:         "parent-plugin.zip",
					}, nil
				case depPluginID:
					return &storage.ExtractedPluginArchive{
						ID:   depPluginID,
						Path: "dependency-plugin.zip",
					}, nil
				default:
					return nil, fmt.Errorf("unknown plugin %s", id)
				}
			},
		}

		inst := New(&config.PluginManagementCfg{}, pluginfakes.NewFakePluginRegistry(), loader, pluginRepo, fs, storage.SimpleDirNameGeneratorFunc, &pluginfakes.FakeAuthService{}, &pluginfakes.FakeRBACCleaner{})
		err := inst.Add(context.Background(), parentPluginID, "", plugins.NewAddOpts("10.0.0", runtime.GOOS, runtime.GOARCH, parentURL))
		require.NoError(t, err)
		require.Equal(t, []string{"dependency-plugin.zip", "parent-plugin.zip"}, loadedPaths)
		require.True(t, urlMethodCalled)
		require.True(t, catalogMethodCalled)
	})
}

func createPlugin(t *testing.T, pluginID string, class plugins.Class, managed, backend bool, cbs ...func(*plugins.Plugin)) *plugins.Plugin {
	t.Helper()

	p := &plugins.Plugin{
		Class: class,
		JSONData: plugins.JSONData{
			ID:      pluginID,
			Type:    plugins.TypeDataSource,
			Backend: backend,
		},
	}
	p.SetLogger(log.NewTestLogger())
	if p.Backend {
		p.RegisterClient(&pluginfakes.FakePluginClient{
			ID:      pluginID,
			Managed: managed,
			Log:     p.Logger(),
		})
	}

	for _, cb := range cbs {
		cb(p)
	}

	return p
}

func testCompatOpts() plugins.AddOpts {
	return plugins.NewAddOpts("10.0.0", runtime.GOOS, runtime.GOARCH, "")
}

func TestPluginInstaller_Removal(t *testing.T) {
	tmpDir := t.TempDir()

	t.Run("LocalFS plugin removal succeeds via installer.Remove", func(t *testing.T) {
		pluginDir := filepath.Join(tmpDir, "localfs-plugin")
		err := os.MkdirAll(pluginDir, 0750)
		require.NoError(t, err)

		pluginJSON := `{
			"id": "localfs-plugin",
			"name": "LocalFS Plugin",
			"type": "datasource",
			"info": {
				"version": "1.0.0"
			}
		}`
		err = os.WriteFile(filepath.Join(pluginDir, "plugin.json"), []byte(pluginJSON), 0644)
		require.NoError(t, err)

		localFS := plugins.NewLocalFS(pluginDir)
		pluginV1 := createPlugin(t, "localfs-plugin", plugins.ClassExternal, true, true, func(plugin *plugins.Plugin) {
			plugin.Info.Version = "1.0.0"
			plugin.FS = localFS
		})

		registry := &pluginfakes.FakePluginRegistry{
			Store: map[string]*plugins.Plugin{
				"localfs-plugin": pluginV1,
			},
		}

		loader := &pluginfakes.FakeLoader{
			UnloadFunc: func(_ context.Context, p *plugins.Plugin) (*plugins.Plugin, error) {
				return p, nil
			},
		}

		_, err = os.Stat(pluginDir)
		require.NoError(t, err)

		inst := New(&config.PluginManagementCfg{}, registry, loader, &pluginfakes.FakePluginRepo{}, &pluginfakes.FakePluginStorage{}, storage.SimpleDirNameGeneratorFunc, &pluginfakes.FakeAuthService{}, &pluginfakes.FakeRBACCleaner{})
		err = inst.Remove(context.Background(), "localfs-plugin", "1.0.0")
		require.NoError(t, err)

		_, err = os.Stat(pluginDir)
		require.True(t, os.IsNotExist(err))
	})

	t.Run("StaticFS plugin removal is skipped via installer.Remove", func(t *testing.T) {
		pluginDir := filepath.Join(tmpDir, "staticfs-plugin")
		err := os.MkdirAll(pluginDir, 0750)
		require.NoError(t, err)

		pluginJSON := `{
			"id": "staticfs-plugin",
			"name": "StaticFS Plugin",
			"type": "datasource",
			"info": {
				"version": "1.0.0"
			}
		}`
		err = os.WriteFile(filepath.Join(pluginDir, "plugin.json"), []byte(pluginJSON), 0644)
		require.NoError(t, err)

		localFS := plugins.NewLocalFS(pluginDir)
		staticFS, err := plugins.NewStaticFS(localFS)
		require.NoError(t, err)

		pluginV1 := createPlugin(t, "staticfs-plugin", plugins.ClassExternal, true, true, func(plugin *plugins.Plugin) {
			plugin.Info.Version = "1.0.0"
			plugin.FS = staticFS
		})

		registry := &pluginfakes.FakePluginRegistry{
			Store: map[string]*plugins.Plugin{
				"staticfs-plugin": pluginV1,
			},
		}

		loader := &pluginfakes.FakeLoader{
			UnloadFunc: func(_ context.Context, p *plugins.Plugin) (*plugins.Plugin, error) {
				return p, nil
			},
		}

		_, err = os.Stat(pluginDir)
		require.NoError(t, err)

		inst := New(&config.PluginManagementCfg{}, registry, loader, &pluginfakes.FakePluginRepo{}, &pluginfakes.FakePluginStorage{}, storage.SimpleDirNameGeneratorFunc, &pluginfakes.FakeAuthService{}, &pluginfakes.FakeRBACCleaner{})
		err = inst.Remove(context.Background(), "staticfs-plugin", "1.0.0")
		require.NoError(t, err)

		_, err = os.Stat(pluginDir)
		require.ErrorIs(t, err, os.ErrNotExist)
	})

	t.Run("CleanupPluginRBAC is called during plugin removal", func(t *testing.T) {
		pluginDir := filepath.Join(tmpDir, "rbac-cleanup-plugin")
		err := os.MkdirAll(pluginDir, 0750)
		require.NoError(t, err)

		pluginJSON := `{
			"id": "rbac-cleanup-plugin",
			"name": "RBAC Cleanup Test Plugin",
			"type": "datasource",
			"info": {
				"version": "1.0.0"
			}
		}`
		err = os.WriteFile(filepath.Join(pluginDir, "plugin.json"), []byte(pluginJSON), 0644)
		require.NoError(t, err)

		localFS := plugins.NewLocalFS(pluginDir)
		pluginV1 := createPlugin(t, "rbac-cleanup-plugin", plugins.ClassExternal, true, true, func(plugin *plugins.Plugin) {
			plugin.Info.Version = "1.0.0"
			plugin.FS = localFS
		})

		registry := &pluginfakes.FakePluginRegistry{
			Store: map[string]*plugins.Plugin{
				"rbac-cleanup-plugin": pluginV1,
			},
		}

		loader := &pluginfakes.FakeLoader{
			UnloadFunc: func(_ context.Context, p *plugins.Plugin) (*plugins.Plugin, error) {
				return p, nil
			},
		}

		var cleanedUpPluginIDs []string
		rbacCleaner := &pluginfakes.FakeRBACCleaner{
			CleanupFunc: func(ctx context.Context, pluginIDs []string) error {
				cleanedUpPluginIDs = append(cleanedUpPluginIDs, pluginIDs...)
				return nil
			},
		}

		inst := New(&config.PluginManagementCfg{}, registry, loader, &pluginfakes.FakePluginRepo{}, &pluginfakes.FakePluginStorage{}, storage.SimpleDirNameGeneratorFunc, &pluginfakes.FakeAuthService{}, rbacCleaner)
		err = inst.Remove(context.Background(), "rbac-cleanup-plugin", "1.0.0")
		require.NoError(t, err)

		require.Equal(t, []string{"rbac-cleanup-plugin"}, cleanedUpPluginIDs)
	})

	t.Run("CleanupPluginRBAC error does not fail plugin removal", func(t *testing.T) {
		pluginDir := filepath.Join(tmpDir, "rbac-cleanup-error-plugin")
		err := os.MkdirAll(pluginDir, 0750)
		require.NoError(t, err)

		pluginJSON := `{
			"id": "rbac-cleanup-error-plugin",
			"name": "RBAC Cleanup Error Test Plugin",
			"type": "datasource",
			"info": {
				"version": "1.0.0"
			}
		}`
		err = os.WriteFile(filepath.Join(pluginDir, "plugin.json"), []byte(pluginJSON), 0644)
		require.NoError(t, err)

		localFS := plugins.NewLocalFS(pluginDir)
		pluginV1 := createPlugin(t, "rbac-cleanup-error-plugin", plugins.ClassExternal, true, true, func(plugin *plugins.Plugin) {
			plugin.Info.Version = "1.0.0"
			plugin.FS = localFS
		})

		registry := &pluginfakes.FakePluginRegistry{
			Store: map[string]*plugins.Plugin{
				"rbac-cleanup-error-plugin": pluginV1,
			},
		}

		loader := &pluginfakes.FakeLoader{
			UnloadFunc: func(_ context.Context, p *plugins.Plugin) (*plugins.Plugin, error) {
				return p, nil
			},
		}

		rbacCleaner := &pluginfakes.FakeRBACCleaner{
			CleanupFunc: func(ctx context.Context, pluginIDs []string) error {
				return errors.New("RBAC cleanup failed")
			},
		}

		inst := New(&config.PluginManagementCfg{}, registry, loader, &pluginfakes.FakePluginRepo{}, &pluginfakes.FakePluginStorage{}, storage.SimpleDirNameGeneratorFunc, &pluginfakes.FakeAuthService{}, rbacCleaner)
		err = inst.Remove(context.Background(), "rbac-cleanup-error-plugin", "1.0.0")
		require.NoError(t, err)

		_, err = os.Stat(pluginDir)
		require.True(t, os.IsNotExist(err))
	})
}

func TestPluginInstaller_RemoveUnloadsNestedChildrenBeforeParent(t *testing.T) {
	parentRemoved := 0
	childRemoved := 0
	parent := createPlugin(t, "parent-app", plugins.ClassExternal, true, false, func(plugin *plugins.Plugin) {
		plugin.Info.Version = "1.0.0"
		plugin.FS = &pluginfakes.FakePluginFS{RemoveFunc: func() error {
			parentRemoved++
			return nil
		}}
	})
	child := createPlugin(t, "child-panel", plugins.ClassExternal, true, false, func(plugin *plugins.Plugin) {
		plugin.Info.Version = "1.0.0"
		plugin.Parent = parent
		plugin.FS = &pluginfakes.FakePluginFS{RemoveFunc: func() error {
			childRemoved++
			return nil
		}}
	})
	unrelated := createPlugin(t, "child-panel", plugins.ClassExternal, true, false, func(plugin *plugins.Plugin) {
		plugin.Info.Version = "9.9.9"
	})
	parent.Children = []*plugins.Plugin{nil, child, unrelated}

	var unloaded []string
	var cleaned []string
	auth := &pluginfakes.FakeAuthService{Result: &auth.ExternalService{}}
	inst := New(&config.PluginManagementCfg{}, &pluginfakes.FakePluginRegistry{
		Store: map[string]*plugins.Plugin{
			"parent-app":  parent,
			"child-panel": child,
		},
	}, &pluginfakes.FakeLoader{
		UnloadFunc: func(_ context.Context, p *plugins.Plugin) (*plugins.Plugin, error) {
			unloaded = append(unloaded, p.ID)
			return p, nil
		},
	}, &pluginfakes.FakePluginRepo{}, &pluginfakes.FakePluginStorage{}, storage.SimpleDirNameGeneratorFunc, auth, &pluginfakes.FakeRBACCleaner{
		CleanupFunc: func(_ context.Context, pluginIDs []string) error {
			cleaned = append(cleaned, pluginIDs...)
			return nil
		},
	})

	require.NoError(t, inst.Remove(context.Background(), "parent-app", "1.0.0"))
	require.Equal(t, []string{"child-panel", "parent-app"}, unloaded)
	require.Equal(t, 1, parentRemoved)
	require.Equal(t, 0, childRemoved)
	require.Equal(t, []string{"parent-app", "child-panel"}, cleaned)
	require.Equal(t, []string{"child-panel", "parent-app"}, auth.Removed)
}

func TestPluginInstaller_UpdateKeepsRBACAndExternalService(t *testing.T) {
	const updateURL = "https://grafanaplugins.com/parent-app-2.0.0.zip"

	for _, tc := range []struct {
		name string
		url  string
	}{
		{name: "from catalog"},
		{name: "from URL", url: updateURL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parentRemoved := 0
			parent := createPlugin(t, "parent-app", plugins.ClassExternal, true, false, func(plugin *plugins.Plugin) {
				plugin.Info.Version = "1.0.0"
				plugin.FS = &pluginfakes.FakePluginFS{RemoveFunc: func() error {
					parentRemoved++
					return nil
				}}
			})
			child := createPlugin(t, "child-panel", plugins.ClassExternal, true, false, func(plugin *plugins.Plugin) {
				plugin.Info.Version = "1.0.0"
				plugin.Parent = parent
			})
			parent.Children = []*plugins.Plugin{child}

			mockZip := &zip.ReadCloser{Reader: zip.Reader{File: []*zip.File{{
				FileHeader: zip.FileHeader{Name: "parent-app-2.0.0.zip"},
			}}}}
			pluginRepo := &pluginfakes.FakePluginRepo{
				GetPluginArchiveInfoFunc: func(_ context.Context, _, _ string, _ repo.CompatOpts) (*repo.PluginArchiveInfo, error) {
					return &repo.PluginArchiveInfo{Version: "2.0.0"}, nil
				},
				GetPluginArchiveFunc: func(_ context.Context, _, _ string, _ repo.CompatOpts) (*repo.PluginArchive, error) {
					return &repo.PluginArchive{File: mockZip}, nil
				},
				GetPluginArchiveByURLFunc: func(_ context.Context, url string, _ repo.CompatOpts) (*repo.PluginArchive, error) {
					require.Equal(t, updateURL, url)
					return &repo.PluginArchive{File: mockZip}, nil
				},
			}
			pluginsDir := t.TempDir()
			fs := &pluginfakes.FakePluginStorage{
				ExtractFunc: func(_ context.Context, id string, dirNameFunc storage.DirNameGeneratorFunc, _ *zip.ReadCloser) (*storage.ExtractedPluginArchive, error) {
					return &storage.ExtractedPluginArchive{ID: id, Version: "2.0.0", Path: extractedDir(t, pluginsDir, dirNameFunc(id))}, nil
				},
			}

			var unloaded []string
			loader := &pluginfakes.FakeLoader{
				UnloadFunc: func(_ context.Context, p *plugins.Plugin) (*plugins.Plugin, error) {
					unloaded = append(unloaded, p.ID)
					return p, nil
				},
				LoadFunc: func(_ context.Context, _ plugins.PluginSource) ([]*plugins.Plugin, error) {
					return []*plugins.Plugin{{JSONData: plugins.JSONData{ID: "parent-app"}}}, nil
				},
			}

			cleanupCalled := false
			authSvc := &pluginfakes.FakeAuthService{Result: &auth.ExternalService{}}
			inst := New(&config.PluginManagementCfg{}, &pluginfakes.FakePluginRegistry{
				Store: map[string]*plugins.Plugin{
					"parent-app":  parent,
					"child-panel": child,
				},
			}, loader, pluginRepo, fs, storage.SimpleDirNameGeneratorFunc, authSvc, &pluginfakes.FakeRBACCleaner{
				CleanupFunc: func(_ context.Context, _ []string) error {
					cleanupCalled = true
					return nil
				},
			})

			err := inst.Add(context.Background(), "parent-app", "2.0.0", plugins.NewAddOpts("10.0.0", runtime.GOOS, runtime.GOARCH, tc.url))
			require.NoError(t, err)

			require.Equal(t, []string{"child-panel", "parent-app"}, unloaded)
			require.Equal(t, 1, parentRemoved)
			require.False(t, cleanupCalled, "an update must not delete the plugin's RBAC roles or their assignments")
			require.Empty(t, authSvc.Removed, "an update must not remove the plugin's external service")
		})
	}
}

func TestPluginInstaller_UpdateInstallsBeforeUnloading(t *testing.T) {
	const pluginID = "test-datasource"

	type setup struct {
		inst       *PluginInstaller
		loader     *pluginfakes.FakeLoader
		pluginsDir string
		events     []string
	}

	newSetup := func(t *testing.T, previousDir string, archive func(pluginID string) (*repo.PluginArchive, error)) *setup {
		t.Helper()
		s := &setup{pluginsDir: t.TempDir()}
		previous := createPlugin(t, pluginID, plugins.ClassExternal, true, false, func(p *plugins.Plugin) {
			p.Info.Version = "1.0.0"
			p.FS = plugins.NewLocalFS(previousDir)
		})
		s.loader = &pluginfakes.FakeLoader{
			UnloadFunc: func(_ context.Context, p *plugins.Plugin) (*plugins.Plugin, error) {
				s.events = append(s.events, "unload "+p.Info.Version)
				return p, nil
			},
			LoadFunc: func(_ context.Context, src plugins.PluginSource) ([]*plugins.Plugin, error) {
				path := src.(*sources.LocalSource).Paths()[0]
				s.events = append(s.events, "load "+path)
				return []*plugins.Plugin{{JSONData: plugins.JSONData{ID: pluginID}}}, nil
			},
		}
		pluginRepo := &pluginfakes.FakePluginRepo{
			GetPluginArchiveInfoFunc: func(_ context.Context, _, _ string, _ repo.CompatOpts) (*repo.PluginArchiveInfo, error) {
				return &repo.PluginArchiveInfo{Version: "2.0.0"}, nil
			},
			GetPluginArchiveFunc: func(_ context.Context, id, _ string, _ repo.CompatOpts) (*repo.PluginArchive, error) {
				return archive(id)
			},
		}
		registry := &pluginfakes.FakePluginRegistry{Store: map[string]*plugins.Plugin{pluginID: previous}}
		s.inst = New(&config.PluginManagementCfg{}, registry, s.loader, pluginRepo,
			storage.FileSystem(log.NewPrettyLogger("test"), s.pluginsDir), storage.SimpleDirNameGeneratorFunc,
			&pluginfakes.FakeAuthService{}, &pluginfakes.FakeRBACCleaner{})
		return s
	}
	newArchive := func(t *testing.T) func(string) (*repo.PluginArchive, error) {
		return func(string) (*repo.PluginArchive, error) {
			return &repo.PluginArchive{File: pluginZip(t, pluginID, "2.0.0")}, nil
		}
	}
	update := func(s *setup) error {
		return s.inst.Add(context.Background(), pluginID, "2.0.0", testCompatOpts())
	}

	t.Run("previous version in another plugins path is removed", func(t *testing.T) {
		otherPath := t.TempDir()
		previousDir := writePluginDir(t, otherPath, pluginID, "1.0.0")

		s := newSetup(t, previousDir, newArchive(t))
		require.NoError(t, update(s))

		targetDir := filepath.Join(s.pluginsDir, pluginID)
		require.Equal(t, []string{"unload 1.0.0", "load " + targetDir}, s.events)
		require.Equal(t, "2.0.0", pluginVersionInDir(t, targetDir))
		require.NoDirExists(t, previousDir)
		requireOnlyEntries(t, s.pluginsDir, pluginID)
	})

	t.Run("previous version in a read-only plugins path is kept", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("directory permissions are not enforced for root")
		}
		otherPath := t.TempDir()
		previousDir := writePluginDir(t, otherPath, pluginID, "1.0.0")
		// Like the bundled plugins path in a container image with a read-only root filesystem.
		for _, dir := range []string{previousDir, otherPath} {
			info, err := os.Stat(dir)
			require.NoError(t, err)
			require.NoError(t, os.Chmod(dir, 0o500)) //nolint:gosec // Directory needs execute permission so the test can read the plugin left in it.
			t.Cleanup(func() { _ = os.Chmod(dir, info.Mode().Perm()) })
		}

		s := newSetup(t, previousDir, newArchive(t))
		require.NoError(t, update(s))

		targetDir := filepath.Join(s.pluginsDir, pluginID)
		require.Equal(t, []string{"unload 1.0.0", "load " + targetDir}, s.events)
		require.Equal(t, "2.0.0", pluginVersionInDir(t, targetDir))
		require.Equal(t, "1.0.0", pluginVersionInDir(t, previousDir))
		requireOnlyEntries(t, s.pluginsDir, pluginID)
	})

	t.Run("previous version in the install path is replaced", func(t *testing.T) {
		pluginsDir := t.TempDir()
		previousDir := writePluginDir(t, pluginsDir, pluginID, "1.0.0")

		s := newSetup(t, previousDir, newArchive(t))
		s.pluginsDir = pluginsDir
		s.inst.pluginStorage = storage.FileSystem(log.NewPrettyLogger("test"), pluginsDir)
		require.NoError(t, update(s))

		require.Equal(t, []string{"unload 1.0.0", "load " + previousDir}, s.events)
		require.Equal(t, "2.0.0", pluginVersionInDir(t, previousDir))
		requireOnlyEntries(t, pluginsDir, pluginID)
	})

	t.Run("previous version in the install path that can't be deleted is moved aside", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("directory permissions are not enforced for root")
		}
		pluginsDir := t.TempDir()
		previousDir := writePluginDir(t, pluginsDir, pluginID, "1.0.0")
		// Like a plugin another user installed before startup: its files can't be deleted.
		require.NoError(t, os.Chmod(previousDir, 0o500)) //nolint:gosec // Directory needs execute permission so the test can read the plugin left in it.
		t.Cleanup(func() {
			matches, _ := filepath.Glob(filepath.Join(pluginsDir, pluginID+".replaced-*"))
			for _, m := range append(matches, previousDir) {
				_ = os.Chmod(m, 0o750) //nolint:gosec
			}
		})

		s := newSetup(t, previousDir, newArchive(t))
		s.pluginsDir = pluginsDir
		s.inst.pluginStorage = storage.FileSystem(log.NewPrettyLogger("test"), pluginsDir)
		require.NoError(t, update(s))

		require.Equal(t, []string{"unload 1.0.0", "load " + previousDir}, s.events)
		require.Equal(t, "2.0.0", pluginVersionInDir(t, previousDir))
		aside, err := filepath.Glob(filepath.Join(pluginsDir, pluginID+".replaced-*"))
		require.NoError(t, err)
		require.Len(t, aside, 1)
		require.Equal(t, "1.0.0", pluginVersionInDir(t, aside[0]))
		// The new version sorts first, so it wins plugin dedupe on the next start.
		entries, err := os.ReadDir(pluginsDir)
		require.NoError(t, err)
		require.Equal(t, pluginID, entries[0].Name())
	})

	t.Run("previous version in the install path reached through a symlink is replaced", func(t *testing.T) {
		pluginsDir := t.TempDir()
		writePluginDir(t, pluginsDir, pluginID, "1.0.0")
		link := filepath.Join(t.TempDir(), "plugins")
		require.NoError(t, os.Symlink(pluginsDir, link))

		s := newSetup(t, filepath.Join(link, pluginID), newArchive(t))
		s.pluginsDir = pluginsDir
		s.inst.pluginStorage = storage.FileSystem(log.NewPrettyLogger("test"), pluginsDir)
		require.NoError(t, update(s))

		targetDir := filepath.Join(pluginsDir, pluginID)
		require.Equal(t, []string{"unload 1.0.0", "load " + targetDir}, s.events)
		require.Equal(t, "2.0.0", pluginVersionInDir(t, targetDir))
		requireOnlyEntries(t, pluginsDir, pluginID)
	})

	t.Run("previous version in the install path under a differently cased name is replaced", func(t *testing.T) {
		pluginsDir := t.TempDir()
		previousDir := filepath.Join(pluginsDir, "Test-Datasource")
		require.NoError(t, os.MkdirAll(previousDir, 0o750))
		require.NoError(t, os.WriteFile(filepath.Join(previousDir, "plugin.json"), []byte(pluginJSON(pluginID, "1.0.0")), 0o600))
		if _, err := os.Stat(filepath.Join(pluginsDir, pluginID)); err != nil {
			t.Skip("filesystem is case-sensitive")
		}

		s := newSetup(t, previousDir, newArchive(t))
		s.pluginsDir = pluginsDir
		s.inst.pluginStorage = storage.FileSystem(log.NewPrettyLogger("test"), pluginsDir)
		require.NoError(t, update(s))

		targetDir := filepath.Join(pluginsDir, pluginID)
		require.Equal(t, []string{"unload 1.0.0", "load " + targetDir}, s.events)
		require.Equal(t, "2.0.0", pluginVersionInDir(t, targetDir))
		requireOnlyEntries(t, pluginsDir, pluginID)
	})

	t.Run("download failure keeps the previous version loaded", func(t *testing.T) {
		previousDir := writePluginDir(t, t.TempDir(), pluginID, "1.0.0")

		s := newSetup(t, previousDir, func(string) (*repo.PluginArchive, error) {
			return nil, errors.New("network timeout")
		})
		require.ErrorContains(t, update(s), "network timeout")

		require.Empty(t, s.events)
		require.Equal(t, "1.0.0", pluginVersionInDir(t, previousDir))
		requireOnlyEntries(t, s.pluginsDir)
	})

	t.Run("extract failure keeps the previous version loaded", func(t *testing.T) {
		previousDir := writePluginDir(t, t.TempDir(), pluginID, "1.0.0")

		s := newSetup(t, previousDir, func(string) (*repo.PluginArchive, error) {
			return &repo.PluginArchive{File: zipWithFiles(t, map[string]string{"../escape.txt": "x"})}, nil
		})
		require.Error(t, update(s))

		require.Empty(t, s.events)
		requireOnlyEntries(t, s.pluginsDir)
	})

	t.Run("dependency failure keeps the previous version loaded", func(t *testing.T) {
		previousDir := writePluginDir(t, t.TempDir(), pluginID, "1.0.0")

		s := newSetup(t, previousDir, func(id string) (*repo.PluginArchive, error) {
			if id != pluginID {
				return nil, errors.New("network timeout")
			}
			return &repo.PluginArchive{File: zipWithFiles(t, map[string]string{
				pluginID + "/plugin.json": fmt.Sprintf(`{"id": %q, "type": "datasource", "info": {"version": "2.0.0"}, "dependencies": {"plugins": [{"id": "dep-panel", "type": "panel"}]}}`, pluginID),
			})}, nil
		})
		require.ErrorContains(t, update(s), "network timeout")

		require.Empty(t, s.events)
		require.Equal(t, "1.0.0", pluginVersionInDir(t, previousDir))
		requireOnlyEntries(t, s.pluginsDir)
	})

	t.Run("unload failure keeps the previous files and discards the staged version", func(t *testing.T) {
		previousDir := writePluginDir(t, t.TempDir(), pluginID, "1.0.0")

		s := newSetup(t, previousDir, newArchive(t))
		s.loader.UnloadFunc = func(_ context.Context, _ *plugins.Plugin) (*plugins.Plugin, error) {
			return nil, errors.New("unload failed")
		}
		require.ErrorContains(t, update(s), "unload failed")

		require.Empty(t, s.events)
		require.Equal(t, "1.0.0", pluginVersionInDir(t, previousDir))
		requireOnlyEntries(t, s.pluginsDir)
	})

	t.Run("load failure leaves the new version in place", func(t *testing.T) {
		previousDir := writePluginDir(t, t.TempDir(), pluginID, "1.0.0")

		s := newSetup(t, previousDir, newArchive(t))
		s.loader.LoadFunc = func(_ context.Context, src plugins.PluginSource) ([]*plugins.Plugin, error) {
			s.events = append(s.events, "load "+src.(*sources.LocalSource).Paths()[0])
			return nil, errors.New("load failed")
		}
		require.ErrorContains(t, update(s), "load failed")

		targetDir := filepath.Join(s.pluginsDir, pluginID)
		require.Equal(t, []string{"unload 1.0.0", "load " + targetDir}, s.events)
		require.Equal(t, "2.0.0", pluginVersionInDir(t, targetDir))
		require.NoDirExists(t, previousDir)
		requireOnlyEntries(t, s.pluginsDir, pluginID)
	})
}

// extractedDir creates dirName under pluginsDir, standing in for an extracted plugin archive.
func extractedDir(t *testing.T, pluginsDir, dirName string) string {
	t.Helper()
	dir := filepath.Join(pluginsDir, dirName)
	require.NoError(t, os.MkdirAll(dir, 0o750))
	return dir
}

func pluginJSON(pluginID, version string) string {
	return fmt.Sprintf(`{"id": %q, "name": %q, "type": "datasource", "info": {"version": %q}}`, pluginID, pluginID, version)
}

func writePluginDir(t *testing.T, pluginsDir, pluginID, version string) string {
	t.Helper()
	dir := filepath.Join(pluginsDir, pluginID)
	require.NoError(t, os.MkdirAll(dir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(pluginJSON(pluginID, version)), 0o600))
	return dir
}

func pluginZip(t *testing.T, pluginID, version string) *zip.ReadCloser {
	t.Helper()
	return zipWithFiles(t, map[string]string{pluginID + "/plugin.json": pluginJSON(pluginID, version)})
}

func zipWithFiles(t *testing.T, files map[string]string) *zip.ReadCloser {
	t.Helper()
	path := filepath.Join(t.TempDir(), "plugin.zip")
	f, err := os.Create(filepath.Clean(path))
	require.NoError(t, err)
	w := zip.NewWriter(f)
	for name, content := range files {
		fw, err := w.Create(name)
		require.NoError(t, err)
		_, err = fw.Write([]byte(content))
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	require.NoError(t, f.Close())

	rc, err := zip.OpenReader(path)
	require.NoError(t, err)
	return rc
}

func pluginVersionInDir(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(filepath.Join(dir, "plugin.json")))
	require.NoError(t, err)
	jd, err := plugins.ReadPluginJSON(bytes.NewReader(data))
	require.NoError(t, err)
	return jd.Info.Version
}

// requireOnlyEntries checks that no staging directories are left behind.
func requireOnlyEntries(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	got := make([]string, 0, len(entries))
	for _, e := range entries {
		got = append(got, e.Name())
	}
	require.ElementsMatch(t, names, got)
}

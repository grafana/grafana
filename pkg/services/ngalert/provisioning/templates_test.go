package provisioning

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	"github.com/grafana/grafana/pkg/infra/log"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage"
	v1 "github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1"
	notifymerge "github.com/grafana/grafana/pkg/services/ngalert/notifier/merge"
	"github.com/grafana/grafana/pkg/services/ngalert/provisioning/validation"
	"github.com/grafana/grafana/pkg/services/ngalert/remote/client"
	"github.com/grafana/grafana/pkg/util"
)

func TestGetTemplates(t *testing.T) {
	orgID := int64(1)
	revision := &legacy_storage.ConfigRevision{
		Config: &v1.AMConfigV1{
			Templates: generateTemplates(map[string]string{
				"template1": "test1",
				"template2": "test2",
				"template3": "test3",
			}, v1.TemplateKindGrafana),
			ExtraConfigs: []v1.ExtraConfiguration{
				{
					Identifier: "1234",
					TemplateFiles: map[string]string{
						"template1": "imported-test1",
						"template4": "imported-test4",
					},
				},
			},
		},
	}

	t.Run("returns templates from config file", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			assert.Equal(t, orgID, org)
			return revision, nil
		}
		prov.EXPECT().GetAllManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(map[string]utils.ManagerProperties{
			"template1": models.ProvenanceToManagerProperties(models.ProvenanceAPI),
			"template2": models.ProvenanceToManagerProperties(models.ProvenanceFile),
		}, nil)

		result, err := sut.GetTemplates(t.Context(), orgID)
		require.NoError(t, err)

		expected := []v1.TemplateGroup{
			v1.NewTemplateGroup("",
				"template1",
				"test1",
				v1.TemplateKindGrafana,
				models.ProvenanceAPI,
			),
			v1.NewTemplateGroup("",
				"template2",
				"test2",
				v1.TemplateKindGrafana,
				models.ProvenanceFile,
			),
			v1.NewTemplateGroup("",
				"template3",
				"test3",
				v1.TemplateKindGrafana,
				models.ProvenanceNone,
			),
		}

		require.EqualValues(t, expected, result)

		prov.AssertCalled(t, "GetAllManagerProperties", mock.Anything, orgID, (&v1.TemplateGroup{}).ResourceType())
		prov.AssertExpectations(t)
	})

	t.Run("returns empty list when config file contains no templates", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
			return &legacy_storage.ConfigRevision{
				Config: &v1.AMConfigV1{},
			}, nil
		}

		result, err := sut.GetTemplates(t.Context(), 1)

		require.NoError(t, err)
		require.Empty(t, result)
		prov.AssertExpectations(t)
	})

	t.Run("returns imported templates if enabled", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		sut = sut.WithIncludeImported()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			assert.Equal(t, orgID, org)
			return revision, nil
		}
		prov.EXPECT().GetAllManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(map[string]utils.ManagerProperties{
			"template1": models.ProvenanceToManagerProperties(models.ProvenanceAPI),
			"template2": models.ProvenanceToManagerProperties(models.ProvenanceFile),
		}, nil)

		result, err := sut.GetTemplates(t.Context(), orgID)
		require.NoError(t, err)

		// Compute the UIDs that MergeTemplates assigns for imported templates so the expected
		// values stay in sync with the production UID scheme without hardcoding hash strings.
		extraCfg := revision.Config.ExtraConfigs[0]
		importedMerged, _, _, err := notifymerge.MergeTemplates(revision.Config.Templates, extraCfg.TemplateFiles, extraCfg.Identifier)
		require.NoError(t, err)
		importedUID := func(name string) v1.ResourceUID {
			for uid, tmpl := range importedMerged {
				if tmpl.Kind == v1.TemplateKindMimir && tmpl.Title == name {
					return uid
				}
			}
			t.Fatalf("imported template %q not found in merged map", name)
			return ""
		}

		expected := []v1.TemplateGroup{
			v1.NewTemplateGroup("",
				"template1",
				"test1",
				v1.TemplateKindGrafana,
				models.ProvenanceAPI,
			),
			v1.NewTemplateGroup("",
				"template2",
				"test2",
				v1.TemplateKindGrafana,
				models.ProvenanceFile,
			),
			v1.NewTemplateGroup("",
				"template3",
				"test3",
				v1.TemplateKindGrafana,
				models.ProvenanceNone,
			),
			v1.NewTemplateGroup(importedUID("template1"),
				"template1",
				"imported-test1",
				v1.TemplateKindMimir,
				models.ProvenanceConvertedPrometheus,
			),
			v1.NewTemplateGroup(importedUID("template4"),
				"template4",
				"imported-test4",
				v1.TemplateKindMimir,
				models.ProvenanceConvertedPrometheus,
			),
		}

		require.EqualValues(t, expected, result)

		prov.AssertCalled(t, "GetAllManagerProperties", mock.Anything, orgID, (&v1.TemplateGroup{}).ResourceType())
		prov.AssertExpectations(t)
	})

	t.Run("propagates errors", func(t *testing.T) {
		t.Run("when unable to read config", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			expectedErr := errors.New("test")
			store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
				return nil, expectedErr
			}

			_, err := sut.GetTemplates(t.Context(), 1)

			require.ErrorIs(t, err, expectedErr)

			prov.AssertExpectations(t)
		})

		t.Run("when provenance status fails", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()

			store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
				return revision, nil
			}

			expectedErr := errors.New("test")
			prov.EXPECT().GetAllManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(nil, expectedErr)

			_, err := sut.GetTemplates(t.Context(), 1)

			require.ErrorIs(t, err, expectedErr)

			prov.AssertExpectations(t)
		})
	})
}

func TestGetTemplate(t *testing.T) {
	orgID := int64(1)
	templateName := "template1"
	templateContent := "test1"
	importedTemplateName := "template2"
	importedTemplateContent := "imported"
	revision := &legacy_storage.ConfigRevision{
		Config: &v1.AMConfigV1{
			Templates: generateTemplates(map[string]string{
				templateName: templateContent,
			}, v1.TemplateKindGrafana),
			ExtraConfigs: []v1.ExtraConfiguration{
				{
					Identifier: "1234",
					TemplateFiles: map[string]string{
						importedTemplateName: importedTemplateContent,
					},
				},
			},
		},
	}

	t.Run("return a template from config by name", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			assert.Equal(t, orgID, org)
			return revision, nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil)

		result, err := sut.GetTemplate(t.Context(), orgID, templateName)
		require.NoError(t, err)

		expected := v1.NewTemplateGroup("",
			templateName,
			templateContent,
			v1.TemplateKindGrafana,
			models.ProvenanceAPI,
		)

		require.Equal(t, expected, result)

		prov.AssertCalled(t, "GetManagerProperties", mock.Anything, mock.MatchedBy(func(t *v1.TemplateGroup) bool {
			return t.Title == expected.Title
		}), orgID)
		prov.AssertExpectations(t)
	})

	t.Run("imported templates cannot be retrieved by name", func(t *testing.T) {
		sut, store, _ := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			assert.Equal(t, orgID, org)
			return revision, nil
		}
		_, err := sut.GetTemplate(t.Context(), orgID, importedTemplateName)
		require.ErrorIs(t, err, ErrTemplateNotFound)
	})

	t.Run("return a template from config by UID", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			assert.Equal(t, orgID, org)
			return revision, nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)

		result, err := sut.GetTemplate(t.Context(), orgID, string(v1.TemplateUID(v1.TemplateKindGrafana, templateName)))
		require.NoError(t, err)

		expected := v1.NewTemplateGroup("",
			templateName,
			templateContent,
			v1.TemplateKindGrafana,
			models.ProvenanceNone,
		)
		require.Equal(t, expected, result)
	})

	t.Run("return an imported template from config by UID", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			assert.Equal(t, orgID, org)
			return revision, nil
		}

		// Compute the UID that MergeTemplates assigns so the lookup matches production.
		extraCfg := revision.Config.ExtraConfigs[0]
		importedMerged, _, _, err := notifymerge.MergeTemplates(revision.Config.Templates, extraCfg.TemplateFiles, extraCfg.Identifier)
		require.NoError(t, err)
		var uid string
		for u, tmpl := range importedMerged {
			if tmpl.Kind == v1.TemplateKindMimir && tmpl.Title == importedTemplateName {
				uid = string(u)
				break
			}
		}
		require.NotEmpty(t, uid, "imported template UID should not be empty")

		t.Run("should be not found without flag enabled", func(t *testing.T) {
			_, err := sut.GetTemplate(t.Context(), orgID, uid)
			require.ErrorIs(t, err, ErrTemplateNotFound)
		})

		result, err := sut.WithIncludeImported().GetTemplate(t.Context(), orgID, uid)
		require.NoError(t, err)

		expected := v1.NewTemplateGroup(v1.ResourceUID(uid),
			importedTemplateName,
			importedTemplateContent,
			v1.TemplateKindMimir,
			models.ProvenanceConvertedPrometheus,
		)
		require.Equal(t, expected, result)
		prov.AssertExpectations(t)
	})

	t.Run("returns ErrTemplateNotFound when template does not exist", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			assert.Equal(t, orgID, org)
			return revision, nil
		}
		_, err := sut.GetTemplate(t.Context(), orgID, "not-found")
		require.ErrorIs(t, err, ErrTemplateNotFound)
		prov.AssertExpectations(t)
	})

	t.Run("service propagates errors", func(t *testing.T) {
		t.Run("when unable to read config", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			expectedErr := errors.New("test")
			store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
				return nil, expectedErr
			}

			_, err := sut.GetTemplate(t.Context(), 1, templateName)

			require.ErrorIs(t, err, expectedErr)

			prov.AssertExpectations(t)
		})

		t.Run("when provenance status fails", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
				return revision, nil
			}
			expectedErr := errors.New("test")
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, expectedErr)

			_, err := sut.GetTemplate(t.Context(), orgID, templateName)
			require.ErrorIs(t, err, expectedErr)

			prov.AssertExpectations(t)
		})
	})
}

func TestTemplateService_HidesMimirTemplates(t *testing.T) {
	orgID := int64(1)
	mimir := v1.NewTemplateGroup("mimir-template", "shared", "{{ define \"mimir\" }}mimir{{ end }}", v1.TemplateKindMimir, models.ProvenanceNone)
	grafana := v1.NewTemplateGroup("grafana-template", "grafana", "{{ define \"grafana\" }}grafana{{ end }}", v1.TemplateKindGrafana, models.ProvenanceNone)

	newRevision := func(templates ...v1.TemplateGroup) *legacy_storage.ConfigRevision {
		stored := make(map[v1.ResourceUID]v1.TemplateGroup, len(templates))
		for _, tmpl := range templates {
			stored[tmpl.UID] = tmpl
		}
		return &legacy_storage.ConfigRevision{
			Config: &v1.AMConfigV1{
				Templates: stored,
			},
			ConcurrencyToken: util.GenerateShortUID(),
		}
	}

	t.Run("list omits Mimir templates", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(context.Context, int64) (*legacy_storage.ConfigRevision, error) {
			return newRevision(mimir, grafana), nil
		}
		prov.EXPECT().GetAllManagerProperties(mock.Anything, orgID, mock.Anything).Return(map[string]utils.ManagerProperties{}, nil)

		result, err := sut.GetTemplates(t.Context(), orgID)

		require.NoError(t, err)
		require.Equal(t, []v1.TemplateGroup{grafana}, result)
		prov.AssertExpectations(t)
	})

	t.Run("list with only Mimir templates does not read provenance", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(context.Context, int64) (*legacy_storage.ConfigRevision, error) {
			return newRevision(mimir), nil
		}

		result, err := sut.GetTemplates(t.Context(), orgID)

		require.NoError(t, err)
		require.Empty(t, result)
		prov.AssertNotCalled(t, "GetAllManagerProperties", mock.Anything, mock.Anything, mock.Anything)
		prov.AssertExpectations(t)
	})

	t.Run("lookup by Mimir UID treats it as absent", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(context.Context, int64) (*legacy_storage.ConfigRevision, error) {
			return newRevision(mimir), nil
		}

		_, err := sut.GetTemplate(t.Context(), orgID, string(mimir.UID))

		require.ErrorIs(t, err, ErrTemplateNotFound)
		prov.AssertExpectations(t)
	})

	t.Run("ordinary upsert rejects a Grafana template when a Mimir template has the same title", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(context.Context, int64) (*legacy_storage.ConfigRevision, error) {
			return newRevision(mimir), nil
		}

		_, err := sut.UpsertTemplate(t.Context(), orgID, v1.TemplateGroup{
			Title:   mimir.Title,
			Content: "{{ define \"grafana\" }}grafana{{ end }}",
			Kind:    v1.TemplateKindGrafana,
		})

		require.ErrorIs(t, err, ErrTemplateExists)
		require.Len(t, store.Calls, 1, "nothing is saved")
		prov.AssertExpectations(t)
	})

	t.Run("rename rejects a Mimir template title", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(context.Context, int64) (*legacy_storage.ConfigRevision, error) {
			return newRevision(mimir, grafana), nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, orgID).Return(utils.ManagerProperties{}, nil)
		update := grafana
		update.Title = mimir.Title

		_, err := sut.UpdateTemplate(t.Context(), orgID, update)

		require.ErrorIs(t, err, ErrTemplateExists)
		require.Len(t, store.Calls, 1, "nothing is saved")
		prov.AssertExpectations(t)
	})

	t.Run("conditional upsert with a Mimir template title treats it as absent", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(context.Context, int64) (*legacy_storage.ConfigRevision, error) {
			return newRevision(mimir), nil
		}

		_, err := sut.UpsertTemplate(t.Context(), orgID, v1.TemplateGroup{
			Title:   mimir.Title,
			Content: "{{ define \"grafana\" }}grafana{{ end }}",
			Kind:    v1.TemplateKindGrafana,
			ResourceMetadata: v1.ResourceMetadata{
				Version: mimir.Version,
			},
		})

		require.ErrorIs(t, err, ErrTemplateNotFound)
		require.Len(t, store.Calls, 1, "nothing is saved")
		prov.AssertExpectations(t)
	})

	t.Run("update by Mimir UID treats it as absent", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(context.Context, int64) (*legacy_storage.ConfigRevision, error) {
			return newRevision(mimir), nil
		}
		update := mimir
		update.Content = "{{ define \"mimir\" }}updated{{ end }}"

		_, err := sut.UpdateTemplate(t.Context(), orgID, update)

		require.ErrorIs(t, err, ErrTemplateNotFound)
		require.Len(t, store.Calls, 1, "nothing is saved")
		prov.AssertExpectations(t)
	})

	t.Run("delete by Mimir UID is a no-op", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(context.Context, int64) (*legacy_storage.ConfigRevision, error) {
			return newRevision(mimir), nil
		}

		err := sut.DeleteTemplate(t.Context(), orgID, string(mimir.UID), models.ProvenanceNone, "")

		require.NoError(t, err)
		require.Len(t, store.Calls, 1, "nothing is saved")
		prov.AssertExpectations(t)
	})

	t.Run("WithIncludeImported exposes a promoted Mimir template", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(context.Context, int64) (*legacy_storage.ConfigRevision, error) {
			return newRevision(mimir), nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, orgID).Return(utils.ManagerProperties{}, nil)

		result, err := sut.WithIncludeImported().GetTemplate(t.Context(), orgID, string(mimir.UID))

		require.NoError(t, err)
		require.Equal(t, mimir, result)
		prov.AssertExpectations(t)
	})
}

func TestUpsertTemplate(t *testing.T) {
	orgID := int64(1)
	templateName := "template1"
	currentTemplateContent := "test1"
	amConfigToken := util.GenerateShortUID()
	currentTemplate := v1.NewTemplateGroup("", templateName, currentTemplateContent, v1.TemplateKindGrafana, models.ProvenanceNone)
	revision := func() *legacy_storage.ConfigRevision {
		return &legacy_storage.ConfigRevision{
			Config: &v1.AMConfigV1{
				Templates: map[v1.ResourceUID]v1.TemplateGroup{
					currentTemplate.UID: currentTemplate,
				},
			},
			ConcurrencyToken: amConfigToken,
		}
	}

	t.Run("adds new template to config file", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			assert.Equal(t, orgID, org)
			return &legacy_storage.ConfigRevision{
				Config:           &v1.AMConfigV1{},
				ConcurrencyToken: amConfigToken,
			}, nil
		}
		store.SaveFn = func(ctx context.Context, revision *legacy_storage.ConfigRevision) error {
			assertInTransaction(t, ctx)
			return nil
		}
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(func(ctx context.Context, o models.Provisionable, org int64, p utils.ManagerProperties) {
			assertInTransaction(t, ctx)
		}).Return(nil)

		tmpl := v1.TemplateGroup{
			Title:   "new-template",
			Content: "{{ define \"test\"}} test {{ end }}",
			ResourceMetadata: v1.ResourceMetadata{
				Manager: models.ProvenanceToManagerProperties(models.ProvenanceAPI),
				Version: "",
			},
			Kind: v1.TemplateKindGrafana,
		}

		result, err := sut.UpsertTemplate(t.Context(), orgID, tmpl)

		require.NoError(t, err)
		require.NoError(t, v1.ValidateTemplateUID(string(result.UID)), "a new template gets a valid UID")
		require.NotEqual(t, v1.TemplateUID(tmpl.Kind, tmpl.Title), result.UID, "that is not derived from its title")
		require.Equal(t, v1.NewTemplateGroup(result.UID,
			tmpl.Title,
			tmpl.Content,
			tmpl.Kind,
			tmpl.Provenance(),
		), result)

		require.Len(t, store.Calls, 2)

		require.Equal(t, "Save", store.Calls[1].Method)
		saved := store.Calls[1].Args[1].(*legacy_storage.ConfigRevision)
		assert.Equal(t, amConfigToken, saved.ConcurrencyToken)
		assert.Contains(t, saved.Config.Templates, result.UID)
		assert.Equal(t, result, saved.Config.Templates[result.UID])

		prov.AssertCalled(t, "SetManagerProperties", mock.Anything, mock.MatchedBy(func(t *v1.TemplateGroup) bool {
			return t.Title == tmpl.Title
		}), orgID, models.ProvenanceToManagerProperties(models.ProvenanceAPI))
	})

	t.Run("updates current template", func(t *testing.T) {
		t.Run("when version matches", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
				return revision(), nil
			}
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil)
			prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(func(ctx context.Context, o models.Provisionable, org int64, p utils.ManagerProperties) {
				assertInTransaction(t, ctx)
			}).Return(nil)

			tmpl := v1.TemplateGroup{
				Title:   templateName,
				Content: "{{ define \"test\"}} test {{ end }}",
				ResourceMetadata: v1.ResourceMetadata{
					Manager: models.ProvenanceToManagerProperties(models.ProvenanceAPI),
					Version: currentTemplate.Version,
				},
				Kind: v1.TemplateKindGrafana,
			}

			result, err := sut.UpsertTemplate(t.Context(), orgID, tmpl)

			require.NoError(t, err)
			assert.Equal(t, v1.NewTemplateGroup("",
				tmpl.Title,
				tmpl.Content,
				tmpl.Kind,
				tmpl.Provenance(),
			), result)

			require.Len(t, store.Calls, 2)
			require.Equal(t, "Save", store.Calls[1].Method)
			saved := store.Calls[1].Args[1].(*legacy_storage.ConfigRevision)
			assert.Equal(t, amConfigToken, saved.ConcurrencyToken)
			assert.Contains(t, saved.Config.Templates, result.UID)
			assert.Equal(t, result, saved.Config.Templates[result.UID])

			prov.AssertExpectations(t)
		})
		t.Run("bypasses optimistic concurrency validation when version is empty", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
				return revision(), nil
			}
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil)
			prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(func(ctx context.Context, o models.Provisionable, org int64, p utils.ManagerProperties) {
				assertInTransaction(t, ctx)
			}).Return(nil)

			tmpl := v1.TemplateGroup{
				Title:   templateName,
				Content: "{{ define \"test\"}} test {{ end }}",
				ResourceMetadata: v1.ResourceMetadata{
					Manager: models.ProvenanceToManagerProperties(models.ProvenanceAPI),
					Version: "",
				},
			}

			result, err := sut.UpsertTemplate(t.Context(), orgID, tmpl)

			require.NoError(t, err)
			assert.Equal(t, v1.NewTemplateGroup("",
				tmpl.Title,
				tmpl.Content,
				v1.TemplateKindGrafana,
				tmpl.Provenance(),
			), result)

			require.Equal(t, "Save", store.Calls[1].Method)
			saved := store.Calls[1].Args[1].(*legacy_storage.ConfigRevision)
			assert.Equal(t, amConfigToken, saved.ConcurrencyToken)
			assert.Contains(t, saved.Config.Templates, result.UID)
			assert.Equal(t, result, saved.Config.Templates[result.UID])
		})
	})

	t.Run("normalizes template content with no define", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			assert.Equal(t, orgID, org)
			return revision(), nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)
		prov.EXPECT().SaveSucceeds()

		tmpl := v1.TemplateGroup{
			Title:   templateName,
			Content: "content",
			ResourceMetadata: v1.ResourceMetadata{
				Manager: models.ProvenanceToManagerProperties(models.ProvenanceNone),
				Version: currentTemplate.Version,
			},
			Kind: v1.TemplateKindGrafana,
		}

		result, _ := sut.UpsertTemplate(t.Context(), orgID, tmpl)

		expectedContent := fmt.Sprintf("{{ define \"%s\" }}\n  content\n{{ end }}", templateName)
		require.Equal(t, v1.NewTemplateGroup("",
			tmpl.Title,
			expectedContent,
			tmpl.Kind,
			tmpl.Provenance(),
		), result)
	})

	t.Run("does not reject template with unknown field", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			assert.Equal(t, orgID, org)
			return revision(), nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)
		prov.EXPECT().SaveSucceeds()

		tmpl := v1.TemplateGroup{
			Title:   "name",
			Content: "{{ .NotAField }}",
		}
		_, err := sut.UpsertTemplate(t.Context(), 1, tmpl)

		require.NoError(t, err)
	})

	t.Run("rejects templates that fail validation", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()

		t.Run("empty content", func(t *testing.T) {
			tmpl := v1.TemplateGroup{
				Title:   "",
				Content: "",
			}
			_, err := sut.UpsertTemplate(t.Context(), orgID, tmpl)
			require.ErrorIs(t, err, ErrTemplateInvalid)
		})

		t.Run("invalid content", func(t *testing.T) {
			tmpl := v1.TemplateGroup{
				Title:   "",
				Content: "{{ .MyField }",
			}
			_, err := sut.UpsertTemplate(t.Context(), orgID, tmpl)
			require.ErrorIs(t, err, ErrTemplateInvalid)
		})

		require.Empty(t, store.Calls)
		prov.AssertExpectations(t)
	})

	t.Run("rejects existing templates if provenance is not right", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(), nil
		}

		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil)

		expectedErr := errors.New("test")
		sut.validator = func(_ context.Context, from, to models.Provenance) error {
			assert.Equal(t, models.ProvenanceAPI, from)
			assert.Equal(t, models.ProvenanceNone, to)
			return expectedErr
		}

		template := v1.TemplateGroup{
			Title:   "template1",
			Content: "asdf-new",
		}
		template.Manager = models.ProvenanceToManagerProperties(models.ProvenanceNone)

		_, err := sut.UpsertTemplate(t.Context(), orgID, template)

		require.ErrorIs(t, err, expectedErr)
	})

	t.Run("rejects existing templates if version is not right", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(), nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)

		template := v1.TemplateGroup{
			Title:   "template1",
			Content: "asdf-new",
			ResourceMetadata: v1.ResourceMetadata{
				Version: "bad-version",
				Manager: models.ProvenanceToManagerProperties(models.ProvenanceNone),
			},
		}

		_, err := sut.UpsertTemplate(t.Context(), orgID, template)

		require.ErrorIs(t, err, ErrVersionConflict)
		prov.AssertExpectations(t)
	})

	t.Run("rejects new template if version is set", func(t *testing.T) {
		sut, store, _ := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(), nil
		}
		template := v1.TemplateGroup{
			Title:   "template2",
			Content: "asdf-new",
			ResourceMetadata: v1.ResourceMetadata{
				Version: "version",
				Manager: models.ProvenanceToManagerProperties(models.ProvenanceNone),
			},
		}
		_, err := sut.UpsertTemplate(t.Context(), orgID, template)
		require.ErrorIs(t, err, ErrTemplateNotFound)
	})

	t.Run("rejects new template has UID ", func(t *testing.T) {
		sut, store, _ := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(), nil
		}
		template := v1.TemplateGroup{
			Title:   "template2",
			Content: "asdf-new",
			ResourceMetadata: v1.ResourceMetadata{
				UID:     "new-template",
				Manager: models.ProvenanceToManagerProperties(models.ProvenanceNone),
			},
		}
		_, err := sut.UpsertTemplate(t.Context(), orgID, template)
		require.ErrorIs(t, err, ErrTemplateNotFound)
	})

	t.Run("rejects new templates of mimir kind", func(t *testing.T) {
		sut, store, _ := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(), nil
		}
		template := v1.TemplateGroup{
			Title:   "template2",
			Content: "asdf-new",
			ResourceMetadata: v1.ResourceMetadata{
				Manager: models.ProvenanceToManagerProperties(models.ProvenanceNone),
			},
			Kind: v1.TemplateKindMimir,
		}
		_, err := sut.UpsertTemplate(t.Context(), orgID, template)
		require.ErrorIs(t, err, ErrTemplateInvalid)
	})

	t.Run("propagates errors", func(t *testing.T) {
		tmpl := v1.TemplateGroup{
			Title:   templateName,
			Content: "content",
			ResourceMetadata: v1.ResourceMetadata{
				Manager: models.ProvenanceToManagerProperties(models.ProvenanceNone),
			},
		}
		t.Run("when unable to read config", func(t *testing.T) {
			sut, store, _ := createTemplateServiceSut()
			expectedErr := errors.New("test")
			store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
				return nil, expectedErr
			}

			_, err := sut.UpsertTemplate(t.Context(), orgID, tmpl)
			require.ErrorIs(t, err, expectedErr)
		})

		t.Run("when reading provenance status fails", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
				return revision(), nil
			}
			expectedErr := errors.New("test")
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, expectedErr)

			_, err := sut.UpsertTemplate(t.Context(), orgID, tmpl)

			require.ErrorIs(t, err, expectedErr)

			prov.AssertExpectations(t)
		})

		t.Run("when provenance fails to save", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			expectedErr := errors.New("test")
			store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
				return revision(), nil
			}
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)
			prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(expectedErr)

			_, err := sut.UpsertTemplate(t.Context(), orgID, tmpl)
			require.ErrorIs(t, err, expectedErr)

			prov.AssertExpectations(t)
		})

		t.Run("when AM config fails to save", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
				return revision(), nil
			}
			expectedErr := errors.New("test")
			store.SaveFn = func(ctx context.Context, revision *legacy_storage.ConfigRevision) error {
				return expectedErr
			}
			prov.EXPECT().SaveSucceeds()
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)

			_, err := sut.UpsertTemplate(t.Context(), 1, tmpl)
			require.ErrorIs(t, err, expectedErr)
		})
	})
}

func TestCreateTemplate(t *testing.T) {
	orgID := int64(1)
	amConfigToken := util.GenerateShortUID()

	tmpl := v1.TemplateGroup{
		Title:   "new-template",
		Content: "{{ define \"test\"}} test {{ end }}",
		ResourceMetadata: v1.ResourceMetadata{
			Manager: models.ProvenanceToManagerProperties(models.ProvenanceAPI),
		},
		Kind: v1.TemplateKindGrafana,
	}

	revision := func() *legacy_storage.ConfigRevision {
		return &legacy_storage.ConfigRevision{
			Config:           &v1.AMConfigV1{},
			ConcurrencyToken: amConfigToken,
		}
	}

	t.Run("adds new template to config file", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			assert.Equal(t, orgID, org)
			return revision(), nil
		}
		store.SaveFn = func(ctx context.Context, revision *legacy_storage.ConfigRevision) error {
			assertInTransaction(t, ctx)
			return nil
		}
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(func(ctx context.Context, o models.Provisionable, org int64, p utils.ManagerProperties) {
			assertInTransaction(t, ctx)
		}).Return(nil)

		result, err := sut.CreateTemplate(t.Context(), orgID, tmpl)

		require.NoError(t, err)
		require.NoError(t, v1.ValidateTemplateUID(string(result.UID)), "a new template gets a valid UID")
		require.NotEqual(t, v1.TemplateUID(tmpl.Kind, tmpl.Title), result.UID, "that is not derived from its title")
		require.Equal(t, v1.NewTemplateGroup(result.UID,
			tmpl.Title,
			tmpl.Content,
			tmpl.Kind,
			tmpl.Provenance(),
		), result)

		require.Len(t, store.Calls, 2)

		require.Equal(t, "Save", store.Calls[1].Method)
		saved := store.Calls[1].Args[1].(*legacy_storage.ConfigRevision)
		assert.Equal(t, amConfigToken, saved.ConcurrencyToken)
		assert.Contains(t, saved.Config.Templates, result.UID)
		assert.Equal(t, result, saved.Config.Templates[result.UID])

		prov.AssertCalled(t, "SetManagerProperties", mock.Anything, mock.MatchedBy(func(t *v1.TemplateGroup) bool {
			return t.Title == tmpl.Title
		}), orgID, models.ProvenanceToManagerProperties(models.ProvenanceAPI))
	})

	t.Run("uses the UID that is given", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return &legacy_storage.ConfigRevision{Config: &v1.AMConfigV1{}, ConcurrencyToken: amConfigToken}, nil
		}
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)

		given := tmpl
		given.UID = "chosen-uid"
		result, err := sut.CreateTemplate(t.Context(), orgID, given)

		require.NoError(t, err)
		assert.Equal(t, v1.ResourceUID("chosen-uid"), result.UID)
		saved := store.Calls[1].Args[1].(*legacy_storage.ConfigRevision)
		assert.Contains(t, saved.Config.Templates, v1.ResourceUID("chosen-uid"))
	})

	t.Run("rejects a UID that is not valid", func(t *testing.T) {
		sut, store, _ := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return &legacy_storage.ConfigRevision{Config: &v1.AMConfigV1{}, ConcurrencyToken: amConfigToken}, nil
		}

		for _, uid := range []string{"Upper", "a_b", "a:b", strings.Repeat("a", 41)} {
			given := tmpl
			given.UID = v1.ResourceUID(uid)
			_, err := sut.CreateTemplate(t.Context(), orgID, given)

			require.ErrorIs(t, err, ErrTemplateInvalid, uid)
		}
		for _, c := range store.Calls {
			require.NotEqual(t, "Save", c.Method)
		}
	})

	t.Run("returns ErrTemplateUidExists if the UID is used by another template", func(t *testing.T) {
		sut, store, _ := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return &legacy_storage.ConfigRevision{
				Config: &v1.AMConfigV1{Templates: map[v1.ResourceUID]v1.TemplateGroup{
					"taken-uid": v1.NewTemplateGroup("taken-uid", "other-template", "{{ define \"other\" }}x{{ end }}", v1.TemplateKindGrafana, models.ProvenanceNone),
				}},
				ConcurrencyToken: amConfigToken,
			}, nil
		}

		given := tmpl
		given.UID = "taken-uid"
		_, err := sut.CreateTemplate(t.Context(), orgID, given)

		require.ErrorIs(t, err, ErrTemplateUidExists)
		for _, c := range store.Calls {
			require.NotEqual(t, "Save", c.Method)
		}
	})

	t.Run("returns ErrTemplateExists if template exists", func(t *testing.T) {
		sut, store, _ := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			assert.Equal(t, orgID, org)
			return &legacy_storage.ConfigRevision{
				Config: &v1.AMConfigV1{
					Templates: map[v1.ResourceUID]v1.TemplateGroup{
						tmpl.UID: tmpl,
					},
				},
				ConcurrencyToken: amConfigToken,
			}, nil
		}

		_, err := sut.CreateTemplate(t.Context(), orgID, tmpl)

		require.ErrorIs(t, err, ErrTemplateExists)
	})

	t.Run("rejects templates that fail validation", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()

		t.Run("empty content", func(t *testing.T) {
			tmpl := v1.TemplateGroup{
				Title:   "",
				Content: "",
			}
			_, err := sut.CreateTemplate(t.Context(), orgID, tmpl)
			require.ErrorIs(t, err, ErrTemplateInvalid)
		})

		t.Run("invalid content", func(t *testing.T) {
			tmpl := v1.TemplateGroup{
				Title:   "",
				Content: "{{ .MyField }",
			}
			_, err := sut.CreateTemplate(t.Context(), orgID, tmpl)
			require.ErrorIs(t, err, ErrTemplateInvalid)
		})

		t.Run("invalid kind", func(t *testing.T) {
			tmpl := v1.TemplateGroup{
				Title:   "new-template",
				Content: "{{ define \"test\"}} test {{ end }}",
				Kind:    "unknown",
			}
			_, err := sut.CreateTemplate(t.Context(), orgID, tmpl)
			require.ErrorIs(t, err, ErrTemplateInvalid)
		})

		require.Empty(t, store.Calls)
		prov.AssertExpectations(t)
	})

	t.Run("rejects templates with mimir kind", func(t *testing.T) {
		sut, _, _ := createTemplateServiceSut()

		tmpl := v1.TemplateGroup{
			Title:   "new-template",
			Content: "{{ define \"test\"}} test {{ end }}",
			Kind:    v1.TemplateKindMimir,
		}

		_, err := sut.CreateTemplate(t.Context(), orgID, tmpl)
		require.ErrorIs(t, err, ErrTemplateInvalid)
	})

	t.Run("propagates errors", func(t *testing.T) {
		t.Run("when unable to read config", func(t *testing.T) {
			sut, store, _ := createTemplateServiceSut()
			expectedErr := errors.New("test")
			store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
				return nil, expectedErr
			}

			_, err := sut.CreateTemplate(t.Context(), orgID, tmpl)
			require.ErrorIs(t, err, expectedErr)
		})

		t.Run("when provenance fails to save", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			expectedErr := errors.New("test")
			store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
				return revision(), nil
			}
			prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(expectedErr)

			_, err := sut.CreateTemplate(t.Context(), orgID, tmpl)
			require.ErrorIs(t, err, expectedErr)

			prov.AssertExpectations(t)
		})

		t.Run("when AM config fails to save", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
				return revision(), nil
			}
			expectedErr := errors.New("test")
			store.SaveFn = func(ctx context.Context, revision *legacy_storage.ConfigRevision) error {
				return expectedErr
			}
			prov.EXPECT().SaveSucceeds()
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)

			_, err := sut.CreateTemplate(t.Context(), 1, tmpl)
			require.ErrorIs(t, err, expectedErr)
		})
	})
}

func TestUpdateTemplate(t *testing.T) {
	orgID := int64(1)
	currentTemplateContent := "test1"

	tmpl := v1.TemplateGroup{
		Title:   "template1",
		Content: "{{ define \"test\"}} test {{ end }}",
		ResourceMetadata: v1.ResourceMetadata{
			Manager: models.ProvenanceToManagerProperties(models.ProvenanceAPI),
			Version: "",
		},
		Kind: v1.TemplateKindGrafana,
	}

	amConfigToken := util.GenerateShortUID()
	revision := func() *legacy_storage.ConfigRevision {
		return &legacy_storage.ConfigRevision{
			Config: &v1.AMConfigV1{
				Templates: generateTemplates(map[string]string{
					tmpl.Title: currentTemplateContent,
				}, v1.TemplateKindGrafana),
			},
			ConcurrencyToken: amConfigToken,
		}
	}

	t.Run("returns ErrTemplateNotFound if template name does not exist", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			assert.Equal(t, orgID, org)
			return &legacy_storage.ConfigRevision{
				Config:           &v1.AMConfigV1{},
				ConcurrencyToken: amConfigToken,
			}, nil
		}
		_, err := sut.UpdateTemplate(t.Context(), orgID, tmpl)

		require.ErrorIs(t, err, ErrTemplateNotFound)

		require.Len(t, store.Calls, 1)
		prov.AssertExpectations(t)
	})

	t.Run("returns ErrTemplateNotFound if template UID does not exist", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			assert.Equal(t, orgID, org)
			return &legacy_storage.ConfigRevision{
				Config: &v1.AMConfigV1{
					Templates: generateTemplates(map[string]string{
						"not-found": "test", // create a template with name that matches UID to make sure we do not search by name
						tmpl.Title:  "test",
					}, v1.TemplateKindGrafana),
				},
				ConcurrencyToken: amConfigToken,
			}, nil
		}
		tmpl := tmpl
		tmpl.UID = "not-found"
		_, err := sut.UpdateTemplate(t.Context(), orgID, tmpl)

		require.ErrorIs(t, err, ErrTemplateNotFound)

		require.Len(t, store.Calls, 1)
		prov.AssertExpectations(t)
	})

	t.Run("updates the current template", func(t *testing.T) {
		tmpl.UID = v1.TemplateUID(tmpl.Kind, tmpl.Title)
		t.Run("when version matches", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
				return revision(), nil
			}
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil)
			prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(func(ctx context.Context, o models.Provisionable, org int64, p utils.ManagerProperties) {
				assertInTransaction(t, ctx)
			}).Return(nil)

			result, err := sut.UpdateTemplate(t.Context(), orgID, tmpl)

			require.NoError(t, err)
			assert.Equal(t, v1.NewTemplateGroup("",
				tmpl.Title,
				tmpl.Content,
				tmpl.Kind,
				tmpl.Provenance(),
			), result)

			require.Len(t, store.Calls, 2)
			require.Equal(t, "Save", store.Calls[1].Method)
			saved := store.Calls[1].Args[1].(*legacy_storage.ConfigRevision)
			assert.Equal(t, amConfigToken, saved.ConcurrencyToken)
			assert.Contains(t, saved.Config.Templates, result.UID)
			assert.Equal(t, result, saved.Config.Templates[result.UID])

			prov.AssertExpectations(t)
		})
		t.Run("bypasses optimistic concurrency validation when version is empty", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
				return revision(), nil
			}
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil)
			prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(func(ctx context.Context, o models.Provisionable, org int64, p utils.ManagerProperties) {
				assertInTransaction(t, ctx)
			}).Return(nil)

			result, err := sut.UpdateTemplate(t.Context(), orgID, tmpl)

			require.NoError(t, err)
			assert.Equal(t, v1.NewTemplateGroup("",
				tmpl.Title,
				tmpl.Content,
				tmpl.Kind,
				tmpl.Provenance(),
			), result)

			require.Equal(t, "Save", store.Calls[1].Method)
			saved := store.Calls[1].Args[1].(*legacy_storage.ConfigRevision)
			assert.Equal(t, amConfigToken, saved.ConcurrencyToken)
			assert.Contains(t, saved.Config.Templates, result.UID)
			assert.Equal(t, result, saved.Config.Templates[result.UID])
		})
	})

	t.Run("renames the template and keeps its UID", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(), nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil)
		prov.EXPECT().DeleteProvenance(mock.Anything, mock.Anything, mock.Anything).Return(nil).Run(func(ctx context.Context, o models.Provisionable, org int64) {
			assertInTransaction(t, ctx)
		}).Return(nil)
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Run(func(ctx context.Context, o models.Provisionable, org int64, p utils.ManagerProperties) {
			assertInTransaction(t, ctx)
		}).Return(nil)

		oldName := tmpl.Title
		tmpl := tmpl
		tmpl.UID = v1.TemplateUID(tmpl.Kind, tmpl.Title) // UID matches the current template
		tmpl.Title = "new-template-name"                 // but name is different
		result, err := sut.UpdateTemplate(t.Context(), orgID, tmpl)

		require.NoError(t, err)
		assert.Equal(t, v1.NewTemplateGroup(tmpl.UID,
			tmpl.Title,
			tmpl.Content,
			tmpl.Kind,
			tmpl.Provenance(),
		), result)

		require.Len(t, store.Calls, 2)
		require.Equal(t, "Save", store.Calls[1].Method)
		saved := store.Calls[1].Args[1].(*legacy_storage.ConfigRevision)
		assert.Equal(t, amConfigToken, saved.ConcurrencyToken)
		require.Len(t, saved.Config.Templates, 1)
		assert.Equal(t, result, saved.Config.Templates[tmpl.UID])

		prov.AssertCalled(t, "DeleteProvenance", mock.Anything, mock.MatchedBy(func(t *v1.TemplateGroup) bool {
			return t.Title == oldName
		}), mock.Anything)
		prov.AssertExpectations(t)
	})

	t.Run("rejects rename operation if template with the new name exists", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return &legacy_storage.ConfigRevision{
				Config: &v1.AMConfigV1{
					Templates: generateTemplates(map[string]string{
						tmpl.Title:          currentTemplateContent,
						"new-template-name": "test",
					}, v1.TemplateKindGrafana),
				},
				ConcurrencyToken: amConfigToken,
			}, nil
		}

		tmpl := tmpl
		tmpl.UID = v1.TemplateUID(tmpl.Kind, tmpl.Title) // UID matches the current template
		tmpl.Title = "new-template-name"                 // but name matches another existing template
		_, err := sut.UpdateTemplate(t.Context(), orgID, tmpl)

		require.ErrorIs(t, err, ErrTemplateExists)

		prov.AssertExpectations(t)
	})

	t.Run("rejects templates that fail validation", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()

		t.Run("empty content", func(t *testing.T) {
			tmpl := v1.TemplateGroup{
				Title:   "",
				Content: "",
			}
			_, err := sut.UpdateTemplate(t.Context(), orgID, tmpl)
			require.ErrorIs(t, err, ErrTemplateInvalid)
		})

		t.Run("invalid content", func(t *testing.T) {
			tmpl := v1.TemplateGroup{
				Title:   "",
				Content: "{{ .MyField }",
			}
			_, err := sut.UpdateTemplate(t.Context(), orgID, tmpl)
			require.ErrorIs(t, err, ErrTemplateInvalid)
		})

		t.Run("invalid kind", func(t *testing.T) {
			tmpl := v1.TemplateGroup{
				Title:   "",
				Content: "",
				Kind:    "unknown",
			}
			_, err := sut.UpdateTemplate(t.Context(), orgID, tmpl)
			require.ErrorIs(t, err, ErrTemplateInvalid)
		})

		require.Empty(t, store.Calls)
		prov.AssertExpectations(t)
	})

	t.Run("rejects existing templates if provenance is not right", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(), nil
		}

		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil)

		expectedErr := errors.New("test")
		sut.validator = func(_ context.Context, from, to models.Provenance) error {
			assert.Equal(t, models.ProvenanceAPI, from)
			assert.Equal(t, models.ProvenanceNone, to)
			return expectedErr
		}

		template := v1.TemplateGroup{
			Title:   "template1",
			Content: "asdf-new",
		}
		template.UID = v1.TemplateUID(v1.TemplateKindGrafana, template.Title)
		template.Manager = models.ProvenanceToManagerProperties(models.ProvenanceNone)

		_, err := sut.UpdateTemplate(t.Context(), orgID, template)

		require.ErrorIs(t, err, expectedErr)
	})

	t.Run("rejects existing templates if version is not right", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(), nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)

		template := v1.TemplateGroup{
			Title:   "template1",
			Content: "asdf-new",
			ResourceMetadata: v1.ResourceMetadata{
				UID:     v1.TemplateUID(v1.TemplateKindGrafana, "template1"),
				Version: "bad-version",
				Manager: models.ProvenanceToManagerProperties(models.ProvenanceNone),
			},
		}

		_, err := sut.UpdateTemplate(t.Context(), orgID, template)

		require.ErrorIs(t, err, ErrVersionConflict)
		prov.AssertExpectations(t)
	})

	t.Run("rejects existing templates if kind changes", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(), nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)

		template := v1.TemplateGroup{
			Title:   "template1",
			Content: "asdf-new",
			ResourceMetadata: v1.ResourceMetadata{
				UID:     v1.TemplateUID(v1.TemplateKindGrafana, "template1"),
				Version: "bad-version",
				Manager: models.ProvenanceToManagerProperties(models.ProvenanceNone),
			},
			Kind: v1.TemplateKindMimir,
		}

		_, err := sut.UpdateTemplate(t.Context(), orgID, template)

		require.ErrorIs(t, err, ErrTemplateInvalid)
		prov.AssertExpectations(t)
	})

	t.Run("propagates errors", func(t *testing.T) {
		t.Run("when unable to read config", func(t *testing.T) {
			sut, store, _ := createTemplateServiceSut()
			expectedErr := errors.New("test")
			store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
				return nil, expectedErr
			}

			_, err := sut.UpdateTemplate(t.Context(), orgID, tmpl)
			require.ErrorIs(t, err, expectedErr)
		})

		t.Run("when reading provenance status fails", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
				return revision(), nil
			}
			expectedErr := errors.New("test")
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, expectedErr)

			_, err := sut.UpdateTemplate(t.Context(), orgID, tmpl)

			require.ErrorIs(t, err, expectedErr)

			prov.AssertExpectations(t)
		})

		t.Run("when provenance fails to save", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			expectedErr := errors.New("test")
			store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
				return revision(), nil
			}
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)
			prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(expectedErr)

			_, err := sut.UpdateTemplate(t.Context(), orgID, tmpl)
			require.ErrorIs(t, err, expectedErr)

			prov.AssertExpectations(t)
		})

		t.Run("when AM config fails to save", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
				return revision(), nil
			}
			expectedErr := errors.New("test")
			store.SaveFn = func(ctx context.Context, revision *legacy_storage.ConfigRevision) error {
				return expectedErr
			}
			prov.EXPECT().SaveSucceeds()
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)

			_, err := sut.UpdateTemplate(t.Context(), 1, tmpl)
			require.ErrorIs(t, err, expectedErr)
		})
	})
}

func TestDeleteTemplate(t *testing.T) {
	orgID := int64(1)
	templateName := "template1"
	templateContent := "test-1"
	tmplToDelete := v1.NewTemplateGroup("", templateName, templateContent, v1.TemplateKindGrafana, models.ProvenanceNone)
	templateVersion := tmplToDelete.Version
	amConfigToken := util.GenerateShortUID()
	revision := func() *legacy_storage.ConfigRevision {
		return &legacy_storage.ConfigRevision{
			Config: &v1.AMConfigV1{
				Templates: map[v1.ResourceUID]v1.TemplateGroup{
					tmplToDelete.UID: tmplToDelete,
				},
			},
			ConcurrencyToken: amConfigToken,
		}
	}

	testCase := []struct {
		name              string
		templateNameOrUid string
	}{
		{
			name:              "by name",
			templateNameOrUid: templateName,
		},
		{
			name:              "by uid",
			templateNameOrUid: string(tmplToDelete.UID),
		},
	}
	for _, tt := range testCase {
		t.Run(fmt.Sprintf("deletes template from config file %s", tt.name), func(t *testing.T) {
			t.Run("when version matches", func(t *testing.T) {
				sut, store, prov := createTemplateServiceSut()
				store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
					return revision(), nil
				}
				prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceFile), nil)
				prov.EXPECT().DeleteProvenance(mock.Anything, mock.Anything, mock.Anything).Run(func(ctx context.Context, o models.Provisionable, org int64) {
					assertInTransaction(t, ctx)
				}).Return(nil)

				err := sut.DeleteTemplate(t.Context(), orgID, tt.templateNameOrUid, models.ProvenanceFile, templateVersion)

				require.NoError(t, err)

				require.Len(t, store.Calls, 2)

				require.Equal(t, "Save", store.Calls[1].Method)
				saved := store.Calls[1].Args[1].(*legacy_storage.ConfigRevision)
				assert.Equal(t, amConfigToken, saved.ConcurrencyToken)
				assert.NotContains(t, saved.Config.Templates, tmplToDelete.UID)

				prov.AssertCalled(t, "DeleteProvenance", mock.Anything, mock.MatchedBy(func(t *v1.TemplateGroup) bool {
					return t.Title == templateName
				}), orgID)

				prov.AssertExpectations(t)
			})

			t.Run("bypasses optimistic concurrency when version is empty", func(t *testing.T) {
				sut, store, prov := createTemplateServiceSut()
				store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
					return revision(), nil
				}
				prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceFile), nil)
				prov.EXPECT().DeleteProvenance(mock.Anything, mock.Anything, mock.Anything).Run(func(ctx context.Context, o models.Provisionable, org int64) {
					assertInTransaction(t, ctx)
				}).Return(nil)

				err := sut.DeleteTemplate(t.Context(), orgID, tt.templateNameOrUid, models.ProvenanceFile, "")

				require.NoError(t, err)
				require.Len(t, store.Calls, 2)

				require.Equal(t, "Save", store.Calls[1].Method)
				saved := store.Calls[1].Args[1].(*legacy_storage.ConfigRevision)
				assert.Equal(t, amConfigToken, saved.ConcurrencyToken)
				assert.NotContains(t, saved.Config.Templates, tmplToDelete.UID)

				prov.AssertCalled(t, "DeleteProvenance", mock.Anything, mock.MatchedBy(func(t *v1.TemplateGroup) bool {
					return t.Title == templateName
				}), orgID)

				prov.AssertExpectations(t)
			})
		})
	}

	t.Run("should look by name before uid", func(t *testing.T) {
		expectedToKeep := v1.NewTemplateGroup("", templateName, templateContent, v1.TemplateKindGrafana, models.ProvenanceNone)
		// This template has a name that is the UID of expectedToKeep.
		expectedToDelete := v1.NewTemplateGroup("", string(v1.TemplateUID(v1.TemplateKindGrafana, templateName)), templateContent, v1.TemplateKindGrafana, models.ProvenanceNone)
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
			return &legacy_storage.ConfigRevision{
				Config: &v1.AMConfigV1{
					Templates: map[v1.ResourceUID]v1.TemplateGroup{
						expectedToKeep.UID:   expectedToKeep,
						expectedToDelete.UID: expectedToDelete,
					},
				},
				ConcurrencyToken: amConfigToken,
			}, nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceFile), nil)
		prov.EXPECT().DeleteProvenance(mock.Anything, mock.Anything, mock.Anything).Run(func(ctx context.Context, o models.Provisionable, org int64) {
			assertInTransaction(t, ctx)
		}).Return(nil)

		err := sut.DeleteTemplate(t.Context(), orgID, expectedToDelete.Title, models.ProvenanceFile, templateVersion)

		require.NoError(t, err)

		require.Len(t, store.Calls, 2)

		require.Equal(t, "Save", store.Calls[1].Method)
		saved := store.Calls[1].Args[1].(*legacy_storage.ConfigRevision)
		assert.Equal(t, amConfigToken, saved.ConcurrencyToken)
		assert.NotContains(t, saved.Config.Templates, expectedToDelete.UID)
		assert.Contains(t, saved.Config.Templates, expectedToKeep.UID)

		prov.AssertCalled(t, "DeleteProvenance", mock.Anything, mock.MatchedBy(func(t *v1.TemplateGroup) bool {
			return t.Title == expectedToDelete.Title
		}), orgID)

		prov.AssertExpectations(t)
	})

	t.Run("does not error when deleting templates that do not exist", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
			return revision(), nil
		}

		err := sut.DeleteTemplate(t.Context(), orgID, "not-found", models.ProvenanceNone, "")

		require.NoError(t, err)

		prov.AssertExpectations(t)
	})

	t.Run("errors if provenance is not right", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
			return revision(), nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil)

		expectedErr := errors.New("test")
		sut.validator = func(_ context.Context, from, to models.Provenance) error {
			assert.Equal(t, models.ProvenanceAPI, from)
			assert.Equal(t, models.ProvenanceNone, to)
			return expectedErr
		}

		err := sut.DeleteTemplate(t.Context(), 1, templateName, models.ProvenanceNone, "")

		require.ErrorIs(t, err, expectedErr)

		prov.AssertExpectations(t)
	})

	t.Run("errors if version is not right", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
			return revision(), nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil)

		err := sut.DeleteTemplate(t.Context(), 1, templateName, models.ProvenanceNone, "bad-version")

		require.ErrorIs(t, err, ErrVersionConflict)
	})

	t.Run("propagates errors", func(t *testing.T) {
		t.Run("when unable to read config", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			expectedErr := errors.New("test")
			store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
				return nil, expectedErr
			}

			err := sut.DeleteTemplate(t.Context(), orgID, templateName, models.ProvenanceNone, templateVersion)

			require.ErrorIs(t, err, expectedErr)

			prov.AssertExpectations(t)
		})

		t.Run("when reading provenance status fails", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
				return revision(), nil
			}
			expectedErr := errors.New("test")
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, expectedErr)

			err := sut.DeleteTemplate(t.Context(), orgID, templateName, models.ProvenanceNone, templateVersion)

			require.ErrorIs(t, err, expectedErr)

			prov.AssertExpectations(t)
		})

		t.Run("when provenance fails to save", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			expectedErr := errors.New("test")
			store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
				return revision(), nil
			}
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)
			prov.EXPECT().DeleteProvenance(mock.Anything, mock.Anything, mock.Anything).Return(expectedErr)

			err := sut.DeleteTemplate(t.Context(), orgID, templateName, models.ProvenanceNone, templateVersion)

			require.ErrorIs(t, err, expectedErr)

			prov.AssertExpectations(t)
		})

		t.Run("when AM config fails to save", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			store.GetFn = func(ctx context.Context, orgID int64) (*legacy_storage.ConfigRevision, error) {
				return revision(), nil
			}
			expectedErr := errors.New("test")
			store.SaveFn = func(ctx context.Context, revision *legacy_storage.ConfigRevision) error {
				return expectedErr
			}
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)

			err := sut.DeleteTemplate(t.Context(), orgID, templateName, models.ProvenanceNone, templateVersion)

			require.ErrorIs(t, err, expectedErr)
		})
	})
}

func createTemplateServiceSut() (*TemplateService, *legacy_storage.AlertmanagerConfigStoreFake, *MockProvisioningStore) {
	store := &legacy_storage.AlertmanagerConfigStoreFake{}
	provStore := &MockProvisioningStore{}
	return &TemplateService{
		configStore:     store,
		provenanceStore: provStore,
		xact:            newNopTransactionManager(),
		log:             log.NewNopLogger(),
		validator:       validation.ValidateProvenanceRelaxed,
		limitsProvider:  &NoopLimitsProvider{},
	}, store, provStore
}

func TestTemplateService_LimitsValidation(t *testing.T) {
	orgID := int64(1)
	amConfigToken := util.GenerateShortUID()

	newTmpl := v1.NewTemplateGroup("", "new-template", "{{ define \"test\"}} test {{ end }}", v1.TemplateKindGrafana, models.ProvenanceAPI)

	revision := func(existingCount int) *legacy_storage.ConfigRevision {
		templates := make(map[v1.ResourceUID]v1.TemplateGroup, existingCount)
		for i := range existingCount {
			tmpl := v1.NewTemplateGroup("", fmt.Sprintf("existing-%d", i), "content", v1.TemplateKindGrafana, models.ProvenanceNone)
			templates[tmpl.UID] = tmpl
		}
		return &legacy_storage.ConfigRevision{
			Config: &v1.AMConfigV1{
				Templates: templates,
			},
			ConcurrencyToken: amConfigToken,
		}
	}

	t.Run("CreateTemplate fails when template count limit exceeded", func(t *testing.T) {
		sut, store, _ := createTemplateServiceSut()
		sut.limitsProvider = &mockLimitsProvider{
			limits: &client.TenantLimits{
				Templates: &client.TemplateLimits{
					MaxTemplatesCount:    5,
					MaxTemplateSizeBytes: 0, // unlimited
				},
			},
		}
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(5), nil // Already at the limit
		}

		_, err := sut.CreateTemplate(t.Context(), orgID, newTmpl)

		require.ErrorIs(t, err, ErrTemplateLimitExceeded)
	})

	t.Run("CreateTemplate fails when template size limit exceeded", func(t *testing.T) {
		sut, store, _ := createTemplateServiceSut()
		sut.limitsProvider = &mockLimitsProvider{
			limits: &client.TenantLimits{
				Templates: &client.TemplateLimits{
					MaxTemplatesCount:    0, // unlimited
					MaxTemplateSizeBytes: 10,
				},
			},
		}
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(0), nil
		}

		largeTmpl := newTmpl
		largeTmpl.Content = "{{ define \"test\"}} this is a very long template content {{ end }}"

		_, err := sut.CreateTemplate(t.Context(), orgID, largeTmpl)

		require.ErrorIs(t, err, ErrTemplateSizeExceeded)
	})

	t.Run("CreateTemplate succeeds when under limits", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		sut.limitsProvider = &mockLimitsProvider{
			limits: &client.TenantLimits{
				Templates: &client.TemplateLimits{
					MaxTemplatesCount:    10,
					MaxTemplateSizeBytes: 1000,
				},
			},
		}
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(5), nil
		}
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)

		_, err := sut.CreateTemplate(t.Context(), orgID, newTmpl)

		require.NoError(t, err)
	})

	t.Run("CreateTemplate succeeds when limits are nil", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		sut.limitsProvider = &mockLimitsProvider{
			limits: nil,
		}
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(100), nil
		}
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)

		_, err := sut.CreateTemplate(t.Context(), orgID, newTmpl)

		require.NoError(t, err)
	})

	t.Run("CreateTemplate succeeds when limits are zero (unlimited)", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		sut.limitsProvider = &mockLimitsProvider{
			limits: &client.TenantLimits{
				Templates: &client.TemplateLimits{
					MaxTemplatesCount:    0, // unlimited
					MaxTemplateSizeBytes: 0, // unlimited
				},
			},
		}
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(100), nil
		}
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)

		_, err := sut.CreateTemplate(t.Context(), orgID, newTmpl)

		require.NoError(t, err)
	})

	t.Run("CreateTemplate succeeds when limits provider returns error (fail open)", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		sut.limitsProvider = &mockLimitsProvider{
			err: errors.New("failed to fetch limits"),
		}
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(100), nil
		}
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)

		_, err := sut.CreateTemplate(t.Context(), orgID, newTmpl)

		require.NoError(t, err)
	})

	t.Run("UpdateTemplate fails when template size limit exceeded", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		existingTemplateName := "existing-template"
		sut.limitsProvider = &mockLimitsProvider{
			limits: &client.TenantLimits{
				Templates: &client.TemplateLimits{
					MaxTemplatesCount:    100, // Should not matter for updates
					MaxTemplateSizeBytes: 10,
				},
			},
		}
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return &legacy_storage.ConfigRevision{
				Config: &v1.AMConfigV1{
					Templates: generateTemplates(map[string]string{
						existingTemplateName: "short",
					}, v1.TemplateKindGrafana),
				},
				ConcurrencyToken: amConfigToken,
			}, nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)

		largeTmpl := v1.TemplateGroup{
			ResourceMetadata: v1.ResourceMetadata{UID: v1.TemplateUID(v1.TemplateKindGrafana, existingTemplateName)},
			Title:            existingTemplateName,
			Content:          "{{ define \"test\"}} this is a very long template content that exceeds the limit {{ end }}",
		}

		_, err := sut.UpdateTemplate(t.Context(), orgID, largeTmpl)

		require.ErrorIs(t, err, ErrTemplateSizeExceeded)
	})

	t.Run("UpdateTemplate does not check count limit", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		existingTemplateName := "existing-1"
		sut.limitsProvider = &mockLimitsProvider{
			limits: &client.TenantLimits{
				Templates: &client.TemplateLimits{
					MaxTemplatesCount:    1, // Way under current count
					MaxTemplateSizeBytes: 10000,
				},
			},
		}
		// Create a revision with many templates (over the count limit)
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(99), nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)

		updateTmpl := v1.TemplateGroup{
			ResourceMetadata: v1.ResourceMetadata{UID: v1.TemplateUID(v1.TemplateKindGrafana, existingTemplateName)},
			Title:            existingTemplateName,
			Content:          "{{ define \"test\"}} updated content {{ end }}",
		}

		// Update should succeed because count limit doesn't apply to updates
		_, err := sut.UpdateTemplate(t.Context(), orgID, updateTmpl)

		require.NoError(t, err)
	})
}

// mockLimitsProvider is a test implementation of LimitsProvider
type mockLimitsProvider struct {
	limits *client.TenantLimits
	err    error
}

func (m *mockLimitsProvider) GetLimits(_ context.Context) (*client.TenantLimits, error) {
	return m.limits, m.err
}

func TestTemplateManagerProperties(t *testing.T) {
	orgID := int64(1)
	terraform := utils.ManagerProperties{Kind: utils.ManagerKindTerraform, Identity: "tf-id"}
	newRevision := func() *legacy_storage.ConfigRevision {
		return &legacy_storage.ConfigRevision{
			Config: &v1.AMConfigV1{
				Templates: generateTemplates(map[string]string{
					"managed": "{{ define \"managed\" }}managed{{ end }}",
					"legacy":  "{{ define \"legacy\" }}legacy{{ end }}",
				}, v1.TemplateKindGrafana),
			},
		}
	}

	t.Run("reads assign the stored manager to the template metadata", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		prov.ExpectedCalls = nil
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return newRevision(), nil
		}
		// The provisioning store keys templates by title. For legacy rows without a manager kind, it
		// returns the manager derived from the stored provenance.
		prov.EXPECT().GetAllManagerProperties(mock.Anything, orgID, mock.Anything).Return(map[string]utils.ManagerProperties{
			"managed": terraform,
			"legacy":  models.ProvenanceToManagerProperties(models.ProvenanceFile),
		}, nil)
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, orgID).Return(terraform, nil)

		result, err := sut.GetTemplates(t.Context(), orgID)
		require.NoError(t, err)
		require.Len(t, result, 2)
		byTitle := make(map[string]v1.TemplateGroup, len(result))
		for _, r := range result {
			byTitle[r.Title] = r
		}
		assert.Equal(t, terraform, byTitle["managed"].Manager)
		assert.Equal(t, models.ProvenanceAPI, byTitle["managed"].Provenance())
		assert.Equal(t, models.ProvenanceToManagerProperties(models.ProvenanceFile), byTitle["legacy"].Manager)
		assert.Equal(t, models.ProvenanceFile, byTitle["legacy"].Provenance())

		single, err := sut.GetTemplate(t.Context(), orgID, "managed")
		require.NoError(t, err)
		assert.Equal(t, terraform, single.Manager)
		assert.Equal(t, models.ProvenanceAPI, single.Provenance())
	})

	t.Run("create persists the template's manager and derives its provenance", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return newRevision(), nil
		}
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, orgID, terraform).Return(nil)

		tmpl := v1.NewTemplateGroup("", "new", "{{ define \"new\" }}new{{ end }}", v1.TemplateKindGrafana, models.ProvenanceNone)
		tmpl.Manager = terraform
		result, err := sut.CreateTemplate(t.Context(), orgID, tmpl)
		require.NoError(t, err)

		assert.Equal(t, terraform, result.Manager)
		assert.Equal(t, models.ProvenanceAPI, result.Provenance())
		prov.AssertExpectations(t)
	})

	t.Run("legacy update keeps the stored manager when the provenance matches it", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return newRevision(), nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, orgID).Return(terraform, nil)
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, orgID, terraform).Return(nil)

		tmpl := v1.NewTemplateGroup("", "managed", "{{ define \"managed\" }}updated{{ end }}", v1.TemplateKindGrafana, models.ProvenanceAPI)
		tmpl.Version = ""
		result, err := sut.UpsertTemplate(t.Context(), orgID, tmpl)
		require.NoError(t, err)

		assert.Equal(t, terraform, result.Manager)
		prov.AssertExpectations(t)
	})

	t.Run("legacy update with a different provenance replaces the stored manager", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return newRevision(), nil
		}
		fileManager := models.ProvenanceToManagerProperties(models.ProvenanceFile)
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, orgID).Return(terraform, nil)
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, orgID, fileManager).Return(nil)

		tmpl := v1.NewTemplateGroup("", "managed", "{{ define \"managed\" }}updated{{ end }}", v1.TemplateKindGrafana, models.ProvenanceFile)
		tmpl.Version = ""
		result, err := sut.UpsertTemplate(t.Context(), orgID, tmpl)
		require.NoError(t, err)

		assert.Equal(t, fileManager, result.Manager)
		prov.AssertExpectations(t)
	})
}

func generateTemplates(templates map[string]string, kind v1.TemplateKind) map[v1.ResourceUID]v1.TemplateGroup {
	templatesUIDs := make(map[v1.ResourceUID]v1.TemplateGroup, len(templates))
	for name, content := range templates {
		tmpl := v1.NewTemplateGroup("", name, content, kind, models.ProvenanceNone)
		templatesUIDs[tmpl.UID] = tmpl
	}
	return templatesUIDs
}

// A template is found by its title, and stays a single entry when it is changed, whatever UID it is stored under.
func TestTemplateServiceWithUIDsNotDerivedFromTitles(t *testing.T) {
	orgID := int64(1)
	amConfigToken := util.GenerateShortUID()
	const storedUID = v1.ResourceUID("stored-uid")
	stored := v1.NewTemplateGroup(storedUID, "template1", "{{ define \"test\"}} test {{ end }}", v1.TemplateKindGrafana, models.ProvenanceNone)
	revision := func() *legacy_storage.ConfigRevision {
		return &legacy_storage.ConfigRevision{
			Config: &v1.AMConfigV1{
				Templates: map[v1.ResourceUID]v1.TemplateGroup{storedUID: stored},
			},
			ConcurrencyToken: amConfigToken,
		}
	}
	newSut := func(t *testing.T) (*TemplateService, *legacy_storage.AlertmanagerConfigStoreFake, *MockProvisioningStore) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return revision(), nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
		prov.EXPECT().DeleteProvenance(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
		return sut, store, prov
	}
	savedTemplates := func(t *testing.T, store *legacy_storage.AlertmanagerConfigStoreFake) map[v1.ResourceUID]v1.TemplateGroup {
		require.Equal(t, "Save", store.Calls[len(store.Calls)-1].Method)
		return store.Calls[len(store.Calls)-1].Args[1].(*legacy_storage.ConfigRevision).Config.Templates
	}

	t.Run("gets the template by name", func(t *testing.T) {
		sut, _, _ := newSut(t)

		result, err := sut.GetTemplate(t.Context(), orgID, stored.Title)

		require.NoError(t, err)
		assert.Equal(t, storedUID, result.UID)
	})

	t.Run("gets the template by UID", func(t *testing.T) {
		sut, _, _ := newSut(t)

		result, err := sut.GetTemplate(t.Context(), orgID, string(storedUID))

		require.NoError(t, err)
		assert.Equal(t, stored.Title, result.Title)
	})

	t.Run("does not update a template without a UID by its title", func(t *testing.T) {
		sut, store, _ := newSut(t)
		update := stored
		update.UID = ""
		update.Version = ""

		_, err := sut.UpdateTemplate(t.Context(), orgID, update)

		require.ErrorIs(t, err, ErrTemplateNotFound)
		require.Len(t, store.Calls, 1, "nothing is saved")
	})

	t.Run("updates the template by UID", func(t *testing.T) {
		sut, store, _ := newSut(t)
		update := stored
		update.Content = "{{ define \"test\"}} updated {{ end }}"
		update.Version = ""

		result, err := sut.UpdateTemplate(t.Context(), orgID, update)

		require.NoError(t, err)
		templates := savedTemplates(t, store)
		require.Len(t, templates, 1, "the template must not be added next to the one that was stored")
		assert.Equal(t, storedUID, result.UID, "the template keeps its UID")
		assert.Equal(t, update.Content, templates[storedUID].Content)
	})

	t.Run("renames the template by UID", func(t *testing.T) {
		sut, store, prov := newSut(t)
		update := stored
		update.Title = "renamed"
		update.Version = ""

		result, err := sut.UpdateTemplate(t.Context(), orgID, update)

		require.NoError(t, err)
		templates := savedTemplates(t, store)
		require.Len(t, templates, 1, "the template must not be left under its previous entry")
		assert.Equal(t, storedUID, result.UID, "the template keeps its UID when it is renamed")
		assert.Equal(t, "renamed", templates[storedUID].Title)
		prov.AssertCalled(t, "DeleteProvenance", mock.Anything, mock.MatchedBy(func(t *v1.TemplateGroup) bool {
			return t.Title == stored.Title
		}), orgID)
	})

	t.Run("upserts the template by title", func(t *testing.T) {
		sut, store, _ := newSut(t)
		update := stored
		update.UID = ""
		update.Content = "{{ define \"test\"}} updated {{ end }}"
		update.Version = ""

		result, err := sut.UpsertTemplate(t.Context(), orgID, update)

		require.NoError(t, err)
		templates := savedTemplates(t, store)
		require.Len(t, templates, 1, "the template must not be added next to the one that was stored")
		assert.Equal(t, storedUID, result.UID, "the template keeps its UID")
		assert.Equal(t, update.Content, templates[storedUID].Content)
	})

	t.Run("deletes the template by name", func(t *testing.T) {
		sut, store, _ := newSut(t)

		err := sut.DeleteTemplate(t.Context(), orgID, stored.Title, models.ProvenanceNone, "")

		require.NoError(t, err)
		assert.Empty(t, savedTemplates(t, store))
	})
}

// Addressing a template by UID only never takes the title of another template for it, unlike addressing it by name or UID.
func TestTemplateServiceByUID(t *testing.T) {
	orgID := int64(1)
	amConfigToken := util.GenerateShortUID()
	const uid = v1.ResourceUID("template-uid")
	target := v1.NewTemplateGroup(uid, "target", "{{ define \"target\"}} test {{ end }}", v1.TemplateKindGrafana, models.ProvenanceNone)
	// This template has the UID of the target as its title.
	decoy := v1.NewTemplateGroup("decoy-uid", string(uid), "{{ define \"decoy\"}} test {{ end }}", v1.TemplateKindGrafana, models.ProvenanceNone)
	newSut := func(t *testing.T) (*TemplateService, *legacy_storage.AlertmanagerConfigStoreFake, *MockProvisioningStore) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return &legacy_storage.ConfigRevision{
				Config: &v1.AMConfigV1{
					Templates: map[v1.ResourceUID]v1.TemplateGroup{target.UID: target, decoy.UID: decoy},
				},
				ConcurrencyToken: amConfigToken,
			}, nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(utils.ManagerProperties{}, nil)
		prov.EXPECT().DeleteProvenance(mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
		return sut, store, prov
	}

	t.Run("gets the template with the UID", func(t *testing.T) {
		sut, _, _ := newSut(t)

		byName, err := sut.GetTemplate(t.Context(), orgID, string(uid))
		require.NoError(t, err)
		require.Equal(t, decoy.UID, byName.UID, "by name, the title is looked at first")

		byUID, err := sut.GetTemplateByUID(t.Context(), orgID, string(uid))
		require.NoError(t, err)
		assert.Equal(t, target.UID, byUID.UID)
	})

	t.Run("does not get a template by its title", func(t *testing.T) {
		sut, _, _ := newSut(t)

		_, err := sut.GetTemplateByUID(t.Context(), orgID, target.Title)

		require.ErrorIs(t, err, ErrTemplateNotFound)
	})

	t.Run("deletes the template with the UID", func(t *testing.T) {
		sut, store, _ := newSut(t)

		err := sut.DeleteTemplateByUID(t.Context(), orgID, string(uid), models.ProvenanceNone, "")

		require.NoError(t, err)
		saved := store.Calls[len(store.Calls)-1].Args[1].(*legacy_storage.ConfigRevision).Config.Templates
		assert.NotContains(t, saved, target.UID)
		assert.Contains(t, saved, decoy.UID)
	})

	t.Run("does not delete a template by its title", func(t *testing.T) {
		sut, store, _ := newSut(t)

		err := sut.DeleteTemplateByUID(t.Context(), orgID, target.Title, models.ProvenanceNone, "")

		require.NoError(t, err)
		require.Len(t, store.Calls, 1, "nothing is saved as there is nothing to delete")
	})
}

// createCheckedTemplateServiceSut returns a service that rejects templates appending a '/'-prefixed path to ExternalURL.
func createCheckedTemplateServiceSut() (*TemplateService, *legacy_storage.AlertmanagerConfigStoreFake, *MockProvisioningStore) {
	sut, store, prov := createTemplateServiceSut()
	return sut.WithExternalURLCheck(), store, prov
}

func TestTemplateService_ExternalURLJoin(t *testing.T) {
	orgID := int64(1)
	badContent := `{{ define "link" }}{{ .ExternalURL }}/alerting/list{{ end }}`
	goodContent := `{{ define "link" }}{{ .ExternalURL }}alerting/list{{ end }}`
	newTmpl := func(content string) v1.TemplateGroup {
		return v1.TemplateGroup{
			Title:            "link",
			Content:          content,
			Kind:             v1.TemplateKindGrafana,
			ResourceMetadata: v1.ResourceMetadata{Manager: models.ProvenanceToManagerProperties(models.ProvenanceAPI)},
		}
	}
	revisionWithStored := func(content string) *legacy_storage.ConfigRevision {
		return &legacy_storage.ConfigRevision{
			Config:           &v1.AMConfigV1{Templates: generateTemplates(map[string]string{"link": content}, v1.TemplateKindGrafana)},
			ConcurrencyToken: util.GenerateShortUID(),
		}
	}

	t.Run("create", func(t *testing.T) {
		t.Run("rejects a path appended with a leading slash", func(t *testing.T) {
			for name, content := range map[string]string{
				"dot context":               badContent,
				"root context $":            `{{ define "link" }}{{ $.ExternalURL }}/d/abc{{ end }}`,
				"trim marker, space, slash": `{{ define "link" }}{{ .ExternalURL -}} /d/abc{{ end }}`,
			} {
				t.Run(name, func(t *testing.T) {
					sut, store, _ := createCheckedTemplateServiceSut()
					store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
						return &legacy_storage.ConfigRevision{Config: &v1.AMConfigV1{}}, nil
					}

					_, err := sut.CreateTemplate(t.Context(), orgID, newTmpl(content))

					require.ErrorIs(t, err, ErrTemplateInvalid)
					tmpl := newTmpl(content)
					require.ErrorContains(t, tmpl.ValidateExternalURLJoin(), "double slash")
					require.Len(t, store.Calls, 1, "nothing is saved")
				})
			}
		})

		t.Run("allows templates that do not append a leading slash", func(t *testing.T) {
			for name, content := range map[string]string{
				"path without leading slash":  goodContent,
				"no path appended":            `{{ define "link" }}{{ .ExternalURL }}{{ end }}`,
				"space before slash, no trim": `{{ define "link" }}{{ .ExternalURL }} /alerting/list{{ end }}`,
				"slash unrelated to the URL":  `{{ define "link" }}{{ .Alerts.Firing | len }}/3{{ end }}`,
				"label named ExternalURL":     `{{ define "link" }}{{ .CommonLabels.ExternalURL }}/path{{ end }}`,
			} {
				t.Run(name, func(t *testing.T) {
					sut, store, prov := createCheckedTemplateServiceSut()
					store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
						return &legacy_storage.ConfigRevision{Config: &v1.AMConfigV1{}}, nil
					}
					prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)

					_, err := sut.CreateTemplate(t.Context(), orgID, newTmpl(content))

					require.NoError(t, err)
				})
			}
		})

		t.Run("allows the bad template when the ExternalURL check is not enabled", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
				return &legacy_storage.ConfigRevision{Config: &v1.AMConfigV1{}}, nil
			}
			prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)

			_, err := sut.CreateTemplate(t.Context(), orgID, newTmpl(badContent))

			require.NoError(t, err)
		})
	})

	t.Run("update", func(t *testing.T) {
		stored := v1.NewTemplateGroup("", "link", badContent, v1.TemplateKindGrafana, models.ProvenanceNone)

		t.Run("rejects a bad template even if its content is unchanged", func(t *testing.T) {
			sut, store, prov := createCheckedTemplateServiceSut()
			store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
				return revisionWithStored(badContent), nil
			}
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil)
			tmpl := newTmpl(badContent)
			tmpl.UID = stored.UID

			_, err := sut.UpdateTemplate(t.Context(), orgID, tmpl)

			require.ErrorIs(t, err, ErrTemplateInvalid)
			require.Len(t, store.Calls, 1, "nothing is saved")
		})

		t.Run("allows the update that fixes the template", func(t *testing.T) {
			sut, store, prov := createCheckedTemplateServiceSut()
			store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
				return revisionWithStored(badContent), nil
			}
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil)
			prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
			tmpl := newTmpl(goodContent)
			tmpl.UID = stored.UID

			_, err := sut.UpdateTemplate(t.Context(), orgID, tmpl)

			require.NoError(t, err)
		})

		t.Run("allows the bad template when the ExternalURL check is not enabled", func(t *testing.T) {
			sut, store, prov := createTemplateServiceSut()
			store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
				return revisionWithStored(badContent), nil
			}
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil)
			prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
			tmpl := newTmpl(badContent)
			tmpl.UID = stored.UID

			_, err := sut.UpdateTemplate(t.Context(), orgID, tmpl)

			require.NoError(t, err)
		})
	})

	t.Run("upsert rejects a bad template", func(t *testing.T) {
		sut, store, _ := createCheckedTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return &legacy_storage.ConfigRevision{Config: &v1.AMConfigV1{}}, nil
		}

		_, err := sut.UpsertTemplate(t.Context(), orgID, newTmpl(badContent))

		require.ErrorIs(t, err, ErrTemplateInvalid)
	})

	t.Run("check on change only", func(t *testing.T) {
		newSut := func(stored string) (*TemplateService, *MockProvisioningStore) {
			sut, store, prov := createCheckedTemplateServiceSut()
			sut = sut.WithExternalURLCheckOnChange()
			store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
				if stored == "" {
					return &legacy_storage.ConfigRevision{Config: &v1.AMConfigV1{}}, nil
				}
				return revisionWithStored(stored), nil
			}
			return sut, prov
		}

		t.Run("upsert rejects a new bad template", func(t *testing.T) {
			sut, _ := newSut("")

			_, err := sut.UpsertTemplate(t.Context(), orgID, newTmpl(badContent))

			require.ErrorIs(t, err, ErrTemplateInvalid)
		})

		t.Run("upsert allows an unchanged bad template", func(t *testing.T) {
			sut, prov := newSut(badContent)
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil)
			prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)

			_, err := sut.UpsertTemplate(t.Context(), orgID, newTmpl(badContent))

			require.NoError(t, err)
		})

		t.Run("upsert rejects a changed bad template", func(t *testing.T) {
			sut, prov := newSut(badContent)
			prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil)

			_, err := sut.UpsertTemplate(t.Context(), orgID, newTmpl(`{{ define "link" }}x{{ .ExternalURL }}/d/abc{{ end }}`))

			require.ErrorIs(t, err, ErrTemplateInvalid)
		})
	})

	t.Run("does not check Mimir templates", func(t *testing.T) {
		tmpl := newTmpl(badContent)
		tmpl.Kind = v1.TemplateKindMimir

		require.NoError(t, tmpl.ValidateExternalURLJoin())
	})
}

func TestTemplateService_ExternalURLRenderer(t *testing.T) {
	orgID := int64(1)
	// The static check cannot see the slash behind the template call.
	indirect := `{{ define "link" }}{{ template "base" . }}/alerting/list{{ end }}`
	newTmpl := func(kind v1.TemplateKind) v1.TemplateGroup {
		return v1.TemplateGroup{
			Title:            "link",
			Content:          indirect,
			Kind:             kind,
			ResourceMetadata: v1.ResourceMetadata{Manager: models.ProvenanceToManagerProperties(models.ProvenanceAPI)},
		}
	}
	setup := func(r ExternalURLRenderer) *TemplateService {
		sut, store, prov := createCheckedTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return &legacy_storage.ConfigRevision{Config: &v1.AMConfigV1{}}, nil
		}
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
		return sut.WithExternalURLRenderer(r)
	}

	t.Run("rejects when the rendered output has a double slash", func(t *testing.T) {
		sut := setup(func(ctx context.Context, org int64, name string, tmpls []v1.TemplateGroup) ([]string, error) {
			require.Equal(t, orgID, org)
			require.Equal(t, "link", name)
			require.Len(t, tmpls, 1)
			require.Equal(t, indirect, tmpls[0].Content)
			return []string{"double slash"}, nil
		})

		_, err := sut.CreateTemplate(t.Context(), orgID, newTmpl(v1.TemplateKindGrafana))

		require.ErrorIs(t, err, ErrTemplateInvalid)
	})

	t.Run("allows when there are no warnings", func(t *testing.T) {
		sut := setup(func(context.Context, int64, string, []v1.TemplateGroup) ([]string, error) { return nil, nil })

		_, err := sut.CreateTemplate(t.Context(), orgID, newTmpl(v1.TemplateKindGrafana))

		require.NoError(t, err)
	})

	t.Run("fails open when rendering fails", func(t *testing.T) {
		sut := setup(func(context.Context, int64, string, []v1.TemplateGroup) ([]string, error) {
			return nil, errors.New("boom")
		})

		_, err := sut.CreateTemplate(t.Context(), orgID, newTmpl(v1.TemplateKindGrafana))

		require.NoError(t, err)
	})

	t.Run("is not used when the ExternalURL check is off", func(t *testing.T) {
		sut, store, prov := createTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return &legacy_storage.ConfigRevision{Config: &v1.AMConfigV1{}}, nil
		}
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil)
		sut = sut.WithExternalURLRenderer(func(context.Context, int64, string, []v1.TemplateGroup) ([]string, error) {
			t.Fatal("renderer must not be called")
			return nil, nil
		})

		_, err := sut.CreateTemplate(t.Context(), orgID, newTmpl(v1.TemplateKindGrafana))

		require.NoError(t, err)
	})

	t.Run("renders against the templates of the revision being saved", func(t *testing.T) {
		helper := v1.NewTemplateGroup("", "helpers", `{{ define "base" }}{{ .ExternalURL }}{{ end }}`, v1.TemplateKindGrafana, models.ProvenanceAPI)
		stored := v1.NewTemplateGroup("", "link", `{{ define "link" }}old{{ end }}`, v1.TemplateKindGrafana, models.ProvenanceAPI)
		sut, store, prov := createCheckedTemplateServiceSut()
		store.GetFn = func(ctx context.Context, org int64) (*legacy_storage.ConfigRevision, error) {
			return &legacy_storage.ConfigRevision{
				Config:           &v1.AMConfigV1{Templates: map[v1.ResourceUID]v1.TemplateGroup{helper.UID: helper, stored.UID: stored}},
				ConcurrencyToken: util.GenerateShortUID(),
			}, nil
		}
		prov.EXPECT().GetManagerProperties(mock.Anything, mock.Anything, mock.Anything).Return(models.ProvenanceToManagerProperties(models.ProvenanceAPI), nil).Maybe()
		prov.EXPECT().SetManagerProperties(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
		var got []v1.TemplateGroup
		sut = sut.WithExternalURLRenderer(func(_ context.Context, _ int64, _ string, tmpls []v1.TemplateGroup) ([]string, error) {
			got = tmpls
			return nil, nil
		})
		updated := newTmpl(v1.TemplateKindGrafana)
		updated.UID = stored.UID

		_, err := sut.UpdateTemplate(t.Context(), orgID, updated)

		require.NoError(t, err)
		require.Len(t, got, 2, "the other template and the saved one, not the stored version of the saved one")
		contents := map[string]string{}
		for _, g := range got {
			contents[g.Title] = g.Content
		}
		require.Equal(t, helper.Content, contents["helpers"])
		require.Equal(t, indirect, contents["link"])
	})
}

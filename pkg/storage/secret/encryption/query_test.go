package encryption

import (
	"testing"
	"text/template"
	"time"

	"github.com/grafana/grafana/pkg/registry/apis/secret/contracts"
	"github.com/grafana/grafana/pkg/storage/unified/sql/sqltemplate/mocks"
)

func TestEncryptedValueQueries(t *testing.T) {
	untilTime := int64(1234)
	mocks.CheckQuerySnapshots(t, mocks.TemplateTestSetup{
		RootDir: "testdata",
		Templates: map[*template.Template][]mocks.TemplateTestCase{
			sqlEncryptedValueCreate: {
				{
					Name: "create",
					Data: &createEncryptedValue{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Row: &EncryptedValue{
							Namespace:     "ns",
							Name:          "n1",
							Version:       1,
							EncryptedData: []byte("secret"),
							DataKeyID:     "test-data-key-id",
							Created:       1234,
							Updated:       5678,
						},
					},
				},
			},
			sqlEncryptedValueRead: {
				{
					Name: "read",
					Data: &readEncryptedValue{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "ns",
						Name:        "n1",
						Version:     1,
					},
				},
			},
			sqlEncryptedValueReadMany: {
				{
					Name: "read_many",
					Data: &readManyEncryptedValues{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "ns",
						Versions:    map[string]int64{"n1": 2, "n2": 7},
					},
				},
			},
			sqlEncryptedValueUpdate: {
				{
					Name: "update",
					Data: &updateEncryptedValue{
						SQLTemplate:   mocks.NewTestingSQLTemplate(),
						Namespace:     "ns",
						Name:          "n1",
						Version:       1,
						EncryptedData: []byte("secret"),
						DataKeyID:     "test-data-key-id",
						Updated:       5679,
					},
				},
			},
			sqlEncryptedValueUpdateBulk: {
				{
					Name: "update_bulk_two_rows_for_same_namespace",
					Data: &updateBulkEncryptedValue{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "ns",
						Rows: []bulkUpdateRow{
							{Name: "value_1", Version: 1, EncryptedData: []byte("secret_1"), DataKeyID: "key_1", Updated: 5679},
							{Name: "value_2", Version: 2, EncryptedData: []byte("secret_2"), DataKeyID: "key_2", Updated: 5680},
						},
					},
				},
			},
			sqlEncryptedValueDelete: {
				{
					Name: "delete",
					Data: &deleteEncryptedValue{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "ns",
						Name:        "n1",
						Version:     1,
					},
				},
			},
			sqlEncryptedValueListAll: {
				{
					Name: "list_limit_10_offset_0",
					Data: &listAllEncryptedValues{
						SQLTemplate:    mocks.NewTestingSQLTemplate(),
						Limit:          10,
						Offset:         0,
						HasUntilTime:   false,
						OrderBy:        "created",
						OrderDirection: "ASC",
					},
				},
				{
					Name: "list_limit_10_offset_2",
					Data: &listAllEncryptedValues{
						SQLTemplate:    mocks.NewTestingSQLTemplate(),
						Limit:          10,
						Offset:         2,
						HasUntilTime:   false,
						OrderBy:        "created",
						OrderDirection: "ASC",
					},
				},
				{
					Name: "list_all",
					Data: &listAllEncryptedValues{
						SQLTemplate:    mocks.NewTestingSQLTemplate(),
						Limit:          0,
						Offset:         0,
						HasUntilTime:   false,
						OrderBy:        "created",
						OrderDirection: "ASC",
					},
				},
				{
					Name: "list_all_until_time",
					Data: &listAllEncryptedValues{
						SQLTemplate:    mocks.NewTestingSQLTemplate(),
						Limit:          0,
						Offset:         0,
						HasUntilTime:   true,
						UntilTime:      untilTime,
						OrderBy:        "created",
						OrderDirection: "ASC",
					},
				},
			},
			sqlEncryptedValueCountAll: {
				{
					Name: "count_all",
					Data: &countAllEncryptedValues{
						SQLTemplate:  mocks.NewTestingSQLTemplate(),
						HasUntilTime: false,
						UntilTime:    0,
					},
				},
				{
					Name: "count_all_until_time",
					Data: &countAllEncryptedValues{
						SQLTemplate:  mocks.NewTestingSQLTemplate(),
						HasUntilTime: true,
						UntilTime:    untilTime,
					},
				},
			},
		},
	})
}

func TestDataKeyQueries(t *testing.T) {
	mocks.CheckQuerySnapshots(t, mocks.TemplateTestSetup{
		RootDir: "testdata",
		Templates: map[*template.Template][]mocks.TemplateTestCase{
			sqlDataKeyCreate: {
				{
					Name: "create",
					Data: &createDataKey{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Row: &contracts.SecretDataKey{
							UID:           "abc123",
							Active:        true,
							Namespace:     "ns",
							Label:         "label",
							Provider:      "provider",
							EncryptedData: []byte("secret"),
						},
					},
				},
				{
					Name: "create-not-active",
					Data: &createDataKey{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Row: &contracts.SecretDataKey{
							UID:           "abc123",
							Active:        false,
							Namespace:     "ns",
							Label:         "label",
							Provider:      "provider",
							EncryptedData: []byte("secret"),
						},
					},
				},
			},
			sqlDataKeyRead: {
				{
					Name: "read",
					Data: &readDataKey{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "ns",
						UID:         "abc123",
					},
				},
			},
			sqlDataKeyReadCurrent: {
				{
					Name: "read_current",
					Data: &readCurrentDataKey{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "ns",
						Label:       "label",
					},
				},
			},
			sqlDataKeyList: {
				{
					Name: "list",
					Data: &listDataKeys{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "ns",
					},
				},
			},
			sqlDataKeyDisable: {
				{
					Name: "disable",
					Data: &disableDataKeys{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "ns",
						Updated:     time.Unix(1735689600, 0).UTC(),
					},
				},
			},
			sqlDataKeyDelete: {
				{
					Name: "delete",
					Data: &deleteDataKey{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "ns",
						UID:         "abc123",
					},
				},
				{
					Name: "delete-no-uid",
					Data: &deleteDataKey{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Namespace:   "ns",
						UID:         "",
					},
				},
			},
			sqlDataKeyDisableAll: {
				{
					Name: "disable",
					Data: &disableAllDataKeys{
						SQLTemplate: mocks.NewTestingSQLTemplate(),
						Updated:     time.Unix(1735689600, 0).UTC(),
					},
				},
			},
		},
	})
}

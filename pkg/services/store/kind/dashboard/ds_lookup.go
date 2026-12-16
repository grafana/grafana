package dashboard

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/grafana/grafana/pkg/infra/db"
)

type DataSourceRef struct {
	UID  string `json:"uid,omitempty"`
	Type string `json:"type,omitempty"`
}

type DatasourceLookup interface {
	// ByRef resolves a UID, name, or type. An empty reference uses the default datasource.
	ByRef(ref *DataSourceRef) *DataSourceRef
	ByType(dsType string) []DataSourceRef
}

type DatasourceQueryResult struct {
	UID       string `xorm:"uid"`
	Type      string `xorm:"type"`
	Name      string `xorm:"name"`
	IsDefault bool   `xorm:"is_default"`
}

type directLookup struct{}

func (d *directLookup) ByRef(ref *DataSourceRef) *DataSourceRef {
	if ref == nil {
		return &DataSourceRef{} // indicates the default
	}
	return ref
}

func (d *directLookup) ByType(dsType string) []DataSourceRef {
	return []DataSourceRef{
		{Type: dsType, UID: "*"},
	}
}

func CreateDatasourceLookup(rows []*DatasourceQueryResult) DatasourceLookup {
	byUID := make(map[string]*DataSourceRef, 50)
	byName := make(map[string]*DataSourceRef, 50)
	byType := make(map[string][]DataSourceRef, 50)
	var defaultDS *DataSourceRef

	// A type-only query uses the first match by name if the default is a different type.
	ordered := slices.SortedStableFunc(slices.Values(rows), func(a, b *DatasourceQueryResult) int {
		return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	for _, row := range ordered {
		ref := &DataSourceRef{
			UID:  row.UID,
			Type: row.Type,
		}
		byUID[row.UID] = ref
		byName[row.Name] = ref
		if row.IsDefault {
			defaultDS = ref
		}

		if _, ok := byType[row.Type]; !ok {
			byType[row.Type] = make([]DataSourceRef, 0)
		}
		byType[row.Type] = append(byType[row.Type], *ref)
	}

	grafanaDs := &DataSourceRef{
		UID:  specialDSGrafana,
		Type: "datasource",
	}
	if defaultDS == nil {
		// fallback replicated from /pkg/api/frontendsettings.go
		// https://github.com/grafana/grafana/blob/7ef21662f9ad74b80d832b9f2aa9db2fb4192741/pkg/api/frontendsettings.go#L51-L56
		defaultDS = grafanaDs
	}

	if _, ok := byUID[grafanaDs.UID]; !ok {
		byUID[grafanaDs.UID] = grafanaDs
	}

	if _, ok := byName[specialDSGrafanaAlias]; !ok {
		byName[specialDSGrafanaAlias] = grafanaDs
	}

	return &DsLookup{
		byName:    byName,
		byUID:     byUID,
		byType:    byType,
		defaultDS: defaultDS,
	}
}

type DsLookup struct {
	byName    map[string]*DataSourceRef
	byUID     map[string]*DataSourceRef
	byType    map[string][]DataSourceRef
	defaultDS *DataSourceRef
}

func (d *DsLookup) ByRef(ref *DataSourceRef) *DataSourceRef {
	if ref == nil || (ref.UID == "default" && ref.Type == "") {
		return d.defaultDS
	}
	if ref.UID == "" {
		if ref.Type == "" || d.defaultDS.Type == ref.Type {
			return d.defaultDS
		}
		if matches := d.ByType(ref.Type); len(matches) > 0 {
			return &matches[0]
		}
		return ref
	}
	if ds, ok := d.byUID[ref.UID]; ok {
		return ds
	}
	if ds, ok := d.byName[ref.UID]; ok {
		return ds
	}

	// With nothing was found (or configured), use the original reference
	return ref
}

func (d *DsLookup) ByType(dsType string) []DataSourceRef {
	ds, ok := d.byType[dsType]
	if !ok {
		return make([]DataSourceRef, 0)
	}

	return ds
}

func LoadDatasourceLookup(ctx context.Context, orgID int64, sql db.DB) (DatasourceLookup, error) {
	rows := make([]*DatasourceQueryResult, 0)

	if err := sql.WithDbSession(ctx, func(sess *db.Session) error {
		// Standalone search servers may run without the legacy data_source table.
		exists, err := sess.IsTableExist("data_source")
		if err != nil || !exists {
			return err
		}

		sess.Table("data_source").
			Where("org_id = ?", orgID).
			Cols("uid", "name", "type", "is_default")

		return sess.Find(&rows)
	}); err != nil {
		return nil, err
	}

	return CreateDatasourceLookup(rows), nil
}

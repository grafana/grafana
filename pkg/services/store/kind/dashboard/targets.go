package dashboard

import "encoding/json/jsontext"

type targetInfo struct {
	lookup DatasourceLookup
	uids   map[string]*DataSourceRef
}

func newTargetInfo(lookup DatasourceLookup) targetInfo {
	return targetInfo{
		lookup: lookup,
		uids:   make(map[string]*DataSourceRef),
	}
}

func (s *targetInfo) GetDatasourceInfo() []DataSourceRef {
	keys := make([]DataSourceRef, len(s.uids))
	i := 0
	for _, v := range s.uids {
		keys[i] = *v
		i++
	}
	return keys
}

// the node will either be string (name|uid) OR ref
func (s *targetInfo) addDatasource(iter *dashboardJSONReader, lc map[string]any) {
	if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindString, jsontext.KindNull, jsontext.KindBeginObject) {
		return
	}

	switch iter.kind() {
	case jsontext.KindString:
		s.addRef(&DataSourceRef{UID: iter.string()})

	case jsontext.KindNull:
		s.addRef(nil)
		iter.skip()

	case jsontext.KindBeginObject:
		ref := &DataSourceRef{}
		iter.unmarshal(ref)
		s.addRef(ref)

	default:
		iter.skip()
	}
}

func (s *targetInfo) addRef(ref *DataSourceRef) {
	if ref == nil || (!isVariableRef(ref.UID) && !isSpecialDatasource(ref.UID)) {
		ref = s.lookup.ByRef(ref)
	}
	if ref != nil && ref.UID != "" {
		s.uids[ref.UID] = ref
	}
}

func (s *targetInfo) addTarget(iter *dashboardJSONReader, lc map[string]any) {
	if !checkAndSkipUnexpectedElement(iter, lc, jsontext.KindBeginObject) {
		return
	}

	for f := range iter.object() {
		switch f {
		case "datasource":
			s.addDatasource(iter, lc)

		case "refId":
			iter.skip()

		default:
			iter.skip()
		}
	}
}

func (s *targetInfo) addPanel(panel PanelSummaryInfo) {
	for idx, v := range panel.Datasource {
		if v.UID != "" {
			s.uids[v.UID] = &panel.Datasource[idx]
		}
	}
}

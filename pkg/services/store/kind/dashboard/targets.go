package dashboard

import "encoding/json/jsontext"

type targetInfo struct {
	lookup DatasourceLookup
	refs   map[DataSourceRef]DataSourceRef
}

func newTargetInfo(lookup DatasourceLookup) targetInfo {
	return targetInfo{
		lookup: lookup,
		refs:   make(map[DataSourceRef]DataSourceRef),
	}
}

func (s *targetInfo) GetDatasourceInfo() []DataSourceRef {
	refs := make([]DataSourceRef, 0, len(s.refs))
	for _, ref := range s.refs {
		refs = append(refs, ref)
	}
	return refs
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
	// Keep the v1 fallback to the org default when no UID is present.
	if ref != nil && ref.UID == "" {
		ref = nil
	}
	if ref := s.resolveRef(ref); ref != nil && ref.UID != "" {
		s.storeRef(*ref)
	}
}

func (s *targetInfo) resolveRef(ref *DataSourceRef) *DataSourceRef {
	if ref != nil && (isVariableRef(ref.UID) || isSpecialDatasource(ref.UID)) {
		return ref
	}
	return s.lookup.ByRef(ref)
}

func (s *targetInfo) storeRef(ref DataSourceRef) {
	key := ref
	if key.UID != "" {
		key.Type = ""
	}
	s.refs[key] = ref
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
	for _, ref := range panel.Datasource {
		if ref.UID != "" || ref.Type != "" {
			s.storeRef(ref)
		}
	}
}

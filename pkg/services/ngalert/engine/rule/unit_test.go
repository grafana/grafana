package rule

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEvalUnitKeyString(t *testing.T) {
	assert.Equal(t, "1/sequence/seq-uid", EvalUnitKey{OrgID: 1, Kind: UnitSequence, ID: "seq-uid"}.String())
	assert.Equal(t, "12/alertrule/rule-uid", EvalUnitKey{OrgID: 12, Kind: UnitAlertRule, ID: "rule-uid"}.String())
	assert.Equal(t, "12/recordingrule/rule-uid", EvalUnitKey{OrgID: 12, Kind: UnitRecordingRule, ID: "rule-uid"}.String())
}

func TestImportedGroupSequenceUID(t *testing.T) {
	// The value must match the UID the conversion API and the imported-group backfill give the real
	// sequence, or a group changes evaluation unit when it is converted. It is the UUIDv5 (OID namespace)
	// of "sequence|1|folder-uid|group".
	assert.Equal(t, "1436b55e-ea6f-5974-8705-588ceabe1bd7", ImportedGroupSequenceUID(1, "folder-uid", "group"))
	assert.NotEqual(t, ImportedGroupSequenceUID(1, "folder-uid", "group"), ImportedGroupSequenceUID(2, "folder-uid", "group"))
	assert.NotEqual(t, ImportedGroupSequenceUID(1, "folder-uid", "group"), ImportedGroupSequenceUID(1, "other-folder", "group"))
	assert.NotEqual(t, ImportedGroupSequenceUID(1, "folder-uid", "group"), ImportedGroupSequenceUID(1, "folder-uid", "other"))
}

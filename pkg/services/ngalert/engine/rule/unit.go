package rule

import (
	"crypto/sha1" // #nosec G505 UUIDv5 is defined with SHA-1; the hash is not used for security.
	"fmt"
	"strconv"
	"uuid"
)

// UnitKind is the kind of an evaluation unit. A rule unit carries the rule's kind because an alert rule and a
// recording rule may share a UID.
type UnitKind int

const (
	UnitAlertRule UnitKind = iota + 1
	UnitRecordingRule
	UnitSequence
)

func (k UnitKind) String() string {
	switch k {
	case UnitAlertRule:
		return "alertrule"
	case UnitRecordingRule:
		return "recordingrule"
	case UnitSequence:
		return "sequence"
	default:
		return "unknown"
	}
}

// ruleUnitKind is the unit kind of a rule that is not in a sequence.
func ruleUnitKind(k Kind) UnitKind {
	if k == KindRecording {
		return UnitRecordingRule
	}
	return UnitAlertRule
}

// EvalUnitKey identifies an evaluation unit: a sequence, or a rule that is not in one, within an org.
type EvalUnitKey struct {
	OrgID int64
	Kind  UnitKind
	// ID is the sequence UID for UnitSequence and the rule UID for a rule unit.
	ID string
}

// String returns "<org>/sequence/<uid>", "<org>/alertrule/<uid>" or "<org>/recordingrule/<uid>". The format is
// stable: jitter hashes it, and grafana-ruler builds its shard key from it.
func (k EvalUnitKey) String() string {
	return strconv.FormatInt(k.OrgID, 10) + "/" + k.Kind.String() + "/" + k.ID
}

// ImportedGroupSequenceUID is the UID of the sequence for an imported Prometheus group. The conversion API and
// the imported-group backfill give the real sequence this UID, so a group keeps its evaluation unit when it
// moves from the implicit sequence to a real one.
func ImportedGroupSequenceUID(orgID int64, folderUID, group string) string {
	return stableUUID(fmt.Sprintf("sequence|%d|%s|%s", orgID, folderUID, group)).String()
}

// stableUUID is the UUIDv5 of data in the OID namespace, the scheme imported rule UIDs use.
func stableUUID(data string) uuid.UUID {
	namespace := uuid.MustParse("6ba7b812-9dad-11d1-80b4-00c04fd430c8")
	hash := sha1.New() // #nosec G401 nosemgrep: go.lang.security.audit.crypto.use_of_weak_crypto.use-of-sha1
	hash.Write(namespace[:])
	hash.Write([]byte(data))
	var id uuid.UUID
	copy(id[:], hash.Sum(nil))
	id[6] = (id[6] & 0x0f) | 0x50
	id[8] = (id[8] & 0x3f) | 0x80
	return id
}

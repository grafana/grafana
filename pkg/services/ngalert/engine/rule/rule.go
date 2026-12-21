// Package rule defines the rule type the alerting engine (scheduler and state) works with.
//
// A Rule is built only by Decode, from the storage model (models.AlertRule) plus the folder titles and the
// rule sequences. It is immutable: every map and slice is copied on the way in and on the way out, so a
// Rule can be shared between goroutines without locks.
//
// A Rule separates three things that the storage model calls "group":
//   - Display().Group is the legacy user-facing group. It is for display only (metrics, history, API).
//   - Sequence() says whether the rule is evaluated in order with other rules, and where.
//   - EvalUnit() is the smallest unit of evaluation work in an org: a sequence, or a rule that is not in one.
package rule

import (
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

// Kind is the kind of rule.
type Kind int

const (
	KindAlerting Kind = iota
	KindRecording
)

func (k Kind) String() string {
	switch k {
	case KindAlerting:
		return "alerting"
	case KindRecording:
		return "recording"
	default:
		return "unknown"
	}
}

// NoDataState is what an alerting rule's state becomes when its query returns no data.
type NoDataState string

const (
	NoDataAlerting NoDataState = "Alerting"
	NoDataNoData   NoDataState = "NoData"
	NoDataOK       NoDataState = "OK"
	NoDataKeepLast NoDataState = "KeepLast"
)

// ExecErrState is what an alerting rule's state becomes when its evaluation fails.
type ExecErrState string

const (
	ExecErrAlerting ExecErrState = "Alerting"
	ExecErrError    ExecErrState = "Error"
	ExecErrOK       ExecErrState = "OK"
	ExecErrKeepLast ExecErrState = "KeepLast"
)

// AlertingSpec holds the fields that only alerting rules have.
type AlertingSpec struct {
	For           time.Duration
	KeepFiringFor time.Duration
	NoDataState   NoDataState
	ExecErrState  ExecErrState
	// MissingSeriesEvalsToResolve is nil when the rule uses the default.
	MissingSeriesEvalsToResolve *int64
}

func (s AlertingSpec) clone() AlertingSpec {
	if s.MissingSeriesEvalsToResolve != nil {
		v := *s.MissingSeriesEvalsToResolve
		s.MissingSeriesEvalsToResolve = &v
	}
	return s
}

// RecordingSpec holds the fields that only recording rules have.
type RecordingSpec struct {
	Metric              string
	From                string
	TargetDatasourceUID string
}

// Display holds fields the engine only shows (metrics labels, state history, logs). They never decide how or
// when a rule is evaluated.
type Display struct {
	// Group is the legacy rule group name, as stored.
	//
	// Deprecated: groups become display only. Use Sequence for ordering and EvalUnit for the unit of work.
	Group      string
	GroupIndex int
	// DashboardUID and PanelID are nil when the rule is not linked to a panel.
	DashboardUID *string
	PanelID      *int64
	// ImportedPrometheus is true for rules converted from a Prometheus rule file.
	ImportedPrometheus bool
}

func (d Display) clone() Display {
	if d.DashboardUID != nil {
		v := *d.DashboardUID
		d.DashboardUID = &v
	}
	if d.PanelID != nil {
		v := *d.PanelID
		d.PanelID = &v
	}
	return d
}

// EditorFlags records which simplified editor sections the rule was saved with. The engine only counts them.
type EditorFlags struct {
	SimplifiedQueryAndExpressions bool
	SimplifiedNotifications       bool
}

// SequenceSource says where a rule's sequence membership came from.
type SequenceSource int

const (
	// SequenceFromStore is membership read from the rule sequence store.
	SequenceFromStore SequenceSource = iota + 1
	// SequenceFromGroupName is membership carried in a sequence group name (sequence_for_uid_…), which is
	// how rules arrive from the remote ruler API.
	SequenceFromGroupName
	// SequenceFromImportedGroup is the implicit sequence of an imported Prometheus group that has no real
	// sequence yet.
	SequenceFromImportedGroup
)

func (s SequenceSource) String() string {
	switch s {
	case SequenceFromStore:
		return "store"
	case SequenceFromGroupName:
		return "group name"
	case SequenceFromImportedGroup:
		return "imported group"
	default:
		return "unknown"
	}
}

// SequenceRef places a rule in a sequence.
type SequenceRef struct {
	// ID is the sequence UID.
	ID string
	// Index is the rule's 1-based position in the sequence. Two members of one sequence can share an index
	// only when they arrive by group name; the legacy ID breaks the tie.
	Index int
	// Interval is the sequence's effective interval. It equals the rule's Interval.
	Interval time.Duration
	Source   SequenceSource
}

// Rule is the engine's view of an alert or recording rule. Build it with Decode.
type Rule struct {
	key         models.AlertRuleKey
	version     int64
	title       string
	folderUID   string
	folderTitle string
	legacyID    int64
	kind        Kind
	paused      bool
	interval    time.Duration
	sequence    *SequenceRef

	condition string
	queries   []models.AlertQuery

	labels        map[string]string
	annotations   map[string]string
	routingLabels map[string]string
	// notificationFingerprint is nil when the rule has no notification settings.
	notificationFingerprint *uint64

	alerting  *AlertingSpec
	recording *RecordingSpec

	display Display
	editor  EditorFlags
}

// Key is the rule's storage key. It has no kind: an alert rule and a recording rule may share it, so use RuleKey,
// Kind or EvalUnit to tell them apart.
func (r *Rule) Key() models.AlertRuleKey { return r.key }

// RuleKey is the rule's key with its kind, as rule state keys rules.
func (r *Rule) RuleKey() models.RuleKey {
	t := models.RuleTypeAlerting
	if r.kind == KindRecording {
		t = models.RuleTypeRecording
	}
	return models.RuleKey{OrgID: r.key.OrgID, Type: t, UID: r.key.UID}
}

func (r *Rule) OrgID() int64        { return r.key.OrgID }
func (r *Rule) UID() string         { return r.key.UID }
func (r *Rule) Version() int64      { return r.version }
func (r *Rule) Title() string       { return r.title }
func (r *Rule) FolderUID() string   { return r.folderUID }
func (r *Rule) FolderTitle() string { return r.folderTitle }

// LegacyID is the SQL row ID. It only breaks ordering ties and labels state history.
func (r *Rule) LegacyID() int64 { return r.legacyID }
func (r *Rule) Kind() Kind      { return r.kind }
func (r *Rule) Paused() bool    { return r.paused }

// Interval is the effective evaluation interval: the sequence's interval for members of a stored sequence,
// otherwise the rule's own, raised to the minimum rule interval.
func (r *Rule) Interval() time.Duration { return r.interval }

// Sequence returns the rule's sequence membership, or nil when the rule is evaluated on its own.
func (r *Rule) Sequence() *SequenceRef {
	if r.sequence == nil {
		return nil
	}
	s := *r.sequence
	return &s
}

// Condition is the RefID of the query or expression whose result is the alert condition, as stored. Recording
// rules evaluate RecordingSpec.From instead; see GetEvalCondition.
func (r *Rule) Condition() string { return r.condition }

// Queries returns a copy of the rule's queries and expressions.
func (r *Rule) Queries() []models.AlertQuery { return cloneQueries(r.queries) }

// Labels returns a copy of the rule's labels.
func (r *Rule) Labels() map[string]string { return maps.Clone(r.labels) }

// Annotations returns a copy of the rule's annotations.
func (r *Rule) Annotations() map[string]string { return maps.Clone(r.annotations) }

// RoutingLabels returns a copy of the labels that route the rule's alerts (from its notification settings).
// It is nil when the rule has no notification settings.
func (r *Rule) RoutingLabels() map[string]string { return maps.Clone(r.routingLabels) }

// NotificationSettingsFingerprint returns the fingerprint of the rule's notification settings, and false when
// the rule has none. Unlike RoutingLabels it is always computed with the new simplified routing hash, which
// tells mute from active time intervals whatever the feature toggle says.
func (r *Rule) NotificationSettingsFingerprint() (uint64, bool) {
	if r.notificationFingerprint == nil {
		return 0, false
	}
	return *r.notificationFingerprint, true
}

// Alerting returns the alerting fields, or nil for a recording rule.
func (r *Rule) Alerting() *AlertingSpec {
	if r.alerting == nil {
		return nil
	}
	s := r.alerting.clone()
	return &s
}

// Recording returns the recording fields, or nil for an alerting rule.
func (r *Rule) Recording() *RecordingSpec {
	if r.recording == nil {
		return nil
	}
	s := *r.recording
	return &s
}

func (r *Rule) Display() Display    { return r.display.clone() }
func (r *Rule) Editor() EditorFlags { return r.editor }

// EvalUnit returns the rule's evaluation unit: its sequence, or the rule itself when it is not in one.
func (r *Rule) EvalUnit() EvalUnitKey {
	if r.sequence != nil {
		return EvalUnitKey{OrgID: r.key.OrgID, Kind: UnitSequence, ID: r.sequence.ID}
	}
	return EvalUnitKey{OrgID: r.key.OrgID, Kind: ruleUnitKind(r.kind), ID: r.key.UID}
}

// GetEvalCondition returns what the evaluator runs. Its ToModel matches models.AlertRule.GetEvalCondition.
func (r *Rule) GetEvalCondition() Condition {
	meta := map[string]string{
		"Name":    r.title,
		"Uid":     r.key.UID,
		"Type":    r.kind.String(),
		"Version": strconv.FormatInt(r.version, 10),
	}
	if origin := r.labels[models.PluginGrafanaOriginLabel]; origin != "" {
		uid := r.labels[models.PluginGrafanaOriginUIDLabel]
		if uid == "" && origin == models.PluginGrafanaSLOOrigin {
			uid = r.labels[models.PluginGrafanaSLOUUIDLabel]
		}
		if uid != "" {
			meta["Origin"] = origin + "|" + uid
		} else {
			meta["Origin"] = origin
		}
	}
	condition := r.condition
	if r.recording != nil {
		condition = r.recording.From
	}
	return Condition{
		RefID:    condition,
		Queries:  cloneQueries(r.queries),
		Metadata: meta,
	}
}

func cloneQueries(in []models.AlertQuery) []models.AlertQuery {
	if in == nil {
		return nil
	}
	out := make([]models.AlertQuery, len(in))
	for i, q := range in {
		// Built field by field so the copy does not share the unexported parsed-model cache, which
		// AlertQuery methods write to in place.
		out[i] = models.AlertQuery{
			RefID:             q.RefID,
			QueryType:         q.QueryType,
			RelativeTimeRange: q.RelativeTimeRange,
			DatasourceUID:     q.DatasourceUID,
			Model:             slices.Clone(q.Model),
			DatasourceType:    q.DatasourceType,
			IsMTQuery:         q.IsMTQuery,
		}
	}
	return out
}

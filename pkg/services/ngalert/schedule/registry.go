package schedule

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"sort"
	"sync"
	"time"
	"unsafe"

	"github.com/grafana/grafana/pkg/services/featuremgmt"
	"github.com/grafana/grafana/pkg/services/ngalert/engine/rule"
	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

var (
	errRuleDeleted   = errors.New("rule deleted")
	errRuleRestarted = errors.New("rule restarted")
)

type ruleFactory interface {
	new(context.Context, ruleWithFolder) Rule
}

type ruleRegistry struct {
	mu    sync.Mutex
	rules map[models.AlertRuleKey]Rule
}

func newRuleRegistry() ruleRegistry {
	return ruleRegistry{rules: make(map[models.AlertRuleKey]Rule)}
}

// getOrCreate gets a rule routine from registry for the provided rule. If it does not exist, it creates a new one.
// Returns a pointer to the rule routine and a flag that indicates whether it is a new struct or not.
func (r *ruleRegistry) getOrCreate(context context.Context, rf ruleWithFolder, factory ruleFactory) (Rule, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := rf.rule.GetKey()
	rule, ok := r.rules[key]
	if !ok {
		rule = factory.new(context, rf)
		r.rules[key] = rule
	}
	return rule, !ok
}

func (r *ruleRegistry) exists(key models.AlertRuleKey) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	_, ok := r.rules[key]
	return ok
}

// get fetches a rule from the registry by key. It returns (rule, ok) where ok is false if the rule did not exist.
func (r *ruleRegistry) get(key models.AlertRuleKey) (Rule, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ru, ok := r.rules[key]
	return ru, ok
}

// del removes pair that has specific key from the registry.
// Returns 2-tuple where the first element is value of the removed pair
// and the second element indicates whether element with the specified key existed.
func (r *ruleRegistry) del(key models.AlertRuleKey) (Rule, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rule, ok := r.rules[key]
	if ok {
		delete(r.rules, key)
	}
	return rule, ok
}

func (r *ruleRegistry) keyMap() map[models.AlertRuleKey]struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	definitionsIDs := make(map[models.AlertRuleKey]struct{}, len(r.rules))
	for k := range r.rules {
		definitionsIDs[k] = struct{}{}
	}
	return definitionsIDs
}

type Evaluation struct {
	scheduledAt time.Time
	rule        *models.AlertRule
	// engine is the decoded rule. The evaluator runs its condition, and its sequence membership decides
	// which evaluations run in order.
	engine      *rule.Rule
	folderTitle string
	afterEval   func()
}

func (e *Evaluation) Fingerprint() fingerprint {
	return ruleWithFolder{e.rule, e.folderTitle}.Fingerprint()
}

// scheduledRule is a rule as the scheduler runs it.
type scheduledRule struct {
	engine *rule.Rule
	// compat is a copy of the fetched rule with the interval, and for members of a stored sequence the
	// sequence group name and index, that the engine rule decided. The rule routines, state, history and
	// metrics still read these fields from a models.AlertRule.
	compat *models.AlertRule
}

type alertRulesRegistry struct {
	ruleSequenceFingerprints map[string]uint64
	rules                    map[models.AlertRuleKey]scheduledRule
	folderTitles             map[models.FolderKey]string
	// minRuleInterval is the floor applied to every rule's interval in set.
	minRuleInterval time.Duration
	features        featuremgmt.FeatureToggles
	mu              sync.RWMutex
}

// scheduled returns all rules in the registry with their engine rules.
func (r *alertRulesRegistry) scheduled() ([]scheduledRule, map[models.FolderKey]string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]scheduledRule, 0, len(r.rules))
	for _, s := range r.rules {
		result = append(result, s)
	}
	return result, r.folderTitles
}

// all returns the compat copies of all rules in the registry.
func (r *alertRulesRegistry) all() ([]*models.AlertRule, map[models.FolderKey]string) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	result := make([]*models.AlertRule, 0, len(r.rules))
	for _, s := range r.rules {
		result = append(result, s.compat)
	}
	return result, r.folderTitles
}

func (r *alertRulesRegistry) get(k models.AlertRuleKey) *models.AlertRule {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.rules[k].compat
}

// set replaces all rules in the registry. It decodes them into engine rules, which work out sequence
// membership and the effective interval, and keeps a compat copy of each. It never changes the given rules.
// Returns the difference between the previous and the new version of the registry.
func (r *alertRulesRegistry) set(rules []*models.AlertRule, folders map[models.FolderKey]string, ruleSequences []models.SchedulableRuleSequence) diff {
	r.mu.Lock()
	defer r.mu.Unlock()
	engines := rule.Decode(rules, folders, ruleSequences, r.decodeOptions())
	rulesMap := make(map[models.AlertRuleKey]scheduledRule, len(rules))
	for i, src := range rules {
		rulesMap[src.GetKey()] = scheduledRule{engine: engines[i], compat: compatRule(src, engines[i])}
	}
	d := r.getDiff(rulesMap)
	r.rules = rulesMap
	// return the map as is without copying because it is not mutated
	r.folderTitles = folders
	fingerprints := make(map[string]uint64, len(ruleSequences))
	for _, seq := range ruleSequences {
		fingerprints[seq.UID] = ruleSequenceFingerprint(seq)
	}
	r.ruleSequenceFingerprints = fingerprints
	return d
}

func (r *alertRulesRegistry) decodeOptions() rule.DecodeOptions {
	return rule.DecodeOptions{Features: r.features, MinInterval: r.minRuleInterval}
}

// compatRule copies src with the interval the engine rule decided and, for members of a stored sequence,
// the sequence group name and index. These are the values the scheduler wrote into the fetched rules before
// it had engine rules.
func compatRule(src *models.AlertRule, r *rule.Rule) *models.AlertRule {
	c := *src
	c.IntervalSeconds = int64(r.Interval() / time.Second)
	if group, index, ok := storedSequenceGroup(r); ok {
		c.RuleGroup = group
		c.RuleGroupIndex = index
	}
	return &c
}

// storedSequenceGroup returns the sequence group name and index of a member of a stored sequence, which the
// compat copy and the group metrics show in place of the stored group. ok is false for any other rule.
func storedSequenceGroup(r *rule.Rule) (group string, index int, ok bool) {
	s := r.Sequence()
	if s == nil || s.Source != rule.SequenceFromStore {
		return "", 0, false
	}
	g, err := models.NewRuleSequenceGroup(s.ID)
	if err != nil {
		return "", 0, false
	}
	return g.String(), s.Index, true
}

// displayGroup is the group a rule is shown under: the sequence group name for members of a stored sequence,
// otherwise the stored group.
func displayGroup(r *rule.Rule) string {
	if group, _, ok := storedSequenceGroup(r); ok {
		return group
	}
	//nolint:staticcheck // the metrics still label rules with the legacy group
	return r.Display().Group
}

// del removes pair that has specific key from alertRulesRegistry.
// Returns 2-tuple where the first element is value of the removed pair
// and the second element indicates whether element with the specified key existed.
func (r *alertRulesRegistry) del(k models.AlertRuleKey) (*models.AlertRule, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.rules[k]
	if ok {
		delete(r.rules, k)
	}
	return s.compat, ok
}

func (r *alertRulesRegistry) isEmpty() bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.rules) == 0
}

func (r *alertRulesRegistry) ruleSequencesNeedUpdate(ruleSequences []models.SchedulableRuleSequence) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.ruleSequenceFingerprints) != len(ruleSequences) {
		return true
	}
	for _, seq := range ruleSequences {
		if fp, ok := r.ruleSequenceFingerprints[seq.UID]; !ok || fp != ruleSequenceFingerprint(seq) {
			return true
		}
	}
	return false
}

func (r *alertRulesRegistry) rulesNeedUpdate(keys []models.AlertRuleKeyWithVersion) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.rules) != len(keys) {
		return true
	}
	for _, key := range keys {
		s, ok := r.rules[key.AlertRuleKey]
		if !ok || s.compat.Version != key.Version {
			return true
		}
	}
	return false
}

type diff struct {
	updated map[models.AlertRuleKey]struct{}
}

func (d diff) IsEmpty() bool {
	return len(d.updated) == 0
}

// getDiff calculates difference between the list of rules fetched previously and provided keys. Returns diff where
// updated - a list of keys that exist in the registry but with different version,
func (r *alertRulesRegistry) getDiff(rules map[models.AlertRuleKey]scheduledRule) diff {
	result := diff{
		updated: map[models.AlertRuleKey]struct{}{},
	}
	for key, newRule := range rules {
		oldRule, ok := r.rules[key]
		if !ok || newRule.compat.Version == oldRule.compat.Version {
			// a new rule or not updated
			continue
		}
		result.updated[key] = struct{}{}
	}
	return result
}

type fingerprint uint64

func (f fingerprint) String() string {
	return fmt.Sprintf("%016x", uint64(f))
}

// fingerprintSeparator used during calculation of fingerprint to separate different fields. Contains a byte sequence that cannot happen in UTF-8 strings.
var fingerprintSeparator = []byte{255}

type ruleWithFolder struct {
	rule        *models.AlertRule
	folderTitle string
}

// Fingerprint calculates a fingerprint of the fields that determine the rule state (such as the state cache ID).
// Changing any other field keeps the fingerprint, so the state of the rule is not reset. Alerting and recording
// rules hash different fields.
func (r ruleWithFolder) Fingerprint() fingerprint {
	rule := r.rule

	sum := fnv.New64()

	writeBytes := func(b []byte) {
		_, _ = sum.Write(b)
		_, _ = sum.Write(fingerprintSeparator)
	}
	writeString := func(s string) {
		if len(s) == 0 {
			writeBytes(nil)
			return
		}
		// #nosec G103
		// avoid allocation when converting string to byte slice
		writeBytes(unsafe.Slice(unsafe.StringData(s), len(s)))
	}
	// this temp slice is used to convert ints to bytes.
	tmp := make([]byte, 8)
	writeInt := func(u int64) {
		binary.LittleEndian.PutUint64(tmp, uint64(u))
		writeBytes(tmp)
	}
	writeBool := func(b bool) {
		if b {
			writeInt(1)
		} else {
			writeInt(0)
		}
	}

	// allocate a slice that will be used for sorting keys, so we allocate it only once
	var keys []string
	maxLen := int(math.Max(math.Max(float64(len(rule.Annotations)), float64(len(rule.Labels))), float64(len(rule.Data))))
	if maxLen > 0 {
		keys = make([]string, maxLen)
	}

	writeLabels := func(lbls map[string]string) {
		// maps do not guarantee predictable sequence of keys.
		// Therefore, to make hash stable, we need to sort keys
		if len(lbls) == 0 {
			return
		}
		idx := 0
		for labelName := range lbls {
			keys[idx] = labelName
			idx++
		}
		sub := keys[:idx]
		sort.Strings(sub)
		for _, name := range sub {
			writeString(name)
			writeString(lbls[name])
		}
	}
	// writeQuery hashes the queries. thresholdCondition is the RefID of a condition whose threshold model is
	// not hashed (see below), or empty to hash every model.
	writeQuery := func(thresholdCondition string) {
		// The order of queries is not important as they represent an expression tree.
		// Therefore, the order of elements should not change the hash. Sort by RefID because it is the unique key.
		var thresholdRef string
		isThreshold := false
		for i, q := range rule.Data {
			keys[i] = q.RefID
			if thresholdCondition != "" && q.RefID == thresholdCondition {
				cq := q
				thresholdRef, isThreshold, _ = cq.ThresholdReferenceVar()
			}
		}
		sub := keys[:len(rule.Data)]
		sort.Strings(sub)
		for _, id := range sub {
			for _, q := range rule.Data {
				if q.RefID == id {
					writeString(q.RefID)
					writeString(q.DatasourceUID)
					writeString(q.QueryType)
					writeInt(int64(q.RelativeTimeRange.From))
					writeInt(int64(q.RelativeTimeRange.To))
					// The rule's condition decides its state, and a threshold expression passes its input's labels
					// through unchanged. So nothing about a threshold condition's own model can change the state
					// cache ID, except which upstream query it reads from (its "expression" field), which is hashed
					// instead of the model in that case.
					if isThreshold && q.RefID == thresholdCondition {
						writeString(thresholdRef)
					} else {
						writeBytes(q.Model)
					}
					break
				}
			}
		}
	}

	writeString(rule.UID)
	writeString(rule.Title)
	writeString(rule.NamespaceUID)
	writeString(r.folderTitle)
	writeLabels(rule.Labels)

	if rule.Record != nil {
		// A recording rule has no alert state: what it writes is decided by its output and target. It has no
		// condition, no-data or error mapping, panel link or notification settings. Its output is the value of
		// the From node, so every query model counts, a threshold's included.
		writeString(rule.Record.Metric)
		writeString(rule.Record.From)
		writeString(rule.Record.TargetDatasourceUID)
		writeQuery("")
		writeBool(rule.IsPaused)
		return fingerprint(sum.Sum64())
	}

	// fields that determine the alert rule state
	writeString(rule.Condition)
	// they decide which cache IDs states get: the Error result adds labels and NoData/Error mapping changes how states are created
	writeString(string(rule.NoDataState))
	writeString(string(rule.ExecErrState))
	writeQuery(rule.Condition)
	// They mirror the __dashboardUid__/__panelId__ rule annotations, which end up in state annotations
	// and are reused from the cached state where rule annotations are not re-expanded (NoData/Error
	// mapping, missing series, patch). A link change must reset the state to avoid stale links.
	if rule.DashboardUID != nil {
		writeString(*rule.DashboardUID)
	}
	if rule.PanelID != nil {
		writeInt(*rule.PanelID)
	}

	writeBool(rule.IsPaused)

	if rule.NotificationSettings != nil {
		binary.LittleEndian.PutUint64(tmp, uint64(rule.NotificationSettings.Fingerprint(nil)))
		writeBytes(tmp)
	}

	return fingerprint(sum.Sum64())
}

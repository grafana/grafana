package rule

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

func groupRule(uid, group string, index int, interval int64) *models.AlertRule {
	r := testAlertRule()
	r.UID = uid
	r.ID = int64(index)
	r.RuleGroup = group
	r.RuleGroupIndex = index
	r.IntervalSeconds = interval
	return r
}

func imported(r *models.AlertRule) *models.AlertRule {
	r.Metadata.PrometheusStyleRule = &models.PrometheusStyleRule{OriginalRuleDefinition: "alert: test"}
	return r
}

func sequenceGroupName(t *testing.T, uid string) string {
	t.Helper()
	g, err := models.NewRuleSequenceGroup(uid)
	require.NoError(t, err)
	return g.String()
}

// plan renders each rule as "uid unit index @interval source", so a table can pin the decoded membership.
func plan(rules []*Rule) []string {
	out := make([]string, 0, len(rules))
	for _, r := range rules {
		s := r.Sequence()
		if s == nil {
			out = append(out, fmt.Sprintf("%s %s @%s", r.UID(), r.EvalUnit(), r.Interval()))
			continue
		}
		if s.Interval != r.Interval() {
			panic("sequence interval differs from rule interval")
		}
		out = append(out, fmt.Sprintf("%s %s #%d @%s %s", r.UID(), r.EvalUnit(), s.Index, s.Interval, s.Source))
	}
	return out
}

func TestDecodeSequenceMembership(t *testing.T) {
	seqGroup := sequenceGroupName(t, "remote-seq")
	promSeq := ImportedGroupSequenceUID(1, "test-folder", "prom-group")

	cases := []struct {
		name  string
		rules func() []*models.AlertRule
		seqs  []models.SchedulableRuleSequence
		opts  DecodeOptions
		want  []string
	}{
		{
			name: "rule sequence store membership: recording rules first, then alert rules, at the sequence interval",
			rules: func() []*models.AlertRule {
				return []*models.AlertRule{
					groupRule("a2", "legacy-group", 1, 60),
					groupRule("a1", "legacy-group", 2, 60),
					groupRule("r1", "legacy-group", 3, 60),
					groupRule("other", "legacy-group", 4, 60),
				}
			},
			seqs: []models.SchedulableRuleSequence{{
				UID: "store-seq", IntervalSeconds: 120,
				RecordingRuleRefs: []string{"r1"}, AlertRuleRefs: []string{"a1", "a2"},
			}},
			want: []string{
				"a2 1/sequence/store-seq #3 @2m0s store",
				"a1 1/sequence/store-seq #2 @2m0s store",
				"r1 1/sequence/store-seq #1 @2m0s store",
				"other 1/rule/other @1m0s",
			},
		},
		{
			name: "sequence group names sent by the remote ruler api",
			rules: func() []*models.AlertRule {
				return []*models.AlertRule{
					groupRule("c3", seqGroup, 3, 120),
					groupRule("c1", seqGroup, 1, 120),
				}
			},
			want: []string{
				"c3 1/sequence/remote-seq #3 @2m0s group name",
				"c1 1/sequence/remote-seq #1 @2m0s group name",
			},
		},
		{
			name: "imported prometheus group: implicit sequence ordered by group index then ID",
			rules: func() []*models.AlertRule {
				return []*models.AlertRule{
					imported(groupRule("p2", "prom-group", 2, 60)),
					imported(groupRule("p1", "prom-group", 1, 60)),
					imported(groupRule("p3", "prom-group", 3, 60)),
				}
			},
			want: []string{
				"p2 1/sequence/" + promSeq + " #2 @1m0s imported group",
				"p1 1/sequence/" + promSeq + " #1 @1m0s imported group",
				"p3 1/sequence/" + promSeq + " #3 @1m0s imported group",
			},
		},
		{
			name: "one imported rule makes the whole group a sequence",
			rules: func() []*models.AlertRule {
				return []*models.AlertRule{
					groupRule("m1", "prom-group", 1, 60),
					imported(groupRule("m2", "prom-group", 2, 60)),
				}
			},
			want: []string{
				"m1 1/sequence/" + promSeq + " #1 @1m0s imported group",
				"m2 1/sequence/" + promSeq + " #2 @1m0s imported group",
			},
		},
		{
			name: "plain group and lone rule are their own units",
			rules: func() []*models.AlertRule {
				return []*models.AlertRule{
					groupRule("g1", "plain-group", 1, 60),
					groupRule("g2", "plain-group", 2, 60),
					groupRule("lone", "lone-group", 1, 60),
				}
			},
			want: []string{
				"g1 1/rule/g1 @1m0s",
				"g2 1/rule/g2 @1m0s",
				"lone 1/rule/lone @1m0s",
			},
		},
		{
			name: "half converted imported group with another sequence UID: two units",
			rules: func() []*models.AlertRule {
				return []*models.AlertRule{
					imported(groupRule("h1", "prom-group", 1, 60)),
					imported(groupRule("h2", "prom-group", 2, 60)),
					imported(groupRule("h3", "prom-group", 3, 60)),
				}
			},
			seqs: []models.SchedulableRuleSequence{{UID: "store-seq", IntervalSeconds: 120, AlertRuleRefs: []string{"h2", "h1"}}},
			want: []string{
				"h1 1/sequence/store-seq #2 @2m0s store",
				"h2 1/sequence/store-seq #1 @2m0s store",
				"h3 1/sequence/" + promSeq + " #1 @1m0s imported group",
			},
		},
		{
			name: "half converted imported group with the conversion UID: one unit, real members first",
			rules: func() []*models.AlertRule {
				return []*models.AlertRule{
					imported(groupRule("h1", "prom-group", 1, 60)),
					imported(groupRule("h2", "prom-group", 2, 60)),
					imported(groupRule("h3", "prom-group", 3, 60)),
					imported(groupRule("h4", "prom-group", 4, 60)),
				}
			},
			seqs: []models.SchedulableRuleSequence{{UID: promSeq, IntervalSeconds: 60, AlertRuleRefs: []string{"h1", "h2"}}},
			want: []string{
				"h1 1/sequence/" + promSeq + " #1 @1m0s store",
				"h2 1/sequence/" + promSeq + " #2 @1m0s store",
				"h3 1/sequence/" + promSeq + " #3 @1m0s imported group",
				"h4 1/sequence/" + promSeq + " #4 @1m0s imported group",
			},
		},
		{
			name: "store membership wins over a sequence group name",
			rules: func() []*models.AlertRule {
				return []*models.AlertRule{groupRule("c1", seqGroup, 1, 120)}
			},
			seqs: []models.SchedulableRuleSequence{{UID: "store-seq", IntervalSeconds: 300, AlertRuleRefs: []string{"c1"}}},
			want: []string{"c1 1/sequence/store-seq #1 @5m0s store"},
		},
		{
			name: "same group name in another folder or org is another implicit sequence",
			rules: func() []*models.AlertRule {
				other := imported(groupRule("f1", "prom-group", 1, 60))
				other.NamespaceUID = "other-folder"
				org2 := imported(groupRule("o1", "prom-group", 1, 60))
				org2.OrgID = 2
				return []*models.AlertRule{imported(groupRule("p1", "prom-group", 1, 60)), other, org2}
			},
			want: []string{
				"p1 1/sequence/" + promSeq + " #1 @1m0s imported group",
				"f1 1/sequence/" + ImportedGroupSequenceUID(1, "other-folder", "prom-group") + " #1 @1m0s imported group",
				"o1 2/sequence/" + ImportedGroupSequenceUID(2, "test-folder", "prom-group") + " #1 @1m0s imported group",
			},
		},
		{
			name: "minimum interval applies after the sequence interval",
			rules: func() []*models.AlertRule {
				return []*models.AlertRule{
					groupRule("s1", "legacy-group", 1, 300),
					groupRule("fast", "legacy-group", 2, 10),
					groupRule("slow", "legacy-group", 3, 300),
				}
			},
			seqs: []models.SchedulableRuleSequence{{UID: "store-seq", IntervalSeconds: 10, AlertRuleRefs: []string{"s1"}}},
			opts: DecodeOptions{MinInterval: 30 * time.Second},
			want: []string{
				"s1 1/sequence/store-seq #1 @30s store",
				"fast 1/rule/fast @30s",
				"slow 1/rule/slow @5m0s",
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rules := c.rules()
			before := make([]models.AlertRule, len(rules))
			for i, r := range rules {
				before[i] = *r
			}
			got := Decode(rules, nil, c.seqs, c.opts)
			assert.Equal(t, c.want, plan(got))
			for i, r := range rules {
				assert.Equal(t, before[i], *r, "Decode must not change its input")
			}
		})
	}
}

func TestDecodeInvalidSequenceUIDInGroupName(t *testing.T) {
	// A name with the sequence prefix and padding but an invalid UID still names a sequence today.
	group := models.RuleSequenceGroupPrefix + "bad/uid"
	group += strings.Repeat("*", models.RuleSequenceGroupNameLength-len(group))
	require.True(t, models.IsRuleSequenceGroup(group))
	_, err := models.ParseRuleSequenceGroup(group)
	require.Error(t, err)

	r := Decode([]*models.AlertRule{groupRule("c1", group, 1, 60)}, nil, nil, DecodeOptions{})[0]
	assert.Equal(t, EvalUnitKey{OrgID: 1, Kind: UnitSequence, ID: "bad/uid"}, r.EvalUnit())
}

func TestDecodeKeepsOrderAndFolderTitles(t *testing.T) {
	a := groupRule("a", "g", 1, 60)
	b := groupRule("b", "g", 2, 60)
	b.NamespaceUID = "unknown-folder"
	got := Decode([]*models.AlertRule{b, a}, map[models.FolderKey]string{a.GetFolderKey(): "Folder A"}, nil, DecodeOptions{})
	require.Len(t, got, 2)
	assert.Equal(t, "b", got[0].UID())
	assert.Equal(t, "", got[0].FolderTitle())
	assert.Equal(t, "a", got[1].UID())
	assert.Equal(t, "Folder A", got[1].FolderTitle())
}

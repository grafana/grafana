package legacy

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana/pkg/apimachinery/utils"
	ngmodels "github.com/grafana/grafana/pkg/services/ngalert/models"
)

func TestAlertRuleSourceURLRoundTrip(t *testing.T) {
	mapper := nsMapperForTest()
	sourceURL := "https://example.com/alerts/rule.yaml"
	rule := alertingRuleForSourceURLTest()
	rule.SourceURL = &sourceURL

	k8sRule, err := AlertRuleToK8s(rule.OrgID, rule, ngmodels.ProvenanceToManagerProperties(ngmodels.ProvenanceAPI), mapper)
	require.NoError(t, err)
	require.Equal(t, sourceURL, k8sRule.Annotations[utils.AnnoKeySourcePath])

	domain, _, err := AlertRuleFromK8sForWrite(rule.OrgID, k8sRule)
	require.NoError(t, err)
	require.NotNil(t, domain.SourceURL)
	require.Equal(t, sourceURL, *domain.SourceURL)

	empty := ""
	domain.SourceURL = &empty
	cleared, err := AlertRuleToK8s(rule.OrgID, domain, ngmodels.ProvenanceToManagerProperties(ngmodels.ProvenanceAPI), mapper)
	require.NoError(t, err)
	require.NotContains(t, cleared.Annotations, utils.AnnoKeySourcePath)

	// A nil pointer is not a write, so the conversion does not emit a source annotation.
	domain.SourceURL = nil
	unchanged, err := AlertRuleToK8s(rule.OrgID, domain, ngmodels.ProvenanceToManagerProperties(ngmodels.ProvenanceAPI), mapper)
	require.NoError(t, err)
	require.NotContains(t, unchanged.Annotations, utils.AnnoKeySourcePath)
}

func TestAlertRuleSourcePathWithoutURLDoesNotWrite(t *testing.T) {
	mapper := nsMapperForTest()
	rule := alertingRuleForSourceURLTest()
	k8sRule, err := AlertRuleToK8s(rule.OrgID, rule, ngmodels.ProvenanceToManagerProperties(ngmodels.ProvenanceAPI), mapper)
	require.NoError(t, err)

	domain, _, err := AlertRuleFromK8sForWrite(rule.OrgID, k8sRule)
	require.NoError(t, err)
	require.Nil(t, domain.SourceURL)

	if k8sRule.Annotations == nil {
		k8sRule.Annotations = map[string]string{}
	}
	k8sRule.Annotations[utils.AnnoKeySourcePath] = "alerts/rule.json"
	domain, _, err = AlertRuleFromK8sForWrite(rule.OrgID, k8sRule)
	require.NoError(t, err)
	require.Nil(t, domain.SourceURL)
}

func TestAlertRuleSourceURLRejectedWhenProvenanceNone(t *testing.T) {
	mapper := nsMapperForTest()
	rule := alertingRuleForSourceURLTest()
	k8sRule, err := AlertRuleToK8s(rule.OrgID, rule, ngmodels.ProvenanceToManagerProperties(ngmodels.ProvenanceNone), mapper)
	require.NoError(t, err)
	if k8sRule.Annotations == nil {
		k8sRule.Annotations = map[string]string{}
	}
	k8sRule.Annotations[utils.AnnoKeySourcePath] = "https://example.com/alerts/rule.yaml"

	_, _, err = AlertRuleFromK8sForWrite(rule.OrgID, k8sRule)
	require.ErrorIs(t, err, ngmodels.ErrAlertRuleFailedValidation)
}

func TestRecordingRuleSourceURLRoundTrip(t *testing.T) {
	mapper := nsMapperForTest()
	sourceURL := "https://example.com/alerts/recording.yaml"
	rule := recordingRuleForSourceURLTest()
	rule.SourceURL = &sourceURL

	k8sRule, err := RecordingRuleToK8s(rule.OrgID, rule, ngmodels.ProvenanceToManagerProperties(ngmodels.ProvenanceAPI), mapper)
	require.NoError(t, err)
	require.Equal(t, sourceURL, k8sRule.Annotations[utils.AnnoKeySourcePath])

	domain, _, err := RecordingRuleFromK8sForWrite(rule.OrgID, k8sRule)
	require.NoError(t, err)
	require.NotNil(t, domain.SourceURL)
	require.Equal(t, sourceURL, *domain.SourceURL)

	empty := ""
	domain.SourceURL = &empty
	cleared, err := RecordingRuleToK8s(rule.OrgID, domain, ngmodels.ProvenanceToManagerProperties(ngmodels.ProvenanceAPI), mapper)
	require.NoError(t, err)
	require.NotContains(t, cleared.Annotations, utils.AnnoKeySourcePath)
}

func TestRecordingRuleSourcePathWithoutURLDoesNotWrite(t *testing.T) {
	mapper := nsMapperForTest()
	rule := recordingRuleForSourceURLTest()
	k8sRule, err := RecordingRuleToK8s(rule.OrgID, rule, ngmodels.ProvenanceToManagerProperties(ngmodels.ProvenanceAPI), mapper)
	require.NoError(t, err)

	domain, _, err := RecordingRuleFromK8sForWrite(rule.OrgID, k8sRule)
	require.NoError(t, err)
	require.Nil(t, domain.SourceURL)

	if k8sRule.Annotations == nil {
		k8sRule.Annotations = map[string]string{}
	}
	k8sRule.Annotations[utils.AnnoKeySourcePath] = "alerts/rule.json"
	domain, _, err = RecordingRuleFromK8sForWrite(rule.OrgID, k8sRule)
	require.NoError(t, err)
	require.Nil(t, domain.SourceURL)
}

func TestRecordingRuleSourceURLRejectedWhenProvenanceNone(t *testing.T) {
	mapper := nsMapperForTest()
	rule := recordingRuleForSourceURLTest()
	k8sRule, err := RecordingRuleToK8s(rule.OrgID, rule, ngmodels.ProvenanceToManagerProperties(ngmodels.ProvenanceNone), mapper)
	require.NoError(t, err)
	if k8sRule.Annotations == nil {
		k8sRule.Annotations = map[string]string{}
	}
	k8sRule.Annotations[utils.AnnoKeySourcePath] = "https://example.com/alerts/recording.yaml"

	_, _, err = RecordingRuleFromK8sForWrite(rule.OrgID, k8sRule)
	require.ErrorIs(t, err, ngmodels.ErrAlertRuleFailedValidation)
}

func alertingRuleForSourceURLTest() *ngmodels.AlertRule {
	gen := ngmodels.RuleGen
	rule := gen.With(gen.WithOrgID(1)).GenerateRef()
	rule.Record = nil
	if len(rule.Data) > 0 {
		rule.Condition = rule.Data[0].RefID
	}
	return rule
}

func recordingRuleForSourceURLTest() *ngmodels.AlertRule {
	gen := ngmodels.RuleGen
	rule := gen.With(gen.WithOrgID(1), gen.WithAllRecordingRules()).GenerateRef()
	rule.Record.From = rule.Data[0].RefID
	return rule
}

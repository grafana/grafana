import { addRulePageEnrichmentSection } from '../../components/rule-viewer/tabs/extensions/ruleViewerExtensionRegistry';
import { useEnrichmentAbility } from '../../hooks/useAbilities';

import { __resetEnrichmentSectionForTests, enableEnrichmentSection } from './enrichmentSectionRegistry';
import { __clearRuleViewTabsForTests, addEnrichmentSection, getRuleViewExtensionTabs } from './extensions';

jest.mock('../../hooks/useAbilities');

const mocks = {
  useEnrichmentAbility: jest.mocked(useEnrichmentAbility),
};

describe('rule-view-page navigation', () => {
  beforeEach(() => {
    __clearRuleViewTabsForTests();
    __resetEnrichmentSectionForTests();
    mocks.useEnrichmentAbility.mockReturnValue([false, true]);
  });

  it('does not include Alert enrichment tab when not registered', () => {
    const tabs = getRuleViewExtensionTabs({ activeTab: 'query', setActiveTab: () => {} }, true);
    const hasEnrichment = tabs.some((t) => t.text === 'Alert enrichment');
    expect(hasEnrichment).toBe(false);
  });

  it('adds the Alert enrichment tab once the section is enabled, without registering the builder first', () => {
    enableEnrichmentSection();
    const tabs = getRuleViewExtensionTabs({ activeTab: 'query', setActiveTab: () => {} }, true);
    expect(tabs.some((t) => t.text === 'Alert enrichment')).toBe(true);
    // A second call must not register a second builder.
    const again = getRuleViewExtensionTabs({ activeTab: 'query', setActiveTab: () => {} }, true);
    expect(again.filter((t) => t.text === 'Alert enrichment')).toHaveLength(1);
  });

  it('includes Alert enrichment tab when registered (enterprise + toggle on)', () => {
    addEnrichmentSection();
    const tabs = getRuleViewExtensionTabs({ activeTab: 'query', setActiveTab: () => {} }, true);
    const enrichment = tabs.find((t) => t.text === 'Alert enrichment');
    expect(enrichment).toBeTruthy();
    expect(enrichment!.active).toBe(false);
  });

  it('marks Alert enrichment tab active when selected', () => {
    addEnrichmentSection();
    const tabs = getRuleViewExtensionTabs({ activeTab: 'enrichment', setActiveTab: () => {} }, true);
    const enrichment = tabs.find((t) => t.text === 'Alert enrichment');
    expect(enrichment).toBeTruthy();
    expect(enrichment!.active).toBe(true);
  });

  it('excludes Alert enrichment tab when not a Grafana alert rule', () => {
    addEnrichmentSection();
    const tabs = getRuleViewExtensionTabs({ activeTab: 'query', setActiveTab: () => {} }, false);
    const enrichment = tabs.find((t) => t.text === 'Alert enrichment');
    expect(enrichment).toBeUndefined();
  });

  describe('enrichment section registration', () => {
    it('should register enrichment section with correct prop interface', () => {
      const mockEnrichmentSection = jest.fn(() => null);

      // This should not throw an error
      expect(() => {
        addRulePageEnrichmentSection(mockEnrichmentSection);
      }).not.toThrow();
    });

    it('should handle enrichment section with required props', () => {
      const mockEnrichmentSection = jest.fn((props: { ruleUid: string }) => {
        expect(props).toHaveProperty('ruleUid');
        expect(typeof props.ruleUid).toBe('string');
        return null;
      });

      addRulePageEnrichmentSection(mockEnrichmentSection);

      // The registration should succeed
      expect(mockEnrichmentSection).toBeDefined();
    });
  });
});

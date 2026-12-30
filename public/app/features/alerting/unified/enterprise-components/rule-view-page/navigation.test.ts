import { renderHook } from '@testing-library/react';
import { useState } from 'react';

import { addRulePageEnrichmentSection } from '../../components/rule-viewer/tabs/extensions/RuleViewerExtension';
import { useEnrichmentAbility } from '../../hooks/abilities/otherAbilities';
import { Granted, NotSupported } from '../../hooks/abilities/types';

import { __clearRuleViewTabsForTests, addEnrichmentSection, getRuleViewExtensionTabs } from './extensions';

jest.mock('../../hooks/abilities/otherAbilities');

const mocks = {
  useEnrichmentAbility: jest.mocked(useEnrichmentAbility),
};

describe('rule-view-page navigation', () => {
  beforeEach(() => {
    __clearRuleViewTabsForTests();
    mocks.useEnrichmentAbility.mockReturnValue(Granted);
  });

  it('does not include Alert enrichment tab when not registered', () => {
    const tabs = getRuleViewExtensionTabs({ activeTab: 'query', setActiveTab: () => {} }, true);
    const hasEnrichment = tabs.some((t) => t.text === 'Alert enrichment');
    expect(hasEnrichment).toBe(false);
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

  it('calls the same hooks when switching between Grafana and non-Grafana rules', () => {
    mocks.useEnrichmentAbility.mockImplementation(() => {
      // a stand-in for the hooks the real ability hook calls
      useState(0);
      return Granted;
    });
    addEnrichmentSection();
    const args = { activeTab: 'query', setActiveTab: () => {} };

    const { result, rerender } = renderHook(
      ({ isGrafanaAlertRule }) => getRuleViewExtensionTabs(args, isGrafanaAlertRule),
      {
        initialProps: { isGrafanaAlertRule: false },
      }
    );
    expect(result.current.some((t) => t.text === 'Alert enrichment')).toBe(false);

    rerender({ isGrafanaAlertRule: true });
    expect(result.current.some((t) => t.text === 'Alert enrichment')).toBe(true);

    rerender({ isGrafanaAlertRule: false });
    expect(result.current.some((t) => t.text === 'Alert enrichment')).toBe(false);
  });

  it('excludes Alert enrichment tab when the enrichment ability is not supported', () => {
    mocks.useEnrichmentAbility.mockReturnValue(NotSupported);
    addEnrichmentSection();
    const tabs = getRuleViewExtensionTabs({ activeTab: 'query', setActiveTab: () => {} }, true);
    expect(tabs.some((t) => t.text === 'Alert enrichment')).toBe(false);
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

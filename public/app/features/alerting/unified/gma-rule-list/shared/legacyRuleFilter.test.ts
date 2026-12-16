import { PromAlertingRuleState, PromRuleType } from 'app/types/unified-alerting-dto';

import { type RulesFilter } from '../../search/rulesSearchParser';
import { getFilter } from '../../utils/search';

import { applyLegacyParams } from './legacyRuleFilter';

describe('applyLegacyParams', () => {
  const apply = (filter: Partial<RulesFilter>, params: string) =>
    applyLegacyParams(getFilter(filter), new URLSearchParams(params));

  it('reads each legacy param into the filter', () => {
    expect(apply({}, 'dataSource=prom&alertState=firing&ruleType=recording&queryString=team="api"')).toEqual(
      getFilter({
        dataSourceNames: ['prom'],
        ruleState: PromAlertingRuleState.Firing,
        ruleType: PromRuleType.Recording,
        labels: ['team=api'],
      })
    );
  });

  it('keeps the search value when the search and a param set the same filter', () => {
    const search = {
      dataSourceNames: ['loki'],
      ruleState: PromAlertingRuleState.Pending,
      ruleType: PromRuleType.Alerting,
      labels: ['env=prod'],
    };
    expect(apply(search, 'dataSource=prom&alertState=firing&ruleType=recording&queryString=team="api"')).toEqual(
      getFilter(search)
    );
  });

  it('reads alertState=alerting, from older links, as firing', () => {
    expect(apply({}, 'alertState=alerting')).toEqual(getFilter({ ruleState: PromAlertingRuleState.Firing }));
  });

  it('ignores values the old list does not know', () => {
    expect(apply({}, 'alertState=bogus&ruleType=bogus')).toEqual(getFilter({}));
  });
});

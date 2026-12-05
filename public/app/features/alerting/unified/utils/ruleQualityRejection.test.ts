import { parseRuleQualityRejection } from './ruleQualityRejection';

const detail = {
  ruleUID: 'abc',
  folderUID: 'f1',
  group: 'g',
  title: 'High CPU',
  policy: { name: 'default' },
  missingFields: ['annotations.summary'],
};

describe('parseRuleQualityRejection', () => {
  it('parses the ruler body, also when wrapped in a fetch error', () => {
    const body = { message: '1 of 1 alert rules do not meet an alert rule quality policy', details: [detail] };
    const expected = { message: body.message, details: [detail] };
    expect(parseRuleQualityRejection({ status: 400, data: body })).toEqual(expected);
    expect(parseRuleQualityRejection(body)).toEqual(expected);
  });

  it('parses k8s Status causes and keeps the team', () => {
    const rejected = { ...detail, ruleUID: '', policy: { name: 'p', team: 'ops' } };
    const status = {
      message: 'rejected',
      details: {
        causes: [
          { type: 'RuleRejected', message: JSON.stringify(rejected) },
          { type: 'Other', message: 'x' },
        ],
      },
    };
    expect(parseRuleQualityRejection({ data: status })?.details).toEqual([rejected]);
  });

  it('returns undefined for unrelated errors', () => {
    expect(parseRuleQualityRejection(new Error('boom'))).toBeUndefined();
    expect(parseRuleQualityRejection({ data: { message: 'nope', details: [] } })).toBeUndefined();
    expect(
      parseRuleQualityRejection({ data: { details: { causes: [{ type: 'RuleRejected', message: 'x' }] } } })
    ).toBeUndefined();
    expect(parseRuleQualityRejection('str')).toBeUndefined();
  });
});

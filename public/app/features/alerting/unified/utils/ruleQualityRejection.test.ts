import { parseRuleQualityRejection } from './ruleQualityRejection';

const detail = {
  ruleUID: 'abc',
  folderUID: 'f1',
  group: 'g',
  title: 'High CPU',
  missingFields: [
    {
      field: 'annotations.summary',
      policies: [
        { name: 'Platform', uid: 'ee3f9a2c' },
        { name: 'default', uid: 'default' },
      ],
    },
  ],
};

describe('parseRuleQualityRejection', () => {
  it('parses the ruler body, also when wrapped in a fetch error', () => {
    const body = { message: '1 of 1 alert rules do not meet an alert rule quality policy', details: [detail] };
    const expected = { message: body.message, details: [detail] };
    expect(parseRuleQualityRejection({ status: 400, data: body })).toEqual(expected);
    expect(parseRuleQualityRejection(body)).toEqual(expected);
  });

  it('parses k8s Status causes and reads the missing fields with their policies', () => {
    const rejected = { ...detail, ruleUID: '' };
    const status = {
      message: 'rejected',
      details: {
        causes: [
          { reason: 'RuleQualityPolicyViolation', message: JSON.stringify(rejected) },
          { reason: 'Other', message: 'x' },
        ],
      },
    };
    expect(parseRuleQualityRejection({ data: status })?.details).toEqual([rejected]);
  });

  it('returns undefined for unrelated errors', () => {
    expect(parseRuleQualityRejection(new Error('boom'))).toBeUndefined();
    expect(parseRuleQualityRejection({ data: { message: 'nope', details: [] } })).toBeUndefined();
    expect(
      parseRuleQualityRejection({
        data: { details: { causes: [{ reason: 'RuleQualityPolicyViolation', message: 'x' }] } },
      })
    ).toBeUndefined();
    expect(parseRuleQualityRejection('str')).toBeUndefined();
  });
});

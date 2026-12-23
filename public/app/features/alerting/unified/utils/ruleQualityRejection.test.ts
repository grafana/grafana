import { type useAppNotification } from 'app/core/copy/appNotification';

import { notifyRuleQualityRejection, parseRuleQualityRejection } from './ruleQualityRejection';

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

const expectedDetail = {
  ruleUID: 'abc',
  folderUID: 'f1',
  group: 'g',
  title: 'High CPU',
  missingFields: [{ field: 'annotations.summary', policies: [{ name: 'Platform' }, { name: 'default' }] }],
};

describe('parseRuleQualityRejection', () => {
  it('parses the ruler body, also when wrapped in a fetch error', () => {
    const body = { message: '1 of 1 alert rules do not meet an alert rule quality policy', details: [detail] };
    const expected = { details: [expectedDetail] };
    expect(parseRuleQualityRejection({ status: 400, data: body })).toEqual(expected);
    expect(parseRuleQualityRejection(body)).toEqual(expected);
  });

  it('parses k8s Status causes and reads the missing fields with their policies', () => {
    const rejected = { title: detail.title, folderUID: detail.folderUID, missingFields: detail.missingFields };
    const status = {
      message: 'rejected',
      details: {
        causes: [
          { reason: 'RuleQualityPolicyViolation', message: JSON.stringify(rejected) },
          { reason: 'RuleQualityPolicyViolation', message: 'invalid JSON' },
          { reason: 'Other', message: JSON.stringify(detail) },
        ],
      },
    };
    expect(parseRuleQualityRejection({ data: status })?.details).toEqual([
      { ...expectedDetail, ruleUID: '', group: '' },
    ]);
  });

  it('keeps valid rules, fields and policies alongside malformed entries', () => {
    const field = detail.missingFields[0];
    const mixed = {
      ...detail,
      missingFields: [null, { ...field, policies: [{ name: 42 }, ...field.policies] }],
    };

    expect(parseRuleQualityRejection({ details: [{ missingFields: [null] }, mixed] })).toEqual({
      details: [expectedDetail],
    });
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

describe('notifyRuleQualityRejection', () => {
  const notifyApp = { error: jest.fn() } as unknown as ReturnType<typeof useAppNotification>;

  beforeEach(() => jest.clearAllMocks());

  it('shows a toast naming each rejected rule and returns true', () => {
    const second = { ...detail, ruleUID: 'def', title: '' };
    expect(notifyRuleQualityRejection(notifyApp, { details: [detail, second] })).toBe(true);
    expect(notifyApp.error).toHaveBeenCalledTimes(1);
    expect(notifyApp.error).toHaveBeenCalledWith(
      'The rule does not meet the alert rule quality policy',
      'High CPU: annotations.summary; def: annotations.summary'
    );
  });

  it('returns false for other errors', () => {
    expect(notifyRuleQualityRejection(notifyApp, new Error('boom'))).toBe(false);
    expect(notifyApp.error).not.toHaveBeenCalled();
  });
});

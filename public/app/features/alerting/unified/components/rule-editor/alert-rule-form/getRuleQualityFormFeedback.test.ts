import { getRuleQualityFormFeedback } from './getRuleQualityFormFeedback';

describe('getRuleQualityFormFeedback', () => {
  it('keeps other rules and fields without editable inputs in the rejection summary', () => {
    const policies = [{ name: 'Platform', uid: 'platform' }];
    const internalField = { field: 'annotations.__dashboardUid__', policies };
    const editedRule = {
      ruleUID: 'abc',
      folderUID: 'f1',
      group: 'g',
      title: 'High CPU',
      missingFields: [{ field: 'labels.service.owner', policies }, internalField],
    };
    const otherRule = { ...editedRule, ruleUID: 'def', missingFields: [{ field: 'annotations.summary', policies }] };

    const feedback = getRuleQualityFormFeedback({ message: 'Rejected', details: [editedRule, otherRule] }, 'abc');

    expect(feedback.labels).toEqual(new Map([['service.owner', 'Required by Platform']]));
    expect(feedback.annotations.size).toBe(0);
    expect(feedback.summary?.details).toEqual([{ ...editedRule, missingFields: [internalField] }, otherRule]);
  });
});

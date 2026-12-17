import { type DataFrame, FieldType } from '@grafana/data';

import { countInstances } from './SummaryStats';

describe('countInstances', () => {
  it('should return zeros when required fields are missing', () => {
    const frame = { length: 0, fields: [] } as unknown as DataFrame;
    expect(countInstances(frame)).toEqual({ firing: 0, pending: 0 });
  });

  it('should return the Value for each alertstate', () => {
    const frame = {
      length: 2,
      fields: [
        { name: 'alertstate', type: FieldType.string, config: {}, values: ['firing', 'pending'] },
        { name: 'Value', type: FieldType.number, config: {}, values: [10, 3] },
      ],
    } as unknown as DataFrame;
    expect(countInstances(frame)).toEqual({ firing: 10, pending: 3 });
  });

  it('should return 0 for a state not present in the frame', () => {
    const frame = {
      length: 1,
      fields: [
        { name: 'alertstate', type: FieldType.string, config: {}, values: ['firing'] },
        { name: 'Value', type: FieldType.number, config: {}, values: [5] },
      ],
    } as unknown as DataFrame;
    expect(countInstances(frame)).toEqual({ firing: 5, pending: 0 });
  });

  it('should accept a Value #<refId> field name', () => {
    const frame = {
      length: 1,
      fields: [
        { name: 'alertstate', type: FieldType.string, config: {}, values: ['firing'] },
        { name: 'Value #B', type: FieldType.number, config: {}, values: [7] },
      ],
    } as unknown as DataFrame;
    expect(countInstances(frame)).toEqual({ firing: 7, pending: 0 });
  });
});

import { labelOptions, MAX_LABEL_OPTIONS } from './labelOptions';

const ABSENT = 'Not in this data source';

describe('labelOptions', () => {
  it('offers the labels the data source has first, and says of the others that it does not have them', () => {
    expect(labelOptions('logs', ['app', 'service_name', 'zone'], '', ABSENT)).toEqual([
      { value: 'service_name' },
      { value: 'app' },
      { value: 'service', description: ABSENT },
      { value: 'container', description: ABSENT },
    ]);
  });

  it('offers the labels of the table without a description when the names could not be read', () => {
    expect(labelOptions('traces', undefined, '', ABSENT)).toEqual([
      { value: 'resource.service.name' },
      { value: 'span.service_name' },
    ]);
  });

  it('offers the data source labels that contain the text, ignoring case, with the candidates first', () => {
    expect(
      labelOptions('metrics', ['zone', 'job', 'my_Service_id', 'service', 'service_name'], ' SERVICE ', ABSENT)
    ).toEqual([{ value: 'service' }, { value: 'service_name' }, { value: 'my_Service_id' }]);
  });

  it('says that a candidate that contains the text is not in the data source when it is not', () => {
    expect(labelOptions('logs', ['zone'], 'app', ABSENT)).toEqual([{ value: 'app', description: ABSENT }]);
  });

  it('lists no label name twice, and at most as many as the limit', () => {
    const names = ['service_name', ...Array.from({ length: MAX_LABEL_OPTIONS + 50 }, (_, n) => `x_service_${n}`)];

    const options = labelOptions('profiles', names, 'service', ABSENT);

    expect(options[0]).toEqual({ value: 'service_name' });
    expect(options).toHaveLength(1 + MAX_LABEL_OPTIONS);
    expect(new Set(options.map((option) => option.value)).size).toBe(options.length);
  });

  it('offers nothing for text that no label contains', () => {
    expect(labelOptions('metrics', ['job'], 'zzz', ABSENT)).toEqual([]);
  });
});

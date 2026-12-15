import { getDataSourceInstance } from '@grafana/runtime';

import { fetchProfileServiceNames, fetchPyroscopeLabelValues } from './pyroscopeLabelValues';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getDataSourceInstance: jest.fn(),
}));

const getMock = jest.fn();

describe('fetchProfileServiceNames', () => {
  beforeEach(() => {
    getMock.mockReset();
    jest.mocked(getDataSourceInstance).mockImplementation(getMock);
  });

  it('asks the datasource for the service_name values over the window', async () => {
    const getLabelValues = jest.fn().mockResolvedValue(['ebpf/shop/banking', 'payments']);
    getMock.mockResolvedValue({ getLabelValues });

    await expect(fetchProfileServiceNames('pyro-1', 1000, 2000)).resolves.toEqual(['ebpf/shop/banking', 'payments']);

    expect(getMock).toHaveBeenCalledWith('pyro-1');
    expect(getLabelValues).toHaveBeenCalledTimes(1);
    expect(getLabelValues).toHaveBeenCalledWith('{}', 'service_name', 1000, 2000);
  });

  it('returns an empty list when Pyroscope answers with no services', async () => {
    getMock.mockResolvedValue({ getLabelValues: jest.fn().mockResolvedValue([]) });

    await expect(fetchProfileServiceNames('pyro-1', 1000, 2000)).resolves.toEqual([]);
  });

  it('keeps only the string values', async () => {
    getMock.mockResolvedValue({ getLabelValues: jest.fn().mockResolvedValue(['banking', 5, null, 'payments']) });

    await expect(fetchProfileServiceNames('pyro-1', 1000, 2000)).resolves.toEqual(['banking', 'payments']);
  });

  it.each([
    { desc: 'a datasource without getLabelValues', datasource: { query: jest.fn() } },
    { desc: 'a getLabelValues that is not a function', datasource: { getLabelValues: 'nope' } },
    { desc: 'no datasource', datasource: undefined },
    { desc: 'an answer that is not a list', datasource: { getLabelValues: jest.fn().mockResolvedValue('banking') } },
  ])('gives undefined for $desc', async ({ datasource }) => {
    getMock.mockResolvedValue(datasource);

    await expect(fetchProfileServiceNames('pyro-1', 1000, 2000)).resolves.toBeUndefined();
  });

  it('gives undefined when the datasource cannot be loaded', async () => {
    getMock.mockRejectedValue(new Error('not found'));

    await expect(fetchProfileServiceNames('pyro-1', 1000, 2000)).resolves.toBeUndefined();
  });

  it('gives undefined when the label request fails', async () => {
    getMock.mockResolvedValue({ getLabelValues: jest.fn().mockRejectedValue(new Error('500')) });

    await expect(fetchProfileServiceNames('pyro-1', 1000, 2000)).resolves.toBeUndefined();
  });
});

describe('fetchPyroscopeLabelValues', () => {
  beforeEach(() => {
    getMock.mockReset();
    jest.mocked(getDataSourceInstance).mockImplementation(getMock);
  });

  it('asks the datasource for the values of the label over the window', async () => {
    const getLabelValues = jest.fn().mockResolvedValue(['banking']);
    getMock.mockResolvedValue({ getLabelValues });

    await expect(fetchPyroscopeLabelValues('pyro-1', 'app', 1000, 2000)).resolves.toEqual(['banking']);

    expect(getLabelValues).toHaveBeenCalledWith('{}', 'app', 1000, 2000);
  });

  it('gives undefined when Pyroscope cannot answer', async () => {
    getMock.mockRejectedValue(new Error('not found'));

    await expect(fetchPyroscopeLabelValues('pyro-1', 'app', 1000, 2000)).resolves.toBeUndefined();
  });
});

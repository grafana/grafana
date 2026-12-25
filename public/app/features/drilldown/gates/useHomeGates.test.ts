import { renderHook, waitFor } from '@testing-library/react';

import { fetchStackReadiness } from '../kg/stackStatus';

import { findKnowledgeGraphDatasource } from './kgDatasource';
import { useHomeGates } from './useHomeGates';

jest.mock('./kgDatasource', () => ({
  findKnowledgeGraphDatasource: jest.fn(),
}));

jest.mock('../kg/stackStatus', () => ({
  fetchStackReadiness: jest.fn(),
}));

const findMock = jest.mocked(findKnowledgeGraphDatasource);
const readinessMock = jest.mocked(fetchStackReadiness);

describe('useHomeGates', () => {
  beforeEach(() => {
    findMock.mockReset();
    readinessMock.mockReset();
  });

  it('is ready with the datasource uid when the graph is ready', async () => {
    findMock.mockResolvedValue('kg-1');
    readinessMock.mockResolvedValue({ state: 'ready' });

    const { result } = renderHook(() => useHomeGates());

    await waitFor(() => expect(result.current).toEqual({ status: 'ready', kgDatasourceUid: 'kg-1' }));
    expect(readinessMock).toHaveBeenCalledWith('kg-1');
  });

  it('is loading until the lookups settle', async () => {
    findMock.mockResolvedValue('kg-1');
    readinessMock.mockResolvedValue({ state: 'ready' });

    const { result } = renderHook(() => useHomeGates());

    expect(result.current).toEqual({ status: 'loading' });
    await waitFor(() => expect(result.current.status).toBe('ready'));
  });

  it('is unavailable without checking the status when there is no Knowledge Graph datasource', async () => {
    findMock.mockResolvedValue(undefined);

    const { result } = renderHook(() => useHomeGates());

    await waitFor(() => expect(result.current).toEqual({ status: 'unavailable' }));
    expect(readinessMock).not.toHaveBeenCalled();
  });

  it.each([
    { name: 'the graph is not ready', readiness: { state: 'unavailable' as const } },
    { name: 'the status check fails', readiness: { state: 'error' as const, message: 'boom' } },
  ])('is unavailable when $name', async ({ readiness }) => {
    findMock.mockResolvedValue('kg-1');
    readinessMock.mockResolvedValue(readiness);

    const { result } = renderHook(() => useHomeGates());

    await waitFor(() => expect(result.current).toEqual({ status: 'unavailable' }));
  });

  it('is unavailable when the datasource lookup fails', async () => {
    findMock.mockRejectedValue(new Error('list failed'));

    const { result } = renderHook(() => useHomeGates());

    await waitFor(() => expect(result.current).toEqual({ status: 'unavailable' }));
  });

  it('looks the graph up once, and does not look again when it renders again', async () => {
    findMock.mockResolvedValue('kg-1');
    readinessMock.mockResolvedValue({ state: 'ready' });

    const { result, rerender } = renderHook(() => useHomeGates());
    await waitFor(() => expect(result.current.status).toBe('ready'));
    rerender();

    expect(findMock).toHaveBeenCalledTimes(1);
    expect(readinessMock).toHaveBeenCalledTimes(1);
  });
});

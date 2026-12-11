import { act, renderHook, waitFor } from '@testing-library/react';

import { useAssistant } from '@grafana/assistant';

import { fetchStackReadiness } from '../kg/stackStatus';

import { findKnowledgeGraphDatasource } from './kgDatasource';
import { useHomeGates } from './useHomeGates';

jest.mock('@grafana/assistant', () => ({
  ...jest.requireActual('@grafana/assistant'),
  useAssistant: jest.fn(),
}));

jest.mock('./kgDatasource', () => ({
  findKnowledgeGraphDatasource: jest.fn(),
}));

jest.mock('../kg/stackStatus', () => ({
  fetchStackReadiness: jest.fn(),
}));

const useAssistantMock = jest.mocked(useAssistant);
const findMock = jest.mocked(findKnowledgeGraphDatasource);
const readinessMock = jest.mocked(fetchStackReadiness);

function mockAssistant(state: { isAvailable: boolean; isLoading?: boolean; withOpen?: boolean }) {
  useAssistantMock.mockReturnValue({
    isAvailable: state.isAvailable,
    isLoading: state.isLoading ?? false,
    openAssistant: state.withOpen === false ? undefined : jest.fn(),
    closeAssistant: jest.fn(),
    toggleAssistant: jest.fn(),
  } as unknown as ReturnType<typeof useAssistant>);
}

describe('useHomeGates', () => {
  beforeEach(() => {
    findMock.mockReset();
    readinessMock.mockReset();
    useAssistantMock.mockReset();
  });

  it('is ready with the datasource uid when the assistant is available and the graph is ready', async () => {
    mockAssistant({ isAvailable: true });
    findMock.mockResolvedValue('kg-1');
    readinessMock.mockResolvedValue({ state: 'ready' });

    const { result } = renderHook(() => useHomeGates());

    await waitFor(() => expect(result.current).toEqual({ status: 'ready', kgDatasourceUid: 'kg-1' }));
    expect(readinessMock).toHaveBeenCalledWith('kg-1');
  });

  it('is loading until the lookups settle', async () => {
    mockAssistant({ isAvailable: true });
    findMock.mockResolvedValue('kg-1');
    readinessMock.mockResolvedValue({ state: 'ready' });

    const { result } = renderHook(() => useHomeGates());

    expect(result.current).toEqual({ status: 'loading' });
    await waitFor(() => expect(result.current.status).toBe('ready'));
  });

  it('is loading while the assistant is still resolving, without calling the Knowledge Graph', async () => {
    mockAssistant({ isAvailable: false, isLoading: true });

    const { result } = renderHook(() => useHomeGates());
    await act(async () => {});

    expect(result.current).toEqual({ status: 'loading' });
    expect(findMock).not.toHaveBeenCalled();
    expect(readinessMock).not.toHaveBeenCalled();
  });

  it.each([
    { name: 'the assistant is unavailable', assistant: { isAvailable: false } },
    { name: 'the assistant cannot be opened', assistant: { isAvailable: true, withOpen: false } },
  ])('is unavailable and never calls the Knowledge Graph when $name', async ({ assistant }) => {
    mockAssistant(assistant);

    const { result } = renderHook(() => useHomeGates());

    await waitFor(() => expect(result.current).toEqual({ status: 'unavailable' }));
    expect(findMock).not.toHaveBeenCalled();
    expect(readinessMock).not.toHaveBeenCalled();
  });

  it('is unavailable without checking the status when there is no Knowledge Graph datasource', async () => {
    mockAssistant({ isAvailable: true });
    findMock.mockResolvedValue(undefined);

    const { result } = renderHook(() => useHomeGates());

    await waitFor(() => expect(result.current).toEqual({ status: 'unavailable' }));
    expect(readinessMock).not.toHaveBeenCalled();
  });

  it.each([
    { name: 'the graph is not ready', readiness: { state: 'unavailable' as const } },
    { name: 'the status check fails', readiness: { state: 'error' as const, message: 'boom' } },
  ])('is unavailable when $name', async ({ readiness }) => {
    mockAssistant({ isAvailable: true });
    findMock.mockResolvedValue('kg-1');
    readinessMock.mockResolvedValue(readiness);

    const { result } = renderHook(() => useHomeGates());

    await waitFor(() => expect(result.current).toEqual({ status: 'unavailable' }));
  });

  it('is unavailable when the datasource lookup fails', async () => {
    mockAssistant({ isAvailable: true });
    findMock.mockRejectedValue(new Error('list failed'));

    const { result } = renderHook(() => useHomeGates());

    await waitFor(() => expect(result.current).toEqual({ status: 'unavailable' }));
  });

  it('becomes ready when the assistant registers after the first render', async () => {
    mockAssistant({ isAvailable: false });
    findMock.mockResolvedValue('kg-1');
    readinessMock.mockResolvedValue({ state: 'ready' });

    const { result, rerender } = renderHook(() => useHomeGates());
    await waitFor(() => expect(result.current).toEqual({ status: 'unavailable' }));

    mockAssistant({ isAvailable: true });
    rerender();

    await waitFor(() => expect(result.current).toEqual({ status: 'ready', kgDatasourceUid: 'kg-1' }));
  });
});

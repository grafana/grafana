import { act, renderHook, waitFor } from '@testing-library/react';

import { searchServices } from '../kg/kgClient';
import { type KgEntity, type KgSearchResult } from '../kg/kgTypes';

import { getPinnedService, setPinnedService } from './pinnedService';
import { useServiceList } from './useServiceList';

jest.mock('../kg/kgClient', () => ({ searchServices: jest.fn() }));

const searchMock = jest.mocked(searchServices);
const range = { startMs: 1_700_000_040_000, endMs: 1_700_003_640_000 };

function entity(id: number, name: string, overrides: Partial<KgEntity> = {}): KgEntity {
  return {
    id,
    name,
    type: 'Service',
    env: 'prod',
    site: 'us-east',
    namespace: 'shop',
    properties: {},
    insights: [],
    ...overrides,
  };
}

const ok = (entities: KgEntity[], flags: { complete?: boolean; capped?: boolean } = {}): KgSearchResult => ({
  status: 'ok',
  entities,
  complete: flags.complete ?? true,
  capped: flags.capped ?? false,
});

const all = [entity(1, 'a'), entity(2, 'b'), entity(3, 'c'), entity(4, 'd')];

/** Answers the unnamed search with `all`, and a named search with the entities that carry the name. */
function answer(named: Record<string, KgSearchResult> = {}) {
  searchMock.mockImplementation(async ({ name }) => (name === undefined ? ok(all) : (named[name] ?? ok([]))));
}

const namesOf = (state: ReturnType<typeof useServiceList>['state']) =>
  state.status === 'ready' ? state.entities.map((e) => e.name) : state.status;

function setup(options: { uid?: string; range?: typeof range } = {}) {
  return renderHook(({ uid, r }) => useServiceList({ kgDatasourceUid: uid, range: r }), {
    initialProps: { uid: options.uid ?? 'kg-1', r: options.range ?? range },
  });
}

describe('useServiceList', () => {
  beforeEach(() => {
    localStorage.clear();
    searchMock.mockReset();
    answer();
  });

  it('is loading, then lists the most urgent services with the flags of the search', async () => {
    searchMock.mockResolvedValue(ok(all, { complete: false, capped: true }));

    const { result } = setup();

    expect(result.current.state).toEqual({ status: 'loading' });
    await waitFor(() => expect(result.current.state.status).toBe('ready'));
    expect(result.current.state).toEqual({
      status: 'ready',
      entities: all.slice(0, 3),
      allEntities: all,
      lastSearchedId: undefined,
      capped: true,
      complete: false,
      searchedName: undefined,
    });
    expect(searchMock).toHaveBeenCalledTimes(1);
    expect(searchMock).toHaveBeenCalledWith({
      datasourceUid: 'kg-1',
      startMs: 1_700_000_040_000,
      endMs: 1_700_003_640_000,
      name: undefined,
      signal: expect.any(AbortSignal),
    });
  });

  it('reports a failed search with its message and status', async () => {
    searchMock.mockResolvedValue({ status: 'error', message: 'kg down', httpStatus: 503 });

    const { result } = setup();

    await waitFor(() => expect(result.current.state).toEqual({ status: 'error', message: 'kg down', httpStatus: 503 }));
  });

  it('reports a search that throws as an error', async () => {
    searchMock.mockRejectedValue(new Error('boom'));

    const { result } = setup();

    await waitFor(() => expect(result.current.state).toEqual({ status: 'error', message: 'boom' }));
  });

  it('lists the pinned service first without looking it up when the search returned it', async () => {
    setPinnedService({ name: 'd', env: 'prod', site: 'us-east', namespace: 'shop' });

    const { result } = setup();

    await waitFor(() => expect(result.current.state.status).toBe('ready'));
    expect(namesOf(result.current.state)).toEqual(['d', 'a', 'b']);
    expect(result.current.state).toMatchObject({ lastSearchedId: 4 });
    expect(searchMock).toHaveBeenCalledTimes(1);
  });

  it('looks the pinned service up by name when the search did not return it, and lists it first', async () => {
    setPinnedService({ name: 'z', env: 'prod', site: 'us-east', namespace: 'shop' });
    answer({ z: ok([entity(9, 'z')]) });

    const { result } = setup();

    await waitFor(() => expect(namesOf(result.current.state)).toEqual(['z', 'a', 'b']));
    expect(result.current.state).toMatchObject({ lastSearchedId: 9 });
    expect(searchMock).toHaveBeenCalledTimes(2);
    expect(searchMock.mock.calls[1][0]).toMatchObject({ name: 'z' });
  });

  it('stays loading until the pin lookup answers, so the list does not reorder under the user', async () => {
    setPinnedService({ name: 'z' });
    let answerLookup: (result: KgSearchResult) => void = () => {};
    searchMock.mockImplementation(({ name }) =>
      name === undefined ? Promise.resolve(ok(all)) : new Promise((resolve) => (answerLookup = resolve))
    );

    const { result } = setup();
    await waitFor(() => expect(searchMock).toHaveBeenCalledTimes(2));

    expect(result.current.state).toEqual({ status: 'loading' });
    await act(async () => answerLookup(ok([entity(9, 'z')])));
    expect(namesOf(result.current.state)).toEqual(['z', 'a', 'b']);
  });

  it('lists the most urgent services when the pin cannot be found or the lookup fails', async () => {
    setPinnedService({ name: 'z' });
    answer({ z: { status: 'error', message: 'nope' } });

    const { result } = setup();

    await waitFor(() => expect(result.current.state.status).toBe('ready'));
    expect(namesOf(result.current.state)).toEqual(['a', 'b', 'c']);
    expect(result.current.state).toMatchObject({ lastSearchedId: undefined });
  });

  it('does not look anything up when nothing is pinned', async () => {
    const { result } = setup();

    await waitFor(() => expect(result.current.state.status).toBe('ready'));
    expect(searchMock).toHaveBeenCalledTimes(1);
  });

  describe('search', () => {
    it('lists the matches first with the most urgent after them, and remembers the first match as the pin', async () => {
      const match = entity(7, 'banking', { env: 'staging', site: 'eu-west', namespace: 'pay' });
      answer({ banking: ok([match]) });
      const { result } = setup();
      await waitFor(() => expect(result.current.state.status).toBe('ready'));

      act(() => result.current.search('  banking  '));

      expect(result.current.state).toEqual({ status: 'loading' });
      await waitFor(() => expect(namesOf(result.current.state)).toEqual(['banking', 'a', 'b']));
      expect(result.current.state).toMatchObject({ lastSearchedId: 7, searchedName: 'banking' });
      expect(searchMock).toHaveBeenLastCalledWith(expect.objectContaining({ name: 'banking' }));
      expect(getPinnedService()).toEqual({ name: 'banking', env: 'staging', site: 'eu-west', namespace: 'pay' });
    });

    it('keeps every service of the unnamed search available while a search is shown', async () => {
      answer({ banking: ok([entity(7, 'banking')]) });
      const { result } = setup();
      await waitFor(() => expect(result.current.state.status).toBe('ready'));

      act(() => result.current.search('banking'));

      await waitFor(() => expect(result.current.state).toMatchObject({ searchedName: 'banking', status: 'ready' }));
      expect(result.current.state).toMatchObject({ allEntities: all });
    });

    it('lists the most urgent services and stores no pin when the search matches nothing', async () => {
      setPinnedService({ name: 'a' });
      const { result } = setup();
      await waitFor(() => expect(result.current.state.status).toBe('ready'));

      act(() => result.current.search('nothing'));

      await waitFor(() => expect(result.current.state).toMatchObject({ status: 'ready', searchedName: 'nothing' }));
      expect(namesOf(result.current.state)).toEqual(['a', 'b', 'c']);
      expect(result.current.state).toMatchObject({ lastSearchedId: undefined });
      expect(getPinnedService()).toEqual({ name: 'a', env: undefined, site: undefined, namespace: undefined });
    });

    it('treats a blank search as no search, without a request', async () => {
      const { result } = setup();
      await waitFor(() => expect(result.current.state.status).toBe('ready'));

      act(() => result.current.search('   '));

      expect(result.current.state).toMatchObject({ status: 'ready', searchedName: undefined });
      expect(searchMock).toHaveBeenCalledTimes(1);
    });

    it('reports a failed search as an error, and recovers when the search is cleared', async () => {
      answer({ banking: { status: 'error', message: 'search failed', httpStatus: 500 } });
      const { result } = setup();
      await waitFor(() => expect(result.current.state.status).toBe('ready'));

      act(() => result.current.search('banking'));
      await waitFor(() =>
        expect(result.current.state).toEqual({ status: 'error', message: 'search failed', httpStatus: 500 })
      );
      act(() => result.current.clearSearch());

      expect(namesOf(result.current.state)).toEqual(['a', 'b', 'c']);
      expect(searchMock.mock.calls.filter(([options]) => options.name === undefined)).toHaveLength(1);
    });

    it('lists the searched service first after the search is cleared, because it is now the pin', async () => {
      answer({ d: ok([all[3]]) });
      const { result } = setup();
      await waitFor(() => expect(result.current.state.status).toBe('ready'));
      act(() => result.current.search('d'));
      await waitFor(() => expect(result.current.state).toMatchObject({ searchedName: 'd', status: 'ready' }));

      act(() => result.current.clearSearch());

      await waitFor(() => expect(namesOf(result.current.state)).toEqual(['d', 'a', 'b']));
      expect(result.current.state).toMatchObject({ lastSearchedId: 4, searchedName: undefined });
    });
  });

  describe('unpin', () => {
    it('forgets the pin and lists the most urgent services again', async () => {
      setPinnedService({ name: 'd', env: 'prod', site: 'us-east', namespace: 'shop' });
      const { result } = setup();
      await waitFor(() => expect(namesOf(result.current.state)).toEqual(['d', 'a', 'b']));

      act(() => result.current.unpin());

      expect(namesOf(result.current.state)).toEqual(['a', 'b', 'c']);
      expect(result.current.state).toMatchObject({ lastSearchedId: undefined });
      expect(getPinnedService()).toBeUndefined();
    });

    it('ends the search that set the pin, and does not pin its match again', async () => {
      answer({ d: ok([all[3]]) });
      const { result } = setup();
      await waitFor(() => expect(result.current.state.status).toBe('ready'));
      act(() => result.current.search('d'));
      await waitFor(() => expect(result.current.state).toMatchObject({ searchedName: 'd', status: 'ready' }));

      act(() => result.current.unpin());

      expect(result.current.state).toMatchObject({
        status: 'ready',
        searchedName: undefined,
        lastSearchedId: undefined,
      });
      expect(namesOf(result.current.state)).toEqual(['a', 'b', 'c']);
      expect(getPinnedService()).toBeUndefined();
    });

    it('drops a pin that is looked up by name and is not among the most urgent', async () => {
      setPinnedService({ name: 'z', env: 'prod' });
      answer({ z: ok([entity(9, 'z', { env: 'prod' })]) });
      const { result } = setup();
      await waitFor(() => expect(namesOf(result.current.state)).toEqual(['z', 'a', 'b']));

      act(() => result.current.unpin());

      expect(namesOf(result.current.state)).toEqual(['a', 'b', 'c']);
    });

    it('can pin again after unpinning, by searching', async () => {
      answer({ c: ok([all[2]]) });
      const { result } = setup();
      await waitFor(() => expect(result.current.state.status).toBe('ready'));
      act(() => result.current.search('c'));
      await waitFor(() => expect(result.current.state).toMatchObject({ searchedName: 'c', status: 'ready' }));
      act(() => result.current.unpin());

      act(() => result.current.search('c'));

      await waitFor(() => expect(result.current.state).toMatchObject({ searchedName: 'c', lastSearchedId: 3 }));
      expect(getPinnedService()).toMatchObject({ name: 'c' });
    });

    it('does nothing harmful when nothing is pinned', async () => {
      const { result } = setup();
      await waitFor(() => expect(result.current.state.status).toBe('ready'));

      act(() => result.current.unpin());

      expect(namesOf(result.current.state)).toEqual(['a', 'b', 'c']);
    });
  });

  it('searches again when the range or the datasource changes, and aborts the earlier request', async () => {
    const { result, rerender } = setup();
    await waitFor(() => expect(result.current.state.status).toBe('ready'));
    const firstSignal = searchMock.mock.calls[0][0].signal;

    rerender({ uid: 'kg-2', r: range });
    await waitFor(() => expect(searchMock).toHaveBeenCalledTimes(2));
    expect(searchMock.mock.calls[1][0]).toMatchObject({ datasourceUid: 'kg-2' });
    expect(firstSignal?.aborted).toBe(true);

    rerender({ uid: 'kg-2', r: { startMs: range.startMs + 60_000, endMs: range.endMs + 60_000 } });
    await waitFor(() => expect(searchMock).toHaveBeenCalledTimes(3));
    expect(searchMock.mock.calls[2][0]).toMatchObject({ startMs: 1_700_000_100_000, endMs: 1_700_003_700_000 });
  });

  it('shows loading rather than the earlier list while the new search is in flight', async () => {
    const { result, rerender } = setup();
    await waitFor(() => expect(result.current.state.status).toBe('ready'));
    searchMock.mockReturnValue(new Promise(() => {}));

    rerender({ uid: 'kg-2', r: range });

    expect(result.current.state).toEqual({ status: 'loading' });
  });

  it('shows loading rather than the earlier list when only the range changes', async () => {
    const { result, rerender } = setup();
    await waitFor(() => expect(result.current.state.status).toBe('ready'));
    searchMock.mockReturnValue(new Promise(() => {}));

    rerender({ uid: 'kg-1', r: { startMs: range.startMs + 60_000, endMs: range.endMs + 60_000 } });

    expect(result.current.state).toEqual({ status: 'loading' });
  });

  it('ignores an answer that arrives after its search was replaced', async () => {
    let answerStale: (result: KgSearchResult) => void = () => {};
    searchMock.mockReturnValueOnce(new Promise((resolve) => (answerStale = resolve)));
    const { result, rerender } = setup();
    searchMock.mockResolvedValue(ok([entity(20, 'fresh')]));

    rerender({ uid: 'kg-2', r: range });
    await waitFor(() => expect(namesOf(result.current.state)).toEqual(['fresh']));
    await act(async () => answerStale(ok(all)));

    expect(namesOf(result.current.state)).toEqual(['fresh']);
  });

  it('aborts the request when the page goes away', async () => {
    searchMock.mockReturnValue(new Promise(() => {}));
    const { unmount } = setup();
    const signal = searchMock.mock.calls[0][0].signal;

    unmount();

    expect(signal?.aborted).toBe(true);
  });
});

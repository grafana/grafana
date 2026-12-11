import { HttpResponse, http } from 'msw';

import { config } from '@grafana/runtime';
import { UserStorage } from '@grafana/runtime/internal';

import { setupMswServer } from '../../mockApi';

import { readFreshItem, readSavedSearches } from './savedSearchesStorage';

const server = setupMswServer();

const USER_UID = 'user-uid';
const RECORD_URL = `/apis/userstorage.grafana.app/v0alpha1/namespaces/${config.namespace}/user-storage/alerting:${USER_UID}`;

function serveRecord(data: Record<string, string>) {
  server.use(http.get(RECORD_URL, () => HttpResponse.json({ metadata: { resourceVersion: '1' }, spec: { data } })));
}

beforeEach(() => {
  localStorage.clear();
  jest.replaceProperty(config.bootData, 'user', { ...config.bootData.user, uid: USER_UID, isSignedIn: true });
});

afterEach(() => {
  jest.restoreAllMocks();
});

describe('readFreshItem', () => {
  it('answers with what the server holds now, not what an earlier read cached', async () => {
    const storage = new UserStorage('alerting');
    serveRecord({});
    expect(await storage.getItem('marker')).toBeNull();

    serveRecord({ marker: 'true' });

    expect(await storage.getItem('marker')).toBeNull();
    expect(await readFreshItem(storage, 'marker')).toBe('true');
  });

  it('rejects when the server cannot be read, instead of answering from browser storage', async () => {
    localStorage.setItem(`alerting:${USER_UID}:marker`, 'true');
    server.use(http.get(RECORD_URL, () => HttpResponse.json({}, { status: 500 })));

    await expect(readFreshItem(new UserStorage('alerting'), 'marker')).rejects.toMatchObject({ status: 500 });
  });
});

describe('readSavedSearches', () => {
  it('reads searches kept only in browser storage while the server has no record', async () => {
    const searches = [{ id: 'cpu', name: 'Busy CPUs', query: 'cpu', isDefault: false }];
    localStorage.setItem(`alerting:${USER_UID}:savedSearches`, JSON.stringify(searches));

    expect(await readSavedSearches({ storageKey: 'savedSearches' })).toEqual(searches);
  });
});

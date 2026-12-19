import { faro } from '@grafana/faro-web-sdk';

import { getFaroSessionId } from './faroSessionId';

jest.mock('@grafana/faro-web-sdk', () => ({
  faro: { api: { getSession: jest.fn() } },
}));

describe('getFaroSessionId', () => {
  const getSessionMock = jest.mocked(faro.api.getSession);

  afterEach(() => {
    getSessionMock.mockReset();
  });

  it('returns the active session ID', () => {
    getSessionMock.mockReturnValue({ id: 'abc123XYZ0' });

    expect(getFaroSessionId()).toBe('abc123XYZ0');
  });

  it('returns undefined when there is no session', () => {
    getSessionMock.mockReturnValue(undefined);

    expect(getFaroSessionId()).toBeUndefined();
  });

  it('returns undefined when the session ID is empty', () => {
    getSessionMock.mockReturnValue({ id: '' });

    expect(getFaroSessionId()).toBeUndefined();
  });
});

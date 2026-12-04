import { renderFailureFromError, sendRenderComplete } from './sendRenderComplete';

describe('sendRenderComplete', () => {
  let messageChannelMock: jest.Mock;

  beforeEach(() => {
    messageChannelMock = jest.fn();
    window.__grafanaImageRendererMessageChannel = messageChannelMock;
  });

  afterEach(() => {
    delete (window as Record<string, unknown>).__grafanaImageRendererMessageChannel;
  });

  it('sends only success when there is no error', () => {
    sendRenderComplete(true);

    expect(messageChannelMock).toHaveBeenCalledWith(
      JSON.stringify({ type: 'REPORT_RENDER_COMPLETE', data: { success: true } })
    );
  });

  it('keeps success=false without an error as a plain message', () => {
    sendRenderComplete(false);

    expect(messageChannelMock).toHaveBeenCalledWith(
      JSON.stringify({ type: 'REPORT_RENDER_COMPLETE', data: { success: false } })
    );
  });

  it('attaches the failure reason', () => {
    sendRenderComplete(false, { status: 404, message: 'Dashboard not found' });

    expect(messageChannelMock).toHaveBeenCalledWith(
      JSON.stringify({
        type: 'REPORT_RENDER_COMPLETE',
        data: { success: false, error: { status: 404, message: 'Dashboard not found' } },
      })
    );
  });

  it('does nothing when the page is not being captured', () => {
    delete (window as Record<string, unknown>).__grafanaImageRendererMessageChannel;

    expect(() => sendRenderComplete(false, { message: 'x' })).not.toThrow();
  });
});

describe('renderFailureFromError', () => {
  const fetchError = (overrides: Record<string, unknown>) => ({
    status: 500,
    statusText: '',
    data: {},
    config: { method: 'GET', url: 'api/dashboards/uid/abc', headers: { 'X-Grafana-Org-Id': 1 } },
    ...overrides,
  });

  it('uses the message the backend sent', () => {
    expect(renderFailureFromError(fetchError({ status: 403, data: { message: 'Access denied' } }))).toEqual({
      status: 403,
      message: 'Access denied',
    });
  });

  it('falls back to the status text', () => {
    expect(renderFailureFromError(fetchError({ status: 404, statusText: 'Not Found' }))).toEqual({
      status: 404,
      message: 'Not Found',
    });
  });

  it('describes a fetch error without any text by its status, and never serializes it', () => {
    const got = renderFailureFromError(fetchError({ status: 502, data: '<html>Bad Gateway</html>' }));

    expect(got).toEqual({ status: 502, message: 'The request failed with status 502' });
    expect(got.message).not.toContain('api/dashboards');
    expect(got.message).not.toContain('X-Grafana-Org-Id');
    expect(got.message).not.toContain('Bad Gateway');
  });

  it('uses the message of an Error and of a plain string', () => {
    expect(renderFailureFromError(new Error('Snapshot not found'))).toEqual({
      status: undefined,
      message: 'Snapshot not found',
    });
    expect(renderFailureFromError('boom')).toEqual({ status: undefined, message: 'boom' });
  });

  it('gives something readable when the error carries nothing', () => {
    expect(renderFailureFromError({ foo: 'bar' })).toEqual({ status: undefined, message: 'The page failed to load' });
    expect(renderFailureFromError(undefined)).toEqual({ status: undefined, message: 'The page failed to load' });
  });

  it('caps the length of the message', () => {
    expect(renderFailureFromError(new Error('a'.repeat(5000))).message).toHaveLength(200);
  });
});

import { describe, expect, it } from 'vitest';

import { createHostGuard } from './guard.ts';

const HOST_ENTRY = 'https://grafana.example/public/build/remoteEntry.js';

const guard = createHostGuard({
  hostName: 'grafana',
  allowedConsumers: ['grafanaEnterprise'],
  isHostEntry: (entry) => entry === HOST_ENTRY,
});

const resolve = (consumer: string, expose: string, remoteInfo = { name: 'grafana', entry: HOST_ENTRY }) =>
  guard.afterResolve({ id: `grafana/${expose}`, expose, remoteInfo, origin: { options: { name: consumer } } });

describe('host guard', () => {
  it('lets the allowed consumer load an expose', () => {
    expect(() => resolve('grafanaEnterprise', './app/core/services/context_srv')).not.toThrow();
  });

  it('blocks any other consumer', () => {
    expect(() => resolve('somePlugin', './app/core/services/context_srv')).toThrow(/somePlugin/);
    expect(() => guard.afterResolve({ expose: './app/x', remoteInfo: { name: 'grafana' } })).toThrow();
  });

  it('lets any consumer resolve "." so its container can initialise', () => {
    expect(() => resolve('somePlugin', '.')).not.toThrow();
  });

  it('blocks a consumer that registers the host under another alias', () => {
    // The container name is what the host publishes, so an alias changes neither it nor the URL.
    expect(() => resolve('somePlugin', './app/x', { name: 'alias', entry: HOST_ENTRY })).toThrow();
  });

  it('ignores remotes that are not this host', () => {
    expect(() =>
      resolve('somePlugin', './thing', { name: 'other', entry: 'https://other.example/remoteEntry.js' })
    ).not.toThrow();
  });

  it('does not block the host itself loading a remote', () => {
    const remote = { name: 'grafanaEnterprise', entry: 'https://grafana.example/enterprise/remoteEntry.js' };
    expect(() => resolve('grafana', './plugin', remote)).not.toThrow();
  });
});

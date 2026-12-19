import { HttpResponse, http } from 'msw';

import { OrgRole } from '@grafana/data';
import { config, invalidateAPIDiscovery } from '@grafana/runtime';
import { setAPIDiscoveryForTesting } from '@grafana/runtime/internal';
import { getAPIDiscoveryHandlers } from '@grafana/test-utils/handlers';

import { setupMswServer } from '../mockApi';

import { resolveRulesAPIVersion } from './rulesApiVersion';

const server = setupMswServer();

const RULES_API_GROUP = 'rules.alerting.grafana.app';

describe('resolveRulesAPIVersion', () => {
  it.each([
    { desc: 'prefers v1beta1 and also serves v0alpha1', versions: ['v1beta1', 'v0alpha1'], expected: 'v1beta1' },
    { desc: 'serves only v1beta1', versions: ['v1beta1'], expected: 'v1beta1' },
    { desc: 'serves only v0alpha1', versions: ['v0alpha1'], expected: 'v0alpha1' },
    { desc: 'prefers v0alpha1 and also serves v1beta1', versions: ['v0alpha1', 'v1beta1'], expected: 'v0alpha1' },
  ])('resolves to $expected when the server $desc', async ({ versions, expected }) => {
    setAPIDiscoveryForTesting([{ group: RULES_API_GROUP, versions, preferredVersion: versions[0] }]);

    expect(await resolveRulesAPIVersion()).toBe(expected);
  });

  it('falls back to v0alpha1 when the server does not serve the rules API group', async () => {
    setAPIDiscoveryForTesting([]);

    expect(await resolveRulesAPIVersion()).toBe('v0alpha1');
  });

  describe('when discovery asks the server', () => {
    const bootUser = config.bootData.user;

    beforeEach(() => {
      // Discovery only sends requests for a user session.
      config.bootData.user = { ...bootUser, orgRole: OrgRole.Viewer };
      invalidateAPIDiscovery();
    });

    afterEach(() => {
      config.bootData.user = bootUser;
    });

    it('falls back to v0alpha1 when discovery fails, and asks again on the next call', async () => {
      const unavailable = () => HttpResponse.json({ message: 'unavailable' }, { status: 503 });
      server.use(http.get('/apis', unavailable), http.get(`/apis/${RULES_API_GROUP}/`, unavailable));

      expect(await resolveRulesAPIVersion()).toBe('v0alpha1');

      server.use(...getAPIDiscoveryHandlers({ served: { [RULES_API_GROUP]: ['v1beta1', 'v0alpha1'] } }));

      expect(await resolveRulesAPIVersion()).toBe('v1beta1');
    });
  });
});

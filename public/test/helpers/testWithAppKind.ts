import { setAPIDiscoveryForTesting } from '@grafana/runtime/internal';
import { type MockAppKind } from '@grafana/test-utils/handlers';
import { MOCK_APP_KIND } from '@grafana/test-utils/unstable';
import { addKinds } from 'app/core/kinds/coreKinds';

/** Makes API discovery serve the API groups of these kinds alone, each at the kind's version. */
export const serveAppKindGroups = (...kinds: MockAppKind[]) => {
  setAPIDiscoveryForTesting(
    kinds.map(({ group, version }) => ({ group, versions: [version], preferredVersion: version }))
  );
};

/**
 * Adds the app kind the mock server serves (`MOCK_APP_KIND`) to the kind registry, as its plugin would, before the
 * tests of the file. An object of the kind has its page at `/a/test-things-app/things/<name>`, its icon is `cube`
 * and its label "Thing". The registry is the test file's own and takes no kind out again, so the kind stays for
 * every test of the file. API discovery serves the kind's group afresh before each test, so a test may change it.
 */
export const testWithAppKind = () => {
  beforeAll(() => {
    addKinds([
      {
        group: MOCK_APP_KIND.group,
        kind: MOCK_APP_KIND.kind,
        resource: MOCK_APP_KIND.resource,
        folderScoped: false,
        getLabel: () => 'Thing',
        getPluralLabel: () => 'Things',
        icon: 'cube',
        getRoute: (name) => `/a/test-things-app/things/${encodeURIComponent(name)}`,
      },
    ]);
  });

  beforeEach(() => {
    serveAppKindGroups(MOCK_APP_KIND);
  });
};

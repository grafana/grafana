import { render, screen } from '@testing-library/react';
import { getGrafanaContextMock } from 'test/mocks/getGrafanaContextMock';

import { OrgRole } from '@grafana/data';
import {
  config,
  locationService,
  setAppEvents,
  setPluginComponentHook,
  setPluginComponentsHook,
  setPluginFunctionsHook,
  setPluginLinksHook,
} from '@grafana/runtime';
import { getAppPluginMetas } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';

import { AppWrapper } from './AppWrapper';
import { appEvents } from './core/app_events';
import { usePluginComponent } from './features/plugins/extensions/usePluginComponent';
import { usePluginFunctions } from './features/plugins/extensions/usePluginFunctions';
import { usePluginLinks } from './features/plugins/extensions/usePluginLinks';
import { configureStore } from './store/configureStore';

jest.mock('@grafana/runtime/internal', () => ({
  ...jest.requireActual('@grafana/runtime/internal'),
  getAppPluginMetas: jest.fn(() => Promise.resolve([])),
}));

// setupTests stubs these, which would hide any request for the metas.
jest.mock('app/features/plugins/extensions/useLoadAppPlugins', () =>
  jest.requireActual('app/features/plugins/extensions/useLoadAppPlugins')
);
jest.mock('app/features/plugins/extensions/usePluginComponents', () =>
  jest.requireActual('app/features/plugins/extensions/usePluginComponents')
);

jest.mock('app/routes/routes', () => ({
  getAppRoutes: () => [{ path: '/login', chromeless: true, component: () => <div>Login page</div> }],
}));

configureStore();

describe('AppWrapper', () => {
  const bootUser = config.bootData.user;

  beforeAll(() => {
    // As app.ts does at startup.
    setAppEvents(appEvents);
    const { usePluginComponents } = jest.requireActual('app/features/plugins/extensions/usePluginComponents');
    setPluginLinksHook(usePluginLinks);
    setPluginComponentHook(usePluginComponent);
    setPluginComponentsHook(usePluginComponents);
    setPluginFunctionsHook(usePluginFunctions);
  });

  beforeEach(() => {
    jest.mocked(getAppPluginMetas).mockClear();
    // The page canvas is the extension point that used to request the metas on the login page.
    setTestFlags({ 'grafana.assistantPageCanvas': true });
    locationService.push('/login');
    // index.html's loading screen, which AppWrapper removes once ready.
    document.body.innerHTML = '<div class="preloader"></div>';
  });

  it('loads the app plugin metas for a signed-in user', async () => {
    config.bootData.user = { ...bootUser, orgRole: OrgRole.Viewer };
    render(<AppWrapper context={getGrafanaContextMock()} />);
    expect(await screen.findByText('Login page')).toBeInTheDocument();
    expect(getAppPluginMetas).toHaveBeenCalled();
  });

  it('does not load the app plugin metas for a signed-out visitor', async () => {
    config.bootData.user = { ...bootUser, orgRole: '' };
    render(<AppWrapper context={getGrafanaContextMock()} />);
    expect(await screen.findByText('Login page')).toBeInTheDocument();
    expect(getAppPluginMetas).not.toHaveBeenCalled();
  });
});

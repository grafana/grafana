import { config, reportExperimentView } from '@grafana/runtime';
import { setTestFlags } from '@grafana/test-utils/unstable';

import type * as NavExperiment from './navExperiment';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  reportExperimentView: jest.fn(),
}));

// The exposure guards live in module scope, so each test loads a fresh copy
function loadNavExperiment(): typeof NavExperiment {
  let loaded: typeof NavExperiment | undefined;
  jest.isolateModules(() => {
    loaded = jest.requireActual('./navExperiment');
  });
  return loaded!;
}

describe('navExperiment', () => {
  const originalNamespace = config.namespace;

  afterEach(() => {
    config.namespace = originalNamespace;
    setTestFlags({});
    jest.clearAllMocks();
  });

  describe('getNavExperimentPayload', () => {
    it('reports both nav flag values', () => {
      setTestFlags({ 'grafana.navigationInfoArchRefresh': true, 'grafana.navigationAdminSubNav': false });
      const { getNavExperimentPayload } = loadNavExperiment();

      expect(getNavExperimentPayload()).toMatchObject({ nav_info_arch_refresh: true, nav_admin_sub_nav: false });
    });

    it('adds the stack id on a Cloud stack namespace', () => {
      config.namespace = 'stacks-42';
      const { getNavExperimentPayload } = loadNavExperiment();

      expect(getNavExperimentPayload()).toMatchObject({ stack_id: 42 });
    });

    it.each(['default', 'stacks-', 'stacks-abc', 'org-1'])('leaves out the stack id for namespace %s', (namespace) => {
      config.namespace = namespace;
      const { getNavExperimentPayload } = loadNavExperiment();

      expect(getNavExperimentPayload()).not.toHaveProperty('stack_id');
    });

    it('adds the experiment variant once it is set', () => {
      const { getNavExperimentPayload, setNavExperimentVariant } = loadNavExperiment();
      expect(getNavExperimentPayload()).not.toHaveProperty('experiment_nav_customization');

      setNavExperimentVariant('treatment');

      expect(getNavExperimentPayload()).toMatchObject({ experiment_nav_customization: 'treatment' });
    });
  });

  describe('reportNavFlagExposuresOnce', () => {
    it('reports each flag with its arm', () => {
      const { reportNavFlagExposuresOnce } = loadNavExperiment();

      reportNavFlagExposuresOnce({ infoArchRefresh: true, adminSubNav: false });

      expect(reportExperimentView).toHaveBeenCalledTimes(2);
      expect(reportExperimentView).toHaveBeenCalledWith('navigationInfoArchRefresh', 'rollout', 'treatment');
      expect(reportExperimentView).toHaveBeenCalledWith('navigationAdminSubNav', 'rollout', 'control');
    });

    it('does not report a flag twice', () => {
      const { reportNavFlagExposuresOnce } = loadNavExperiment();

      reportNavFlagExposuresOnce({ infoArchRefresh: true, adminSubNav: true });
      reportNavFlagExposuresOnce({ infoArchRefresh: false, adminSubNav: false });

      expect(reportExperimentView).toHaveBeenCalledTimes(2);
    });
  });
});

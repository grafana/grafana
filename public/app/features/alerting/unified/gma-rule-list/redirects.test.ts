import { AppEvents } from '@grafana/data';
import { appEvents } from 'app/core/app_events';

jest.mock('../utils/datasource', () => ({
  getDataSourceByName: (name: string) => (name === 'prometheus' ? { uid: 'prom-uid' } : undefined),
}));

import { buildListRedirectUrl } from './redirects';

function params(url: string): URLSearchParams {
  return new URLSearchParams(url.split('?')[1] ?? '');
}

function path(url: string): string {
  return url.split('?')[0];
}

describe('buildListRedirectUrl — target page', () => {
  it('routes to alert rules by default', () => {
    expect(buildListRedirectUrl('')).toBe('/alerting/rules/alert');
  });

  it('routes to recording rules when ruleType=recording', () => {
    expect(path(buildListRedirectUrl('?ruleType=recording'))).toBe('/alerting/rules/recording');
  });

  it('routes to recording rules when search contains type:recording', () => {
    expect(path(buildListRedirectUrl('?search=type%3Arecording'))).toBe('/alerting/rules/recording');
  });

  it('strips the type: token from the forwarded search (route-scoped now)', () => {
    const url = buildListRedirectUrl('?search=type%3Arecording%20state%3Afiring');
    expect(params(url).get('search')).toBe('state:firing');
  });
});

describe('buildListRedirectUrl — legacy param migration', () => {
  it('forwards an already-compatible search as-is', () => {
    expect(params(buildListRedirectUrl('?search=state%3Afiring')).get('search')).toBe('state:firing');
  });

  it('converts dataSource name to datasource:{uid}', () => {
    expect(params(buildListRedirectUrl('?dataSource=prometheus')).get('search')).toBe('datasource:prom-uid');
  });

  it('drops dataSource when name does not resolve to a UID, and warns', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    expect(buildListRedirectUrl('?dataSource=unknown-ds')).toBe('/alerting/rules/alert');
    expect(emit).toHaveBeenCalledWith(
      expect.objectContaining({
        type: AppEvents.alertWarning.name,
        payload: [expect.stringContaining('unknown-ds')],
      })
    );
    emit.mockRestore();
  });

  it('converts alertState=firing to state:firing', () => {
    expect(params(buildListRedirectUrl('?alertState=firing')).get('search')).toBe('state:firing');
  });

  it('maps legacy alertState=alerting to state:firing', () => {
    expect(params(buildListRedirectUrl('?alertState=alerting')).get('search')).toBe('state:firing');
  });

  it('maps legacy alertState=inactive to state:normal', () => {
    expect(params(buildListRedirectUrl('?alertState=inactive')).get('search')).toBe('state:normal');
  });

  it('drops alertState with an unsupported value and warns', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    expect(buildListRedirectUrl('?alertState=bogus')).toBe('/alerting/rules/alert');
    expect(emit).toHaveBeenCalledWith(expect.objectContaining({ payload: [expect.stringContaining('bogus')] }));
    emit.mockRestore();
  });

  it('converts queryString label matchers to label: tokens', () => {
    const q = params(buildListRedirectUrl('?queryString={env%3D"prod"}')).get('search') ?? '';
    expect(q).toContain('label:env=prod');
  });

  it('handles each label operator', () => {
    expect(params(buildListRedirectUrl('?queryString={env%3D"prod"}')).get('search')).toContain('label:env=prod');
    expect(params(buildListRedirectUrl('?queryString={env!%3D"prod"}')).get('search')).toContain('label:env!=prod');
    expect(params(buildListRedirectUrl('?queryString={env%3D~"prod.*"}')).get('search')).toContain('label:env=~prod.*');
    expect(params(buildListRedirectUrl('?queryString={env!~"prod.*"}')).get('search')).toContain('label:env!~prod.*');
  });

  it('quotes label values containing whitespace', () => {
    const url = buildListRedirectUrl('?queryString={env%3D"prod%20us"}');
    expect(params(url).get('search')).toContain('label:env="prod us"');
  });

  it('drops the view param silently', () => {
    expect(buildListRedirectUrl('?view=groups')).toBe('/alerting/rules/alert');
  });

  it('combines legacy params with existing search tokens', () => {
    const q =
      params(buildListRedirectUrl('?search=health%3Aerror&alertState=firing&dataSource=prometheus')).get('search') ??
      '';
    expect(q).toContain('health:error');
    expect(q).toContain('state:firing');
    expect(q).toContain('datasource:prom-uid');
  });
});

describe('buildListRedirectUrl — unsupported search keys', () => {
  it('strips namespace: from the forwarded search and warns', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    const url = buildListRedirectUrl('?search=namespace%3Ainfra%20state%3Afiring');
    expect(params(url).get('search')).toBe('state:firing');
    expect(emit).toHaveBeenCalledWith(expect.objectContaining({ payload: [expect.stringContaining('namespace')] }));
    emit.mockRestore();
  });

  it('strips group: from the forwarded search', () => {
    const url = buildListRedirectUrl('?search=group%3Amy-group');
    expect(url).toBe('/alerting/rules/alert');
  });

  it('strips source: from the forwarded search', () => {
    const url = buildListRedirectUrl('?search=source%3Agrafana');
    expect(url).toBe('/alerting/rules/alert');
  });

  it('warns once with every dropped key named', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    buildListRedirectUrl('?search=namespace%3Ainfra%20group%3Amy-group');
    expect(emit).toHaveBeenCalledTimes(1);
    const payload = emit.mock.calls[0][0].payload[0] as string;
    expect(payload).toContain('namespace');
    expect(payload).toContain('group');
    emit.mockRestore();
  });

  it('does not warn when no filters were dropped', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    buildListRedirectUrl('?search=state%3Afiring&dataSource=prometheus&alertState=firing');
    expect(emit).not.toHaveBeenCalled();
    emit.mockRestore();
  });
});

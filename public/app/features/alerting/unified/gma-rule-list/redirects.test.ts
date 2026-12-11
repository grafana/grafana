import { AppEvents } from '@grafana/data';
import { appEvents } from 'app/core/app_events';

import { buildListRedirectUrl } from './redirects';

function params(url: string): URLSearchParams {
  return new URLSearchParams(url.split('?')[1] ?? '');
}

function path(url: string): string {
  return url.split('?')[0];
}

function searchOf(url: string): string {
  return params(url).get('search') ?? '';
}

// A previous test's failed assertion skips its inline mockRestore and leaks the spy into the next test.
afterEach(() => jest.restoreAllMocks());

const dsMap = new Map<string, string>([
  ['prometheus', 'prom-uid'],
  ['loki', 'loki-uid'],
  ['query metrics', 'queryMetrics-uid'],
]);

describe('buildListRedirectUrl — target page', () => {
  it('routes to alert rules by default', () => {
    expect(buildListRedirectUrl('', dsMap)).toBe('/alerting/rules/alert');
  });

  it('routes to recording rules when ruleType=recording', () => {
    expect(path(buildListRedirectUrl('?ruleType=recording', dsMap))).toBe('/alerting/rules/recording');
  });

  it('routes to recording rules when search contains type:recording', () => {
    expect(path(buildListRedirectUrl('?search=type%3Arecording', dsMap))).toBe('/alerting/rules/recording');
  });

  it('does not forward the type: token (route-scoped now)', () => {
    const url = buildListRedirectUrl('?search=type%3Arecording', dsMap);
    expect(searchOf(url)).not.toContain('type:');
  });
});

describe('buildListRedirectUrl — legacy param migration', () => {
  it('converts dataSource name to datasource:{uid}', () => {
    expect(searchOf(buildListRedirectUrl('?dataSource=prometheus', dsMap))).toBe('datasource:prom-uid');
  });

  it('passes a dataSource param through unchanged when its value is already a known UID', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    expect(searchOf(buildListRedirectUrl('?dataSource=prom-uid', dsMap))).toBe('datasource:prom-uid');
    expect(emit).not.toHaveBeenCalled();
  });

  it('drops dataSource when name does not resolve to a UID, and warns with the key only', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    expect(buildListRedirectUrl('?dataSource=unknown-ds', dsMap)).toBe('/alerting/rules/alert');
    const payload = emit.mock.calls[0]?.[0]?.payload?.[0] as string | undefined;
    expect(payload).toBeDefined();
    expect(payload).toContain('datasource');
    expect(payload).not.toContain('unknown-ds');
    emit.mockRestore();
  });

  it('converts alertState=firing to state:firing', () => {
    expect(searchOf(buildListRedirectUrl('?alertState=firing', dsMap))).toBe('state:firing');
  });

  it('maps legacy alertState=alerting to state:firing', () => {
    expect(searchOf(buildListRedirectUrl('?alertState=alerting', dsMap))).toBe('state:firing');
  });

  it('maps legacy alertState=inactive to state:normal', () => {
    expect(searchOf(buildListRedirectUrl('?alertState=inactive', dsMap))).toBe('state:normal');
  });

  it('drops alertState with an unsupported value and warns with the key only', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    expect(buildListRedirectUrl('?alertState=bogus', dsMap)).toBe('/alerting/rules/alert');
    const payload = emit.mock.calls[0]?.[0]?.payload?.[0] as string | undefined;
    expect(payload).toContain('alertState');
    expect(payload).not.toContain('bogus');
    emit.mockRestore();
  });

  it('converts queryString label matchers to label: tokens', () => {
    expect(searchOf(buildListRedirectUrl('?queryString={env%3D"prod"}', dsMap))).toContain('label:env=prod');
  });

  it('handles each label operator', () => {
    expect(searchOf(buildListRedirectUrl('?queryString={env%3D"prod"}', dsMap))).toContain('label:env=prod');
    expect(searchOf(buildListRedirectUrl('?queryString={env!%3D"prod"}', dsMap))).toContain('label:env!=prod');
    expect(searchOf(buildListRedirectUrl('?queryString={env%3D~"prod.*"}', dsMap))).toContain('label:env=~prod.*');
    expect(searchOf(buildListRedirectUrl('?queryString={env!~"prod.*"}', dsMap))).toContain('label:env!~prod.*');
  });

  it('quotes label values containing whitespace', () => {
    expect(searchOf(buildListRedirectUrl('?queryString={env%3D"prod%20us"}', dsMap))).toContain('label:"env=prod us"');
  });

  it('forwards view=list', () => {
    expect(params(buildListRedirectUrl('?view=list', dsMap)).get('view')).toBe('list');
  });

  it('drops view=groups silently', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    const url = buildListRedirectUrl('?view=groups', dsMap);
    expect(params(url).has('view')).toBe(false);
    expect(emit).not.toHaveBeenCalled();
    emit.mockRestore();
  });
});

describe('buildListRedirectUrl — search param migration', () => {
  it('forwards an already-compatible search as-is', () => {
    expect(searchOf(buildListRedirectUrl('?search=state%3Afiring', dsMap))).toBe('state:firing');
  });

  it('resolves datasource:<name> tokens in search to UIDs', () => {
    expect(searchOf(buildListRedirectUrl('?search=datasource%3Aprometheus', dsMap))).toBe('datasource:prom-uid');
  });

  it('passes a datasource:<uid> token through unchanged when the UID is known', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    expect(searchOf(buildListRedirectUrl('?search=datasource%3Aprom-uid', dsMap))).toBe('datasource:prom-uid');
    expect(emit).not.toHaveBeenCalled();
  });

  it('prefers name lookup over UID passthrough when a value matches both', () => {
    // dsA is NAMED 'collision'; dsB has UID 'collision'. The old URL writes names, so the token means dsA.
    const collisionMap = new Map<string, string>([
      ['collision', 'dsA-uid'],
      ['dsB-name', 'collision'],
    ]);
    expect(searchOf(buildListRedirectUrl('?search=datasource%3Acollision', collisionMap))).toBe('datasource:dsA-uid');
  });

  it('resolves a mix of names and known UIDs in search', () => {
    expect(searchOf(buildListRedirectUrl('?search=datasource%3Aprometheus%20datasource%3Aloki-uid', dsMap))).toBe(
      'datasource:prom-uid datasource:loki-uid'
    );
  });

  it('warns and drops a datasource:<name> token that does not resolve', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    const url = buildListRedirectUrl('?search=datasource%3Aunknown-ds', dsMap);
    expect(searchOf(url)).toBe('');
    const payload = emit.mock.calls[0]?.[0]?.payload?.[0] as string | undefined;
    expect(payload).toContain('datasource');
    expect(payload).not.toContain('unknown-ds');
    emit.mockRestore();
  });

  it('migrates namespace:X to folder:X', () => {
    expect(searchOf(buildListRedirectUrl('?search=namespace%3Ainfra', dsMap))).toBe('folder:infra');
  });

  it('drops source:grafana silently (redundant on a GMA-only page)', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    const url = buildListRedirectUrl('?search=source%3Agrafana', dsMap);
    expect(searchOf(url)).toBe('');
    expect(emit).not.toHaveBeenCalled();
    emit.mockRestore();
  });

  it('warns and drops source:datasource (no datasource-managed rules on this page)', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    const url = buildListRedirectUrl('?search=source%3Adatasource', dsMap);
    expect(searchOf(url)).toBe('');
    const payload = emit.mock.calls[0]?.[0]?.payload?.[0] as string | undefined;
    expect(payload).toContain('source');
    expect(payload).not.toContain('datasource');
    emit.mockRestore();
  });

  it('warns and drops group: tokens (no group filter on the new pages)', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    const url = buildListRedirectUrl('?search=group%3Amy-group', dsMap);
    expect(searchOf(url)).toBe('');
    const payload = emit.mock.calls[0]?.[0]?.payload?.[0] as string | undefined;
    expect(payload).toContain('group');
    expect(payload).not.toContain('my-group');
    emit.mockRestore();
  });

  it('combines search and legacy params', () => {
    const q = searchOf(buildListRedirectUrl('?search=health%3Aerror&alertState=firing&dataSource=prometheus', dsMap));
    expect(q).toContain('health:error');
    expect(q).toContain('state:firing');
    expect(q).toContain('datasource:prom-uid');
  });
});

describe('buildListRedirectUrl — search token wins over standalone param', () => {
  it('search state: wins over alertState param', () => {
    expect(searchOf(buildListRedirectUrl('?search=state%3Afiring&alertState=pending', dsMap))).toBe('state:firing');
  });

  it('search datasource: wins over dataSource param', () => {
    expect(searchOf(buildListRedirectUrl('?search=datasource%3Aloki&dataSource=prometheus', dsMap))).toBe(
      'datasource:loki-uid'
    );
  });

  it('search label: and queryString labels are both kept (labels are additive)', () => {
    const q = searchOf(buildListRedirectUrl('?search=label%3Aenv%3Dprod&queryString={team%3D"api"}', dsMap));
    expect(q).toContain('label:env=prod');
    expect(q).toContain('label:team=api');
  });
});

describe('buildListRedirectUrl — recording target drops alert-only filters', () => {
  it('drops state and warns', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    const url = buildListRedirectUrl('?ruleType=recording&alertState=firing', dsMap);
    expect(path(url)).toBe('/alerting/rules/recording');
    expect(searchOf(url)).not.toContain('state:');
    const payload = emit.mock.calls[0]?.[0]?.payload?.[0] as string | undefined;
    expect(payload).toContain('alertState');
    emit.mockRestore();
  });

  it('drops dashboard: from the search on recording', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    const url = buildListRedirectUrl('?ruleType=recording&search=dashboard%3Aabc', dsMap);
    expect(searchOf(url)).not.toContain('dashboard');
    expect(emit.mock.calls[0]?.[0]?.payload?.[0]).toContain('dashboard');
  });

  it('drops contactPoint: from the search on recording', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    const url = buildListRedirectUrl('?ruleType=recording&search=contactPoint%3Aon-call', dsMap);
    expect(searchOf(url)).not.toContain('contactPoint');
    expect(emit.mock.calls[0]?.[0]?.payload?.[0]).toContain('contactPoint');
  });

  it('drops policy: from the search on recording', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    const url = buildListRedirectUrl('?ruleType=recording&search=policy%3Ateam-a', dsMap);
    expect(searchOf(url)).not.toContain('policy');
    expect(emit.mock.calls[0]?.[0]?.payload?.[0]).toContain('policy');
  });

  it('keeps filters shared with the recording page (folder, label, datasource, health, plugins)', () => {
    const url = buildListRedirectUrl(
      '?ruleType=recording&search=folder%3Ainfra%20label%3Aenv%3Dprod%20datasource%3Aprometheus%20health%3Aerror%20plugins%3Ahide',
      dsMap
    );
    const q = searchOf(url);
    expect(q).toContain('folder:infra');
    expect(q).toContain('label:env=prod');
    expect(q).toContain('datasource:prom-uid');
    expect(q).toContain('health:error');
    expect(q).toContain('plugins:hide');
  });
});

describe('buildListRedirectUrl — warning toast', () => {
  it('fires a single toast listing every dropped key, with no values', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    buildListRedirectUrl('?search=group%3Amy-group%20source%3Adatasource&alertState=bogus&dataSource=unknown', dsMap);
    expect(emit).toHaveBeenCalledTimes(1);
    const payload = emit.mock.calls[0][0].payload[0] as string;
    expect(payload).toContain('group');
    expect(payload).toContain('source');
    expect(payload).toContain('alertState');
    expect(payload).toContain('datasource');
    // No user-supplied values in the toast.
    expect(payload).not.toContain('my-group');
    expect(payload).not.toContain('bogus');
    expect(payload).not.toContain('unknown');
    emit.mockRestore();
  });

  it('does not warn when every filter translated cleanly', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    buildListRedirectUrl('?search=state%3Afiring%20namespace%3Ainfra&dataSource=prometheus&alertState=pending', dsMap);
    expect(emit).not.toHaveBeenCalled();
    emit.mockRestore();
  });

  it('uses the alertWarning event type', () => {
    const emit = jest.spyOn(appEvents, 'publish').mockImplementation(() => {});
    buildListRedirectUrl('?search=group%3Afoo', dsMap);
    expect(emit).toHaveBeenCalledWith(expect.objectContaining({ type: AppEvents.alertWarning.name }));
    emit.mockRestore();
  });
});

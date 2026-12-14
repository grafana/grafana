import { buildListRedirectUrl } from './redirects';

type Result = ReturnType<typeof buildListRedirectUrl>;

function params(result: Result): URLSearchParams {
  return new URLSearchParams(result.url.split('?')[1] ?? '');
}

function path(result: Result): string {
  return result.url.split('?')[0];
}

function searchOf(result: Result): string {
  return params(result).get('search') ?? '';
}

const dsMap = new Map<string, string>([
  ['prometheus', 'prom-uid'],
  ['loki', 'loki-uid'],
  ['query metrics', 'queryMetrics-uid'],
]);

describe('buildListRedirectUrl — target page', () => {
  it('routes to alert rules by default', () => {
    expect(buildListRedirectUrl('', dsMap).url).toBe('/alerting/rules/alert');
  });

  it('routes to recording rules when ruleType=recording', () => {
    expect(path(buildListRedirectUrl('?ruleType=recording', dsMap))).toBe('/alerting/rules/recording');
  });

  it('routes to recording rules when search contains type:recording', () => {
    expect(path(buildListRedirectUrl('?search=type%3Arecording', dsMap))).toBe('/alerting/rules/recording');
  });

  it('does not forward the type: token (route-scoped now)', () => {
    // Whole-URL assertion locks the target as well as the absence of the token — a bare
    // `not.toContain('type:')` would pass for any URL on the wrong page.
    expect(buildListRedirectUrl('?search=type%3Arecording', dsMap).url).toBe('/alerting/rules/recording');
  });

  it('routes by the search type: token when ruleType= param disagrees (search wins)', () => {
    expect(buildListRedirectUrl('?ruleType=recording&search=type%3Aalerting', dsMap).url).toBe('/alerting/rules/alert');
    expect(buildListRedirectUrl('?ruleType=alerting&search=type%3Arecording', dsMap).url).toBe(
      '/alerting/rules/recording'
    );
  });
});

describe('buildListRedirectUrl — legacy param migration', () => {
  it('converts dataSource name to datasource:{uid}', () => {
    expect(searchOf(buildListRedirectUrl('?dataSource=prometheus', dsMap))).toBe('datasource:prom-uid');
  });

  it('passes a dataSource param through unchanged when its value is already a known UID', () => {
    const result = buildListRedirectUrl('?dataSource=prom-uid', dsMap);
    expect(searchOf(result)).toBe('datasource:prom-uid');
    expect(result.droppedKeys).toEqual([]);
  });

  it('drops dataSource when name does not resolve to a UID, and reports the key only', () => {
    const result = buildListRedirectUrl('?dataSource=unknown-ds', dsMap);
    expect(result.url).toBe('/alerting/rules/alert');
    expect(result.droppedKeys).toContain('datasource');
    // No user-supplied values leak out.
    expect(result.droppedKeys.join(' ')).not.toContain('unknown-ds');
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

  it('drops alertState with an unsupported value and reports the key only', () => {
    const result = buildListRedirectUrl('?alertState=bogus', dsMap);
    expect(result.url).toBe('/alerting/rules/alert');
    expect(result.droppedKeys).toContain('alertState');
    expect(result.droppedKeys.join(' ')).not.toContain('bogus');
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
    const result = buildListRedirectUrl('?view=groups', dsMap);
    expect(params(result).has('view')).toBe(false);
    expect(result.droppedKeys).toEqual([]);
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
    const result = buildListRedirectUrl('?search=datasource%3Aprom-uid', dsMap);
    expect(searchOf(result)).toBe('datasource:prom-uid');
    expect(result.droppedKeys).toEqual([]);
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

  it('reports datasource when a search token does not resolve', () => {
    const result = buildListRedirectUrl('?search=datasource%3Aunknown-ds', dsMap);
    expect(searchOf(result)).toBe('');
    expect(result.droppedKeys).toContain('datasource');
    expect(result.droppedKeys.join(' ')).not.toContain('unknown-ds');
  });

  it('migrates namespace:X to folder:X', () => {
    expect(searchOf(buildListRedirectUrl('?search=namespace%3Ainfra', dsMap))).toBe('folder:infra');
  });

  it('drops source:grafana silently (redundant on a GMA-only page)', () => {
    const result = buildListRedirectUrl('?search=source%3Agrafana', dsMap);
    expect(searchOf(result)).toBe('');
    expect(result.droppedKeys).toEqual([]);
  });

  it('reports source when source:datasource is used', () => {
    const result = buildListRedirectUrl('?search=source%3Adatasource', dsMap);
    expect(searchOf(result)).toBe('');
    expect(result.droppedKeys).toContain('source');
  });

  it('reports group when a group: token is used', () => {
    const result = buildListRedirectUrl('?search=group%3Amy-group', dsMap);
    expect(searchOf(result)).toBe('');
    expect(result.droppedKeys).toContain('group');
    expect(result.droppedKeys.join(' ')).not.toContain('my-group');
  });

  it('combines search and legacy params', () => {
    const q = searchOf(buildListRedirectUrl('?search=health%3Aerror&alertState=firing&dataSource=prometheus', dsMap));
    expect(q).toContain('health:error');
    expect(q).toContain('state:firing');
    expect(q).toContain('datasource:prom-uid');
  });
});

describe('buildListRedirectUrl — expression datasources', () => {
  it('drops a dataSource param pointing at the expression datasource (__expr__)', () => {
    // The expression datasource is included in `all: true` lists but the destination filter
    // explicitly rejects its UID. Forwarding it would land the user on an error page.
    const dsMapWithExpr = new Map([...dsMap, ['__expr__', '__expr__']]);
    const result = buildListRedirectUrl('?dataSource=__expr__', dsMapWithExpr);
    expect(searchOf(result)).toBe('');
    expect(result.droppedKeys).toContain('datasource');
  });

  it('drops a datasource:__expr__ search token by UID passthrough', () => {
    // Direct UID passthrough — map doesn't contain __expr__ as a name, but __expr__ matches the
    // UID shape so the UID branch would otherwise pass it through.
    const result = buildListRedirectUrl('?search=datasource%3A__expr__', dsMap);
    expect(searchOf(result)).toBe('');
    expect(result.droppedKeys).toContain('datasource');
  });

  it('drops the legacy expression UID -100 and __ml__ too', () => {
    expect(buildListRedirectUrl('?search=datasource%3A-100', dsMap).droppedKeys).toContain('datasource');
    expect(buildListRedirectUrl('?search=datasource%3A__ml__', dsMap).droppedKeys).toContain('datasource');
  });
});

describe('buildListRedirectUrl — refused characters', () => {
  it('drops title words with * or % and reports rule, keeping the rest', () => {
    // The new parser rejects wildcards in title text — forwarding them would show an error page.
    const result = buildListRedirectUrl('?search=cpu*%20disk-full%20load%25', dsMap);
    expect(searchOf(result)).toBe('disk-full');
    expect(result.droppedKeys).toContain('rule');
  });

  it('drops non-regex label values containing * and reports label, keeping other labels', () => {
    const result = buildListRedirectUrl('?search=label%3Aenv%3Dprod%20label%3Ateam%3D*', dsMap);
    expect(searchOf(result)).toContain('label:env=prod');
    expect(searchOf(result)).not.toContain('*');
    expect(result.droppedKeys).toContain('label');
  });

  it('keeps regex label values containing * (the new parser accepts wildcards in regex)', () => {
    const result = buildListRedirectUrl('?search=label%3Ateam%3D~api.*', dsMap);
    expect(searchOf(result)).toContain('label:team=~api.*');
    expect(result.droppedKeys).not.toContain('label');
  });

  it('drops a non-regex label whose value happens to contain =~ substring plus *', () => {
    // A key=value where the value literally contains both "=~" and "*" — the operator is `=`
    // (non-regex), so the destination parser still rejects the wildcard. Substring-sniffing
    // for `=~` would have treated this as regex and let it through.
    const result = buildListRedirectUrl('?queryString={path%3D"/api%3D~*"}', dsMap);
    expect(searchOf(result)).toBe('');
    expect(result.droppedKeys).toContain('label');
  });

  it('drops an "exists" label matcher with a wildcard in the key (team*)', () => {
    // No operator → parseMatcher throws → previous catch let it through, but the destination
    // reads it as an exists matcher and rejects `*` in the key.
    const result = buildListRedirectUrl('?search=label%3Ateam*', dsMap);
    expect(searchOf(result)).toBe('');
    expect(result.droppedKeys).toContain('label');
  });

  it('drops an "absent" label matcher with a wildcard in the key (!team*)', () => {
    const result = buildListRedirectUrl('?search=label%3A!team*', dsMap);
    expect(searchOf(result)).toBe('');
    expect(result.droppedKeys).toContain('label');
  });

  it('keeps a plain "exists" label matcher (no wildcard)', () => {
    const result = buildListRedirectUrl('?search=label%3Ateam', dsMap);
    expect(searchOf(result)).toContain('label:team');
    expect(result.droppedKeys).not.toContain('label');
  });

  it('drops queryString labels with wildcard values', () => {
    const result = buildListRedirectUrl('?queryString={team%3D"*"}', dsMap);
    expect(searchOf(result)).toBe('');
    expect(result.droppedKeys).toContain('label');
  });
});

describe('buildListRedirectUrl — search token wins over standalone param', () => {
  it('search state: wins over alertState param', () => {
    expect(searchOf(buildListRedirectUrl('?search=state%3Afiring&alertState=pending', dsMap))).toBe('state:firing');
  });

  it('search state:unknown (recognised by the old parser but not mappable) drops with a warning and does not fall through to the alertState param', () => {
    // The user expressed a state in the search — the new page has no equivalent for `unknown`.
    // Using the standalone alertState would silently substitute a different value.
    const result = buildListRedirectUrl('?search=state%3Aunknown&alertState=firing', dsMap);
    expect(searchOf(result)).toBe('');
    expect(result.droppedKeys).toContain('state');
    expect(result.droppedKeys).not.toContain('alertState');
  });

  it('search state:unknown with no alertState drops state with a warning', () => {
    const result = buildListRedirectUrl('?search=state%3Aunknown', dsMap);
    expect(searchOf(result)).toBe('');
    expect(result.droppedKeys).toContain('state');
  });

  it('search datasource: wins over dataSource param', () => {
    expect(searchOf(buildListRedirectUrl('?search=datasource%3Aloki&dataSource=prometheus', dsMap))).toBe(
      'datasource:loki-uid'
    );
  });

  it('search label: wins over queryString labels (queryString ignored when search has any label)', () => {
    // Matches the old list's behaviour: queryString labels apply only when the search had none.
    // Merging would quietly narrow results — e.g. a bookmark whose search labels were enough
    // suddenly requires extra matchers.
    const q = searchOf(buildListRedirectUrl('?search=label%3Aenv%3Dprod&queryString={team%3D"api"}', dsMap));
    expect(q).toContain('label:env=prod');
    expect(q).not.toContain('team=api');
  });

  it('queryString labels apply when the search has no label tokens', () => {
    const q = searchOf(buildListRedirectUrl('?search=state%3Afiring&queryString={team%3D"api"}', dsMap));
    expect(q).toContain('state:firing');
    expect(q).toContain('label:team=api');
  });
});

describe('buildListRedirectUrl — default policy filter', () => {
  it('drops policy:user-defined (the default policy) and reports policy', () => {
    // The new page marks the default policy as unavailable and sends no request, so forwarding it
    // would land the user on an empty error page. Drop with a warning instead.
    const result = buildListRedirectUrl('?search=policy%3Auser-defined', dsMap);
    expect(searchOf(result)).not.toContain('policy:');
    expect(result.droppedKeys).toContain('policy');
  });
});

describe('buildListRedirectUrl — recording target drops alert-only filters', () => {
  it('drops state and reports alertState', () => {
    const result = buildListRedirectUrl('?ruleType=recording&alertState=firing', dsMap);
    expect(path(result)).toBe('/alerting/rules/recording');
    expect(searchOf(result)).not.toContain('state:');
    expect(result.droppedKeys).toContain('alertState');
  });

  it('drops dashboard: from the search on recording', () => {
    const result = buildListRedirectUrl('?ruleType=recording&search=dashboard%3Aabc', dsMap);
    expect(searchOf(result)).not.toContain('dashboard');
    expect(result.droppedKeys).toContain('dashboard');
  });

  it('drops contactPoint: from the search on recording', () => {
    const result = buildListRedirectUrl('?ruleType=recording&search=contactPoint%3Aon-call', dsMap);
    expect(searchOf(result)).not.toContain('contactPoint');
    expect(result.droppedKeys).toContain('contactPoint');
  });

  it('drops policy: from the search on recording', () => {
    const result = buildListRedirectUrl('?ruleType=recording&search=policy%3Ateam-a', dsMap);
    expect(searchOf(result)).not.toContain('policy');
    expect(result.droppedKeys).toContain('policy');
  });

  it('keeps filters shared with the recording page (folder, label, datasource, health, plugins)', () => {
    const result = buildListRedirectUrl(
      '?ruleType=recording&search=folder%3Ainfra%20label%3Aenv%3Dprod%20datasource%3Aprometheus%20health%3Aerror%20plugins%3Ahide',
      dsMap
    );
    const q = searchOf(result);
    expect(q).toContain('folder:infra');
    expect(q).toContain('label:env=prod');
    expect(q).toContain('datasource:prom-uid');
    expect(q).toContain('health:error');
    expect(q).toContain('plugins:hide');
  });
});

describe('buildListRedirectUrl — preserveUnknownDatasources (datasource list errored)', () => {
  it('passes the dataSource param value through unchanged and does not drop', () => {
    const result = buildListRedirectUrl('?dataSource=prometheus', new Map(), { preserveUnknownDatasources: true });
    expect(searchOf(result)).toBe('datasource:prometheus');
    expect(result.droppedKeys).not.toContain('datasource');
  });

  it('passes datasource: search tokens through unchanged and does not drop', () => {
    const result = buildListRedirectUrl('?search=datasource%3Ateam-loki', new Map(), {
      preserveUnknownDatasources: true,
    });
    expect(searchOf(result)).toBe('datasource:team-loki');
    expect(result.droppedKeys).not.toContain('datasource');
  });

  it('drops a dataSource param value the destination parser would refuse (space in name)', () => {
    // Preserving `My Datasource` would land the user on an error page — the new filter only
    // accepts the UID shape. Drop it with a warning instead.
    const result = buildListRedirectUrl('?dataSource=My%20Datasource', new Map(), {
      preserveUnknownDatasources: true,
    });
    expect(searchOf(result)).toBe('');
    expect(result.droppedKeys).toContain('datasource');
  });

  it('drops a datasource: search token with punctuation that the destination parser would refuse', () => {
    const result = buildListRedirectUrl('?search=datasource%3A%22Team%20Loki%22', new Map(), {
      preserveUnknownDatasources: true,
    });
    expect(searchOf(result)).toBe('');
    expect(result.droppedKeys).toContain('datasource');
  });
});

describe('buildListRedirectUrl — droppedKeys reporting', () => {
  it('lists every dropped key once, in insertion order, with no values', () => {
    const result = buildListRedirectUrl(
      '?search=group%3Amy-group%20source%3Adatasource&alertState=bogus&dataSource=unknown',
      dsMap
    );
    expect(result.droppedKeys).toEqual(['datasource', 'alertState', 'source', 'group']);
  });

  it('returns an empty array when every filter translated cleanly', () => {
    const result = buildListRedirectUrl(
      '?search=state%3Afiring%20namespace%3Ainfra&dataSource=prometheus&alertState=pending',
      dsMap
    );
    expect(result.droppedKeys).toEqual([]);
  });

  it('deduplicates when the same key is dropped from multiple sources', () => {
    const result = buildListRedirectUrl('?search=datasource%3Aunknown-a%20datasource%3Aunknown-b', dsMap);
    expect(result.droppedKeys.filter((k) => k === 'datasource')).toHaveLength(1);
  });
});

import { classifyErrorAttributes, groupOTelAttributes } from './details';

describe('groupOTelAttributes', () => {
  const getKey = (item: { key: string }) => item.key;

  it('returns an empty list when there are no attributes', () => {
    expect(groupOTelAttributes([], getKey)).toEqual([]);
  });

  it('groups attributes by semantic namespace and sends unmatched keys to other', () => {
    const attributes = [
      { key: 'service.name', value: 'api' },
      { key: 'service.version', value: '1.0.0' },
      { key: 'k8s.namespace.name', value: 'default' },
      { key: 'k8s.pod.name', value: 'api-123' },
      { key: 'telemetry.sdk.language', value: 'go' },
      { key: 'custom.field', value: 'value' },
    ];

    const grouped = groupOTelAttributes(attributes, getKey);

    expect(grouped.map(({ category }) => category.id)).toEqual(['service', 'kubernetes', 'telemetry-sdk', 'other']);
    expect(grouped[0].items).toEqual([
      { key: 'service.name', value: 'api' },
      { key: 'service.version', value: '1.0.0' },
    ]);
    expect(grouped[1].items).toEqual([
      { key: 'k8s.namespace.name', value: 'default' },
      { key: 'k8s.pod.name', value: 'api-123' },
    ]);
    expect(grouped[2].items).toEqual([{ key: 'telemetry.sdk.language', value: 'go' }]);
    expect(grouped[3].items).toEqual([{ key: 'custom.field', value: 'value' }]);
  });

  it('matches underscore-prefixed attribute keys', () => {
    const grouped = groupOTelAttributes(
      [
        { key: 'service_name', value: 'api' },
        { key: 'k8s_pod_name', value: 'api-123' },
        { key: 'http_method', value: 'POST' },
      ],
      getKey
    );

    expect(grouped.map(({ category }) => category.id)).toEqual(['service', 'kubernetes', 'http']);
  });

  it('groups cloud provider attributes together', () => {
    const grouped = groupOTelAttributes(
      [
        { key: 'aws.region', value: 'us-east-1' },
        { key: 'gcp.project.id', value: 'project-1' },
        { key: 'azure.resource.group', value: 'rg-1' },
        { key: 'cloud.provider', value: 'aws' },
      ],
      getKey
    );

    expect(grouped).toHaveLength(1);
    expect(grouped[0].category.id).toBe('cloud');
    expect(grouped[0].items).toHaveLength(4);
  });

  it('groups google cloud attributes under Cloud, not Runtime', () => {
    const grouped = groupOTelAttributes(
      [
        { key: 'google.cloud.project', value: 'my-project' },
        { key: 'go.memory.used', value: '256' },
      ],
      getKey
    );

    expect(grouped.map(({ category }) => category.id)).toEqual(['runtime', 'cloud']);
    expect(grouped[0].items).toEqual([{ key: 'go.memory.used', value: '256' }]);
    expect(grouped[1].items).toEqual([{ key: 'google.cloud.project', value: 'my-project' }]);
  });

  it('orders categories by resource gravity, then remaining labels, with other last', () => {
    const grouped = groupOTelAttributes(
      [
        { key: 'custom.field', value: 'value' },
        { key: 'http.method', value: 'GET' },
        { key: 'telemetry.sdk.language', value: 'go' },
        { key: 'error.type', value: 'timeout' },
        { key: 'service.name', value: 'api' },
        { key: 'browser.name', value: 'Chrome' },
        { key: 'exception.message', value: 'failed' },
      ],
      getKey
    );

    expect(grouped.map(({ category }) => category.id)).toEqual([
      'frontend',
      'service',
      'telemetry-sdk',
      'error',
      'exception',
      'http',
      'other',
    ]);
  });

  it('does not treat a bare prefix as a match', () => {
    const grouped = groupOTelAttributes(
      [
        { key: 'service', value: 'api' },
        { key: 'httpx.method', value: 'GET' },
      ],
      getKey
    );

    expect(grouped.map(({ category }) => category.id)).toEqual(['other']);
    expect(grouped[0].items).toHaveLength(2);
  });

  it('reads FieldDef keys through the provided accessor', () => {
    const grouped = groupOTelAttributes(
      [
        { keys: ['db.system'], values: ['postgres'] },
        { keys: ['db.statement'], values: ['SELECT 1'] },
      ],
      (field) => field.keys[0] ?? ''
    );

    expect(grouped.map(({ category }) => category.id)).toEqual(['database']);
    expect(grouped[0].items).toHaveLength(2);
  });
});

describe('groupOTelAttributes with registry namespaces', () => {
  const getKey = (item: { key: string }) => item.key;
  const namespaces: Record<string, string | null | undefined> = {
    k8s_pod_name: 'k8s',
    k8s_namespace_name: 'k8s',
    gen_ai_system: 'gen_ai',
    http_method: 'http',
    custom_label: null,
  };
  const getNamespace = (key: string) => namespaces[key];

  it('names the category after the registry namespace and gives it a readable label', () => {
    const grouped = groupOTelAttributes(
      [{ key: 'gen_ai_system' }, { key: 'k8s_pod_name' }, { key: 'k8s_namespace_name' }],
      getKey,
      getNamespace
    );

    expect(grouped.map(({ category }) => [category.id, category.defaultLabel])).toEqual([
      ['gen_ai', 'Gen ai'],
      ['k8s', 'K8s'],
    ]);
    expect(grouped[1].items).toEqual([{ key: 'k8s_pod_name' }, { key: 'k8s_namespace_name' }]);
  });

  it('does not give registry categories a translation key', () => {
    const [group] = groupOTelAttributes([{ key: 'k8s_pod_name' }], getKey, getNamespace);

    expect(group.category.labelKey).toBeUndefined();
  });

  it('borrows the icon of the built-in category for the namespace and falls back to a tag', () => {
    const grouped = groupOTelAttributes([{ key: 'k8s_pod_name' }, { key: 'gen_ai_system' }], getKey, getNamespace);

    expect(grouped.map(({ category }) => [category.id, category.icon])).toEqual([
      ['gen_ai', 'tag-alt'],
      ['k8s', 'kubernetes'],
    ]);
  });

  it('sorts registry categories by label and puts attributes unknown to the registry last in other', () => {
    const grouped = groupOTelAttributes(
      [{ key: 'custom_label' }, { key: 'k8s_pod_name' }, { key: 'http_method' }, { key: 'gen_ai_system' }],
      getKey,
      getNamespace
    );

    expect(grouped.map(({ category }) => category.id)).toEqual(['gen_ai', 'http', 'k8s', 'other']);
    expect(grouped[3].items).toEqual([{ key: 'custom_label' }]);
  });

  it('does not guess a category from the prefix of an attribute the registry does not know', () => {
    const grouped = groupOTelAttributes([{ key: 'go_version' }], getKey, (key) => (key === 'go_version' ? null : 'go'));

    expect(grouped.map(({ category }) => category.id)).toEqual(['other']);
  });

  it('uses the built-in categories for attributes the registry has no answer for', () => {
    const grouped = groupOTelAttributes([{ key: 'k8s_pod_name' }, { key: 'service_name' }], getKey, () => undefined);

    expect(grouped.map(({ category }) => category.id)).toEqual(['service', 'kubernetes']);
    expect(grouped[0].category.labelKey).toBe('explore.span-detail.attribute-category.service');
  });

  it('lists built-in categories before registry categories when only some attributes were resolved', () => {
    const grouped = groupOTelAttributes(
      [{ key: 'gen_ai_system' }, { key: 'service_name' }],
      getKey,
      (key) => namespaces[key]
    );

    expect(grouped.map(({ category }) => category.id)).toEqual(['service', 'gen_ai']);
  });
});

describe('classifyErrorAttributes', () => {
  const getKey = (item: { key: string }) => item.key;

  it.each([
    'exception.stacktrace',
    'error.stack_trace',
    'statusStack',
    'status_stack',
    'status.stack',
    'err.stack',
    'error.stack',
    'exception.stack',
    'errorStack',
    'exceptionStack',
    'errStack',
  ])('classifies %s as a stacktrace', (key) => {
    const item = { key, value: 'at main' };

    expect(classifyErrorAttributes([item], getKey)).toEqual({
      messages: [],
      stacktraces: [item],
      other: [],
    });
  });

  it.each(['error', 'err', 'exception', 'errorMessage', 'exceptionMessage', 'err.message', 'errMessage'])(
    'classifies %s as an error message',
    (key) => {
      const item = { key, value: 'failed' };

      expect(classifyErrorAttributes([item], getKey)).toEqual({
        messages: [item],
        stacktraces: [],
        other: [],
      });
    }
  );

  it('classifies err.type with the other error attributes', () => {
    const item = { key: 'err.type', value: 'Error' };

    expect(classifyErrorAttributes([item], getKey)).toEqual({
      messages: [],
      stacktraces: [],
      other: [item],
    });
  });

  it.each(['code.stacktrace', 'code_stacktrace', 'codeStacktrace'])(
    'leaves the OTel source-location attribute %s out of the error groups',
    (key) => {
      const item = { key, value: 'Form.Call : CommonForm.Module.Refresh' };

      expect(classifyErrorAttributes([item], getKey)).toEqual({
        messages: [],
        stacktraces: [],
        other: [],
      });
    }
  );

  it.each(['tech_stack', 'techStack', 'full_stack', 'stack', 'addedInfo'])(
    'leaves %s out of the error groups',
    (key) => {
      const item = { key, value: 'value' };

      expect(classifyErrorAttributes([item], getKey)).toEqual({
        messages: [],
        stacktraces: [],
        other: [],
      });
    }
  );

  it('splits an error namespace into message, stacktrace, and other attributes', () => {
    const message = { key: 'error.message', value: 'failed' };
    const stack = { key: 'error.stack', value: 'at main' };
    const type = { key: 'error.type', value: 'timeout' };

    expect(classifyErrorAttributes([message, stack, type], getKey)).toEqual({
      messages: [message],
      stacktraces: [stack],
      other: [type],
    });
  });
});

import { type AnnotationQuery, AnnotationEventFieldSource } from '@grafana/data';
import { type AnnotationQueryKind } from '@grafana/schema/apis/dashboard.grafana.app/v2';

import { transformV1ToV2AnnotationQuery, transformV2ToV1AnnotationQuery } from './annotations';

describe('V1<->V2 annotation convertions', () => {
  describe('given an annotation with a description', () => {
    const withoutDescription: AnnotationQuery = {
      datasource: { type: 'prometheus', uid: 'prom-uid' },
      enable: true,
      hide: false,
      iconColor: 'red',
      name: 'Deploys',
    };
    const annotationDefinition: AnnotationQuery = {
      ...withoutDescription,
      description: 'Production deploys from the CD pipeline',
    };

    test('it is written to the typed field and to legacyOptions, and read back', () => {
      const resultV2 = transformV1ToV2AnnotationQuery(annotationDefinition, 'prometheus', 'prom-uid');

      expect(resultV2.spec).toMatchObject({
        description: 'Production deploys from the CD pipeline',
        legacyOptions: { description: 'Production deploys from the CD pipeline' },
      });
      expect(transformV2ToV1AnnotationQuery(resultV2)).toEqual(annotationDefinition);
    });

    test('adding, changing and removing it survives saving as v2 and loading back', () => {
      const saveAndLoad = (annotation: AnnotationQuery) => {
        const saved = transformV1ToV2AnnotationQuery(annotation, 'prometheus', 'prom-uid');
        return { saved, loaded: transformV2ToV1AnnotationQuery(saved) };
      };

      const added = saveAndLoad({ ...withoutDescription, description: 'First' });
      expect(added.saved.spec).toMatchObject({ description: 'First', legacyOptions: { description: 'First' } });
      expect(added.loaded.description).toBe('First');

      const changed = saveAndLoad({ ...added.loaded, description: 'Second' });
      expect(changed.saved.spec).toMatchObject({ description: 'Second', legacyOptions: { description: 'Second' } });
      expect(changed.loaded.description).toBe('Second');

      const removed = saveAndLoad({ ...changed.loaded, description: undefined });
      expect(removed.saved.spec).not.toHaveProperty('description');
      expect(removed.saved.spec).not.toHaveProperty('legacyOptions');
      expect(removed.loaded).toEqual(withoutDescription);
    });

    test('a cleared description adds no legacyOptions', () => {
      const resultV2 = transformV1ToV2AnnotationQuery({ ...withoutDescription, description: undefined }, 'prometheus');

      expect(resultV2.spec).not.toHaveProperty('legacyOptions');
      expect(resultV2.spec.name).toBe('Deploys');
    });

    test.each([
      { name: 'only in legacyOptions', spec: { legacyOptions: { description: 'legacy' } }, expected: 'legacy' },
      { name: 'only in the typed field', spec: { description: 'typed' }, expected: 'typed' },
      {
        name: 'in both, the typed field wins',
        spec: { description: 'typed', legacyOptions: { description: 'legacy' } },
        expected: 'typed',
      },
    ])('it is read from v2 when stored $name', ({ spec, expected }) => {
      const resultV2 = transformV1ToV2AnnotationQuery(withoutDescription, 'prometheus');
      const annotationV2: AnnotationQueryKind = { ...resultV2, spec: { ...resultV2.spec, ...spec } };

      expect(transformV2ToV1AnnotationQuery(annotationV2).description).toBe(expected);
    });
  });

  test('given grafana-built in annotations', () => {
    // test case
    const annotationDefinition: AnnotationQuery = {
      builtIn: 1,
      datasource: {
        type: 'grafana',
        uid: 'grafana',
      },
      enable: true,
      hide: false,
      iconColor: 'yellow',
      name: 'Annotations \u0026 Alerts',
      target: {
        // @ts-expect-error
        limit: 100,
        matchAny: false,
        tags: [],
        type: 'dashboard',
      },
      type: 'dashboard',
    };

    const expectedV2: AnnotationQueryKind = {
      kind: 'AnnotationQuery',
      spec: {
        builtIn: true,
        enable: true,
        hide: false,
        iconColor: 'yellow',
        name: 'Annotations \u0026 Alerts',
        query: {
          kind: 'DataQuery',
          group: 'grafana',
          version: 'v0',
          datasource: {
            name: 'grafana',
          },
          spec: {
            limit: 100,
            matchAny: false,
            tags: [],
            type: 'dashboard',
          },
        },
      },
    };

    const resultV2: AnnotationQueryKind = transformV1ToV2AnnotationQuery(annotationDefinition, 'grafana', 'grafana');

    expect(resultV2).toEqual(expectedV2);

    const resultV1: AnnotationQuery = transformV2ToV1AnnotationQuery(expectedV2);
    expect(resultV1).toEqual(annotationDefinition);
  });

  test('given annotations with datasource', () => {
    const annotationDefinition = {
      datasource: {
        type: 'grafana-testdata-datasource',
        uid: 'uid',
      },
      enable: true,
      hide: false,
      iconColor: 'blue',
      name: 'testdata-annos',
      target: {
        lines: 10,
        refId: 'Anno',
        scenarioId: 'annotations',
      },
    };

    const expectedV2: AnnotationQueryKind = {
      kind: 'AnnotationQuery',
      spec: {
        enable: true,
        hide: false,
        iconColor: 'blue',
        name: 'testdata-annos',
        query: {
          kind: 'DataQuery',
          group: 'grafana-testdata-datasource',
          version: 'v0',
          datasource: {
            name: 'uid',
          },
          spec: {
            lines: 10,
            refId: 'Anno',
            scenarioId: 'annotations',
          },
        },
      },
    };

    const resultV2: AnnotationQueryKind = transformV1ToV2AnnotationQuery(
      annotationDefinition,
      'grafana-testdata-datasource',
      'uid'
    );

    expect(resultV2).toEqual(expectedV2);

    const resultV1: AnnotationQuery = transformV2ToV1AnnotationQuery(expectedV2);
    expect(resultV1).toEqual(annotationDefinition);
  });

  test('given annotations with target', () => {
    const annotationDefinition = {
      datasource: {
        type: 'prometheus',
        uid: 'uid',
      },
      enable: true,
      hide: false,
      iconColor: 'yellow',
      name: 'prom-annos',
      target: {
        expr: '{action="add_client"}',
        interval: '',
        lines: 10,
        refId: 'Anno',
        scenarioId: 'annotations',
      },
    };

    const expectedV2: AnnotationQueryKind = {
      kind: 'AnnotationQuery',
      spec: {
        enable: true,
        hide: false,
        iconColor: 'yellow',
        name: 'prom-annos',
        query: {
          kind: 'DataQuery',
          group: 'prometheus',
          version: 'v0',
          datasource: {
            name: 'uid',
          },
          spec: {
            expr: '{action="add_client"}',
            interval: '',
            lines: 10,
            refId: 'Anno',
            scenarioId: 'annotations',
          },
        },
      },
    };

    const resultV2: AnnotationQueryKind = transformV1ToV2AnnotationQuery(annotationDefinition, 'prometheus', 'uid');
    expect(resultV2).toEqual(expectedV2);

    const resultV1: AnnotationQuery = transformV2ToV1AnnotationQuery(expectedV2);
    expect(resultV1).toEqual(annotationDefinition);
  });

  test('given annotations with non-schematised options / legacyOptions', () => {
    const annotationDefinition = {
      datasource: {
        type: 'elasticsearch',
        uid: 'uid',
      },
      enable: true,
      hide: false,
      iconColor: 'red',
      name: 'elastic - annos',
      tagsField: 'asd',
      target: {
        lines: 10,
        query: 'test query',
        refId: 'Anno',
        scenarioId: 'annotations',
      },
      textField: 'asd',
      timeEndField: 'asdas',
      timeField: 'asd',
    };

    const expectedV2: AnnotationQueryKind = {
      kind: 'AnnotationQuery',
      spec: {
        enable: true,
        hide: false,
        iconColor: 'red',
        name: 'elastic - annos',
        query: {
          kind: 'DataQuery',
          group: 'elasticsearch',
          version: 'v0',
          datasource: {
            name: 'uid',
          },
          spec: {
            lines: 10,
            query: 'test query',
            refId: 'Anno',
            scenarioId: 'annotations',
          },
        },
        legacyOptions: {
          tagsField: 'asd',
          textField: 'asd',
          timeEndField: 'asdas',
          timeField: 'asd',
        },
      },
    };

    const resultV2: AnnotationQueryKind = transformV1ToV2AnnotationQuery(annotationDefinition, 'elasticsearch', 'uid');
    expect(resultV2).toEqual(expectedV2);

    const resultV1: AnnotationQuery = transformV2ToV1AnnotationQuery(expectedV2);
    expect(resultV1).toEqual(annotationDefinition);
  });

  test('given annotations with mappings', () => {
    const annotationDefinition: AnnotationQuery = {
      datasource: {
        type: 'prometheus',
        uid: 'uid',
      },
      enable: true,
      hide: false,
      iconColor: 'red',
      name: 'prom-annos',
      target: {
        // @ts-expect-error
        expr: '{action="add_client"}',
        refId: 'Anno',
      },
      mappings: {
        title: {
          source: AnnotationEventFieldSource.Field,
          value: 'service',
        },
        text: {
          source: AnnotationEventFieldSource.Text,
          value: 'constant text',
        },
        tags: {
          source: AnnotationEventFieldSource.Field,
          value: 'labels',
          regex: '/(.*)/',
        },
      },
    };

    const expectedV2: AnnotationQueryKind = {
      kind: 'AnnotationQuery',
      spec: {
        enable: true,
        hide: false,
        iconColor: 'red',
        name: 'prom-annos',
        query: {
          kind: 'DataQuery',
          group: 'prometheus',
          version: 'v0',
          datasource: {
            name: 'uid',
          },
          spec: {
            expr: '{action="add_client"}',
            refId: 'Anno',
          },
        },
        mappings: {
          title: {
            source: 'field',
            value: 'service',
          },
          text: {
            source: 'text',
            value: 'constant text',
          },
          tags: {
            source: 'field',
            value: 'labels',
            regex: '/(.*)/',
          },
        },
      },
    };

    const resultV2: AnnotationQueryKind = transformV1ToV2AnnotationQuery(annotationDefinition, 'prometheus', 'uid');
    expect(resultV2).toEqual(expectedV2);

    const resultV1: AnnotationQuery = transformV2ToV1AnnotationQuery(expectedV2);
    expect(resultV1).toEqual(annotationDefinition);
  });

  test('given annotations with mappings and legacyOptions', () => {
    const annotationDefinition: AnnotationQuery = {
      datasource: {
        type: 'elasticsearch',
        uid: 'uid',
      },
      enable: true,
      hide: false,
      iconColor: 'red',
      name: 'elastic-annos',
      target: {
        // @ts-expect-error
        query: 'test query',
        refId: 'Anno',
      },
      mappings: {
        title: {
          source: AnnotationEventFieldSource.Field,
          value: 'service',
        },
      },
      // These should go to legacyOptions
      tagsField: 'asd',
      textField: 'asd',
    };

    const expectedV2: AnnotationQueryKind = {
      kind: 'AnnotationQuery',
      spec: {
        enable: true,
        hide: false,
        iconColor: 'red',
        name: 'elastic-annos',
        query: {
          kind: 'DataQuery',
          group: 'elasticsearch',
          version: 'v0',
          datasource: {
            name: 'uid',
          },
          spec: {
            query: 'test query',
            refId: 'Anno',
          },
        },
        mappings: {
          title: {
            source: 'field',
            value: 'service',
          },
        },
        legacyOptions: {
          tagsField: 'asd',
          textField: 'asd',
        },
      },
    };

    const resultV2: AnnotationQueryKind = transformV1ToV2AnnotationQuery(annotationDefinition, 'elasticsearch', 'uid');
    expect(resultV2).toEqual(expectedV2);

    const resultV1: AnnotationQuery = transformV2ToV1AnnotationQuery(expectedV2);
    expect(resultV1).toEqual(annotationDefinition);
  });
});

import { apps } from '../test-fixtures/config.apps';
import { myOrgTestAppMeta, v0alpha1Response } from '../test-fixtures/v0alpha1Response';

import { v0alpha1AppMapper } from './v0alpha1AppMapper';

const PLUGIN_IDS = v0alpha1Response.items
  .filter((i) => i.spec.pluginJson.type === 'app')
  .map((i) => ({ pluginId: i.spec.pluginJson.id }));

describe('v0alpha1AppMapper', () => {
  it('preserves declared skills in app metadata', () => {
    const meta = {
      ...myOrgTestAppMeta,
      spec: {
        ...myOrgTestAppMeta.spec,
        pluginJson: {
          ...myOrgTestAppMeta.spec.pluginJson,
          extensions: {
            skills: { 'investigate-errors': { path: 'skills/investigate-errors/SKILL.md' } },
          },
        },
      },
    };

    const result = v0alpha1AppMapper({ ...v0alpha1Response, items: [meta] });

    expect(result[meta.spec.pluginJson.id].extensions.skills).toEqual({
      'investigate-errors': { path: 'skills/investigate-errors/SKILL.md' },
    });
  });

  it('carries the settings hub placement from plugin.json', () => {
    const settings = {
      group: 'ai',
      title: 'Test',
      form: true,
      sections: [{ id: 'customize', title: 'Customize' }],
      pages: [
        { id: 'rules', title: 'Rules', path: '/a/myorg-test-app/rules', section: 'customize', actions: ['a:read'] },
        {
          id: 'behavior',
          title: 'Behavior',
          resource: { group: 'myorg-test-app', version: 'v0alpha1', resource: 'app', name: 'instance' },
          role: 'Admin' as const,
          env: 'cloud' as const,
        },
      ],
    };
    const meta = {
      ...myOrgTestAppMeta,
      spec: { ...myOrgTestAppMeta.spec, pluginJson: { ...myOrgTestAppMeta.spec.pluginJson, settings } },
    };

    const result = v0alpha1AppMapper({ ...v0alpha1Response, items: [meta] });

    expect(result[meta.spec.pluginJson.id].settings).toEqual(settings);
  });

  it('leaves settings out for an app that declares none', () => {
    const result = v0alpha1AppMapper({ ...v0alpha1Response, items: [myOrgTestAppMeta] });

    expect(result[myOrgTestAppMeta.spec.pluginJson.id].settings).toBeUndefined();
  });

  describe.each(PLUGIN_IDS)('when called for pluginId:$pluginId', ({ pluginId }) => {
    it('should map id property correctly', () => {
      const result = v0alpha1AppMapper(v0alpha1Response);

      expect(result[pluginId].id).toEqual(apps[pluginId].id);
    });

    it('should map path property correctly', () => {
      const result = v0alpha1AppMapper(v0alpha1Response);

      expect(result[pluginId].path).toEqual(apps[pluginId].path);
    });

    it('should map version property correctly', () => {
      const result = v0alpha1AppMapper(v0alpha1Response);

      expect(result[pluginId].version).toEqual(apps[pluginId].version);
    });

    it('should map preload property correctly', () => {
      const result = v0alpha1AppMapper(v0alpha1Response);

      expect(result[pluginId].preload).toEqual(apps[pluginId].preload);
    });

    it('should map angular property correctly', () => {
      const result = v0alpha1AppMapper(v0alpha1Response);

      expect(result[pluginId].angular).toEqual({ detected: false });
    });

    it('should map loadingStrategy property correctly', () => {
      const result = v0alpha1AppMapper(v0alpha1Response);

      expect(result[pluginId].loadingStrategy).toEqual(apps[pluginId].loadingStrategy);
    });

    it('should map dependencies property correctly', () => {
      const result = v0alpha1AppMapper(v0alpha1Response);

      expect(result[pluginId].dependencies).toEqual(apps[pluginId].dependencies);
    });

    it('should map extensions property correctly', () => {
      const result = v0alpha1AppMapper(v0alpha1Response);

      expect(result[pluginId].extensions.addedComponents).toEqual(apps[pluginId].extensions.addedComponents);
      expect(result[pluginId].extensions.addedFunctions).toEqual(apps[pluginId].extensions.addedFunctions);
      expect(result[pluginId].extensions.addedLinks).toEqual(apps[pluginId].extensions.addedLinks);
      expect(result[pluginId].extensions.exposedComponents).toEqual(apps[pluginId].extensions.exposedComponents);
      expect(result[pluginId].extensions.extensionPoints).toEqual(apps[pluginId].extensions.extensionPoints);
    });

    it('should map moduleHash property correctly', () => {
      const result = v0alpha1AppMapper(v0alpha1Response);

      expect(result[pluginId].moduleHash).toEqual(apps[pluginId].moduleHash);
    });

    it('should map buildMode property correctly', () => {
      const result = v0alpha1AppMapper(v0alpha1Response);

      expect(result[pluginId].buildMode).toEqual(apps[pluginId].buildMode);
    });
  });

  it('should only map specs with type app', () => {
    const result = v0alpha1AppMapper(v0alpha1Response);

    expect(v0alpha1Response.items).toHaveLength(37);
    expect(Object.keys(result)).toHaveLength(4);
    expect(Object.keys(result)).toEqual(Object.keys(apps));
  });

  it('should skip a meta it cannot map and keep its siblings', () => {
    const logWarning = jest.spyOn(console, 'warn').mockImplementation(() => {});
    const malformed = structuredClone(v0alpha1Response);
    const app = malformed.items.find((item) => item.spec.pluginJson.type === 'app')!;
    // specMapper reads info.logos, so dropping info is enough to make it throw
    // eslint-disable-next-line @typescript-eslint/consistent-type-assertions
    app.spec.pluginJson.info = undefined as unknown as typeof app.spec.pluginJson.info;

    const result = v0alpha1AppMapper(malformed);

    expect(Object.keys(result)).toHaveLength(Object.keys(apps).length - 1);
    expect(result[app.spec.pluginJson.id]).toBeUndefined();
    logWarning.mockRestore();
  });
});

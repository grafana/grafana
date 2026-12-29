import { PanelPlugin } from '../panel/PanelPlugin';

import { throwIfAngular } from './throwIfAngular';

describe('throwIfAngular', () => {
  it('should throw if angular panel', () => {
    const underTest = new PanelPlugin(null);
    // @ts-expect-error
    underTest.angularPanelCtrl = {};
    expect(() => throwIfAngular(underTest)).toThrow('Angular plugins are not supported');
  });

  it('should throw if angular module', () => {
    const underTest: System.Module = { PanelCtrl: {} };
    expect(() => throwIfAngular(underTest)).toThrow('Angular plugins are not supported');
  });

  it('should throw if angular module', () => {
    const underTest: System.Module = { ConfigCtrl: {} };
    expect(() => throwIfAngular(underTest)).toThrow('Angular plugins are not supported');
  });

  it('should not throw if not angular panel', () => {
    const underTest = new PanelPlugin(null);
    expect(() => throwIfAngular(underTest)).not.toThrow();
  });

  it('should not throw if not angular module', () => {
    const underTest: System.Module = {};
    expect(() => throwIfAngular(underTest)).not.toThrow();
  });
});

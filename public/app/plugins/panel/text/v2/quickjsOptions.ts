import { type Options } from '../panelcfg.gen';

export interface QuickJSOptions extends Options {
  customCSS?: string;
  beforeRender?: string;
}

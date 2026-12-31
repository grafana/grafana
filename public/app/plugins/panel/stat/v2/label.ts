import { BigValueTextMode } from '@grafana/schema';

import { type StatV2Options } from './types';

export const DEFAULT_SHOW_LABEL = true;

const HIDDEN_LABEL_TEXT_MODES = new Set(['value', 'none']);

export function mapLegacyTextMode(textMode: string | undefined): boolean {
  return !(textMode && HIDDEN_LABEL_TEXT_MODES.has(textMode));
}

function resolveShowLabel(options: Partial<Pick<StatV2Options, 'showLabel' | 'textMode'>>): boolean {
  return options.showLabel ?? mapLegacyTextMode(options.textMode);
}

export function isColorOnly(options: Partial<Pick<StatV2Options, 'showLabel' | 'showValue' | 'textMode'>>): boolean {
  return options.textMode === BigValueTextMode.None && !options.showValue && !resolveShowLabel(options);
}

export function isNameOnly(options: Partial<Pick<StatV2Options, 'showLabel' | 'showValue' | 'textMode'>>): boolean {
  return options.textMode === BigValueTextMode.Name && !options.showValue && resolveShowLabel(options);
}

export function resolveLabel(
  options: Partial<Pick<StatV2Options, 'showLabel' | 'textMode' | 'labelText'>>,
  dataName: string | undefined,
  replaceVariables: (value: string) => string
): string | undefined {
  if (!resolveShowLabel(options)) {
    return undefined;
  }
  const custom = options.labelText?.trim();
  return custom ? replaceVariables(custom) : dataName;
}

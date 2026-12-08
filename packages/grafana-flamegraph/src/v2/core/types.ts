import { type GrafanaTheme2 } from '@grafana/data';

import { type GetExtraContextMenuButtonsFunction } from '../../FlameGraph/FlameGraphContextMenu';
import { type ColorScheme, type ColorSchemeDiff, type SymbolLabel, type TextAlign } from '../../types';

import { type ProfileNavigation } from './navigation';
import { type Profile } from './profile';

export { ColorScheme, ColorSchemeDiff } from '../../types';
export type { SymbolLabel, TextAlign } from '../../types';

export type ProfileView = 'flameGraph' | 'topTable' | 'callTree' | 'treeMap';

export type ContextMenuExtension = GetExtraContextMenuButtonsFunction;

export interface ProfileLayout {
  mode: 'single' | 'split';
  direction?: 'horizontal' | 'vertical';
  views: ProfileView[];
}

export type ProfileInteraction =
  | { type: 'symbolSelected'; view: ProfileView; label: string }
  | { type: 'sortChanged'; view: ProfileView; sort: string }
  | { type: 'textAlignChanged'; align: TextAlign }
  | { type: 'symbolLabelChanged'; symbolLabel: SymbolLabel }
  | { type: 'colorSchemeChanged'; scheme: ColorScheme | ColorSchemeDiff }
  | { type: 'sandwichOpened'; label: string }
  | { type: 'focusChanged'; label: string | undefined }
  | { type: 'layoutChanged'; layout: ProfileLayout };

export interface VisualizationProps {
  profile: Profile;
  navigation?: ProfileNavigation;
  onInteraction?: (event: ProfileInteraction) => void;
  theme?: GrafanaTheme2;
  className?: string;
}

export interface TableNGFlags {
  refresh?: boolean;
  autoColumnWidths?: boolean;
}

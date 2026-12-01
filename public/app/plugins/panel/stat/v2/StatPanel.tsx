import { isNumber } from 'lodash';
import { memo, useCallback, type JSX } from 'react';

import {
  type DisplayValueAlignmentFactors,
  type FieldDisplay,
  FieldType,
  getDisplayValueAlignmentFactors,
  getFieldDisplayValues,
  type NumericRange,
  type PanelProps,
} from '@grafana/data';
import { findNumericFieldMinMax } from '@grafana/data/internal';
import { BigValueGraphMode } from '@grafana/schema';
import { DataLinksContextMenu, useTheme2 } from '@grafana/ui';
import { type DataLinksContextMenuApi } from '@grafana/ui/internal';

import { VizRepeater, type VizRepeaterRenderValueProps } from './VizRepeater/VizRepeater';
import { ComparisonBadge } from './comparison/ComparisonBadge';
import { getComparisonContent, resolveComparison } from './comparison/comparison';
import { getComparisonColor, getComparisonLabels } from './comparison/comparisonLabels';
import { getComparisonInput } from './comparison/getComparisonInput';

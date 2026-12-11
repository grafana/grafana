// Copyright (c) 2018 Uber Technologies, Inc.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

import { css } from '@emotion/css';
import { memo, type Dispatch, type SetStateAction } from 'react';

import { type GrafanaTheme2, type TraceSearchProps } from '@grafana/data';
import { t } from '@grafana/i18n';
import { InlineSwitch, useStyles2 } from '@grafana/ui';

import { type Trace } from '../../types/trace';

import NextPrevResult from './NextPrevResult';

type TracePageSearchBarProps = {
  trace: Trace;
  search: TraceSearchProps;
  spanFilterMatches: Set<string> | undefined;
  setShowSpanFilterMatchesOnly: (showMatchesOnly: boolean) => void;
  focusedSpanIndexForSearch: number;
  setFocusedSpanIndexForSearch: Dispatch<SetStateAction<number>>;
  setFocusedSpanIdForSearch: (spanID: string) => void;
  datasourceType: string;
  showSpanFilters: boolean;
  clockSkewAdjustmentAvailable?: boolean;
  clockSkewAdjustmentEnabled?: boolean;
  onClockSkewAdjustmentChange?: (enabled: boolean) => void;
};

export default memo(function TracePageSearchBar(props: TracePageSearchBarProps) {
  const {
    trace,
    search,
    spanFilterMatches,
    setShowSpanFilterMatchesOnly,
    focusedSpanIndexForSearch,
    setFocusedSpanIndexForSearch,
    setFocusedSpanIdForSearch,
    datasourceType,
    showSpanFilters,
    clockSkewAdjustmentAvailable = false,
    clockSkewAdjustmentEnabled = false,
    onClockSkewAdjustmentChange,
  } = props;
  const styles = useStyles2(getStyles);
  const switchProps = { showLabel: true, className: styles.switch };

  return (
    <div className={styles.controls}>
      <NextPrevResult
        trace={trace}
        spanFilterMatches={spanFilterMatches}
        setFocusedSpanIdForSearch={setFocusedSpanIdForSearch}
        focusedSpanIndexForSearch={focusedSpanIndexForSearch}
        setFocusedSpanIndexForSearch={setFocusedSpanIndexForSearch}
        datasourceType={datasourceType}
        showSpanFilters={showSpanFilters}
      />
      <InlineSwitch
        {...switchProps}
        value={!search.matchesOnly}
        label={t('explore.show-all-spans', 'Show all spans')}
        disabled={!spanFilterMatches?.size}
        onChange={(e) => {
          setShowSpanFilterMatchesOnly(!search.matchesOnly);
        }}
      />
      {clockSkewAdjustmentAvailable && (
        <InlineSwitch
          {...switchProps}
          value={clockSkewAdjustmentEnabled}
          label={t('explore.trace-page-header.adjust-clock-skew', 'Adjust clock skew')}
          onChange={(event) => onClockSkewAdjustmentChange?.(event.currentTarget.checked)}
        />
      )}
    </div>
  );
});

const getStyles = (theme: GrafanaTheme2) => {
  return {
    controls: css({
      display: 'flex',
      alignItems: 'center',
      gap: theme.spacing(1),
    }),
    switch: css({
      flexDirection: 'row-reverse',
      gap: theme.spacing(0.5),

      label: {
        padding: 0,
        fontSize: theme.typography.bodySmall.fontSize,
      },
    }),
    clearMatchesButton: css({
      color: theme.colors.text.primary,
      fontSize: theme.typography.bodySmall.fontSize,
      fontWeight: theme.typography.fontWeightMedium,
    }),
  };
};

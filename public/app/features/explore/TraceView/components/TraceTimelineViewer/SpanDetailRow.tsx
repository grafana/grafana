// Copyright (c) 2017 Uber Technologies, Inc.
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
import React from 'react';

import { type CoreApp, type GrafanaTheme2, type LinkModel, type TimeRange, type TraceLog } from '@grafana/data';
import { type TraceToProfilesOptions } from '@grafana/o11y-ds-frontend';
import { type TimeZone } from '@grafana/schema';
import { stylesFactory, useStyles2 } from '@grafana/ui';

import { type SpanLinkFunc } from '../types/links';
import { type TraceSpan, type TraceSpanReference } from '../types/trace';
import { type UnpruneTarget } from '../utils/summary-span';

import SpanDetail, { type TraceFlameGraphs } from './SpanDetail';
import type DetailState from './SpanDetail/DetailState';
import SpanTreeOffset from './SpanTreeOffset';
import TimelineRow from './TimelineRow';

const getStyles = stylesFactory((theme: GrafanaTheme2) => {
  return {
    expandedAccent: css({
      cursor: 'pointer',
      height: '100%',
      overflow: 'hidden',
      position: 'absolute',
      width: '100%',
      '&::before': {
        borderLeft: '1px solid',
        pointerEvents: 'none',
        width: '1000px',
      },
      '&::after': {
        borderRight: '1000px solid',
        borderColor: 'inherit',
        cursor: 'pointer',
        opacity: 0.2,
      },

      /* border-color inherit must come AFTER other border declarations for accent */
      '&::before, &::after': {
        borderColor: 'inherit',
        content: '" "',
        position: 'absolute',
        height: '100%',
      },

      '&:hover::after': {
        opacity: 0.35,
      },
    }),
    infoWrapper: css({
      label: 'infoWrapper',
      padding: '0.75rem',
    }),
    cell: css({
      label: 'cell',
      display: 'flex !important',
      width: '100% !important',
    }),
    indentSpacer: css({
      label: 'indentSpacer',
      flex: 'none',
      display: 'flex',
      alignItems: 'stretch',
    }),
    detailWrapper: css({
      label: 'detailWrapper',
      flex: '1',
      minWidth: 0,
      backgroundColor: theme.flags.visualDesignRefresh
        ? theme.colors.background.primary
        : theme.colors.background.canvas,
      border: `1px solid ${theme.colors.border.weak}`,
    }),
  };
});

export type SpanDetailRowProps = {
  color: string;
  columnDivision: number;
  detailState: DetailState;
  onDetailToggled: (spanID: string) => void;
  logItemToggle: (spanID: string, log: TraceLog) => void;
  logsToggle: (spanID: string) => void;
  processToggle: (spanID: string) => void;
  referenceItemToggle: (spanID: string, reference: TraceSpanReference) => void;
  referencesToggle: (spanID: string) => void;
  warningsToggle: (spanID: string) => void;
  stackTracesToggle: (spanID: string) => void;
  span: TraceSpan;
  traceToProfilesOptions?: TraceToProfilesOptions;
  timeZone: TimeZone;
  tagsToggle: (spanID: string) => void;
  summaryAttributesToggle: (spanID: string) => void;
  traceStartTime: number;
  traceDuration: number;
  traceName: string;
  hoverIndentGuideIds: Set<string>;
  addHoverIndentGuideId: (spanID: string) => void;
  removeHoverIndentGuideId: (spanID: string) => void;
  createSpanLink?: SpanLinkFunc;
  focusedSpanId?: string;
  createFocusSpanLink: (traceId: string, spanId: string) => LinkModel;
  onUnprune?: (target: UnpruneTarget) => void;
  datasourceType: string;
  datasourceUid: string;
  visibleSpanIds: string[];
  traceFlameGraphs: TraceFlameGraphs;
  setTraceFlameGraphs: (flameGraphs: TraceFlameGraphs) => void;
  setRedrawListView: (redraw: {}) => void;
  timeRange: TimeRange;
  app: CoreApp | string;
};

const UnthemedSpanDetailRow = React.memo<SpanDetailRowProps>((props) => {
  const {
    color,
    detailState,
    logItemToggle,
    logsToggle,
    processToggle,
    referenceItemToggle,
    referencesToggle,
    warningsToggle,
    stackTracesToggle,
    span,
    traceToProfilesOptions,
    timeZone,
    tagsToggle,
    summaryAttributesToggle,
    traceStartTime,
    traceDuration,
    traceName,
    createSpanLink,
    focusedSpanId,
    createFocusSpanLink,
    onUnprune,
    datasourceType,
    datasourceUid,
    traceFlameGraphs,
    setTraceFlameGraphs,
    setRedrawListView,
    timeRange,
    app,
    hoverIndentGuideIds,
    addHoverIndentGuideId,
    removeHoverIndentGuideId,
    visibleSpanIds,
  } = props;

  const styles = useStyles2(getStyles);

  return (
    <TimelineRow>
      <TimelineRow.Cell width={1} className={styles.cell}>
        <div className={styles.indentSpacer}>
          <SpanTreeOffset
            span={span}
            showChildrenIcon={false}
            hoverIndentGuideIds={hoverIndentGuideIds}
            addHoverIndentGuideId={addHoverIndentGuideId}
            removeHoverIndentGuideId={removeHoverIndentGuideId}
            visibleSpanIds={visibleSpanIds}
            removeLastIndentGuide={true}
          />
        </div>
        <div className={styles.detailWrapper}>
          <div className={styles.infoWrapper} style={{ borderTopColor: color }}>
            <SpanDetail
              color={color}
              detailState={detailState}
              logItemToggle={logItemToggle}
              logsToggle={logsToggle}
              processToggle={processToggle}
              referenceItemToggle={referenceItemToggle}
              referencesToggle={referencesToggle}
              warningsToggle={warningsToggle}
              stackTracesToggle={stackTracesToggle}
              span={span}
              traceToProfilesOptions={traceToProfilesOptions}
              timeZone={timeZone}
              tagsToggle={tagsToggle}
              summaryAttributesToggle={summaryAttributesToggle}
              traceStartTime={traceStartTime}
              traceDuration={traceDuration}
              traceName={traceName}
              createSpanLink={createSpanLink}
              focusedSpanId={focusedSpanId}
              createFocusSpanLink={createFocusSpanLink}
              onUnprune={onUnprune}
              datasourceType={datasourceType}
              datasourceUid={datasourceUid}
              traceFlameGraphs={traceFlameGraphs}
              setTraceFlameGraphs={setTraceFlameGraphs}
              setRedrawListView={setRedrawListView}
              timeRange={timeRange}
              app={app}
            />
          </div>
        </div>
      </TimelineRow.Cell>
    </TimelineRow>
  );
});
UnthemedSpanDetailRow.displayName = 'UnthemedSpanDetailRow';

export default UnthemedSpanDetailRow;

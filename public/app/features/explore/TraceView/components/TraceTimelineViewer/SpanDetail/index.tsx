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

import { css, cx } from '@emotion/css';
import { SpanStatusCode } from '@opentelemetry/api';
import React, { useCallback, useMemo } from 'react';

import {
  CoreApp,
  type DataFrame,
  dateTimeFormat,
  type GrafanaTheme2,
  type LinkModel,
  type TimeRange,
  type TraceKeyValuePair,
  type TraceLog,
  type PluginExtensionResourceAttributesContext,
  PluginExtensionPoints,
  type IconName,
} from '@grafana/data';
import { t } from '@grafana/i18n';
import { type TraceToProfilesOptions } from '@grafana/o11y-ds-frontend';
import { usePluginLinks } from '@grafana/runtime';
import { type TimeZone } from '@grafana/schema';
import { Button, Icon, useStyles2, useTheme2 } from '@grafana/ui';

import { pyroscopeProfileIdTagKey } from '../../../createSpanLink';
import LabeledList from '../../common/LabeledList';
import { KIND, LIBRARY_NAME, LIBRARY_VERSION, STATUS, STATUS_MESSAGE, TRACE_STATE } from '../../constants/span';
import { type SpanLinkFunc } from '../../types/links';
import { type TraceProcess, type TraceSpan, type TraceSpanReference } from '../../types/trace';
import { formatDuration } from '../../utils/date';
import { getServiceDisplayName } from '../../utils/service-name';
import {
  getSummaryCountBadgeStyle,
  getSummaryDurationStats,
  getUnpruneParent,
  partitionAggregationTags,
  type UnpruneTarget,
} from '../../utils/summary-span';

import AccordionCategorizedKeyValues from './AccordionCategorizedKeyValues';
import AccordionKeyValues from './AccordionKeyValues';
import AccordionLogs from './AccordionLogs';
import AccordionReferences from './AccordionReferences';
import type DetailState from './DetailState';
import { isDrilldownContext } from './LogsLink';
import { SpanDetailLinkButtons } from './SpanDetailLinkButtons';
import SpanFlameGraph from './SpanFlameGraph';
import { useAttributePluginPromoGetter } from './pluginPromo/attributePluginPromos';

const useResourceAttributesExtensionLinks = ({
  process,
  spanTags,
  datasourceType,
  datasourceUid,
  timeRange,
  traceID,
  spanID,
  spanStartTime,
}: {
  process: TraceProcess;
  spanTags: TraceKeyValuePair[];
  datasourceType: string;
  datasourceUid: string;
  timeRange: TimeRange;
  traceID: string;
  spanID: string;
  spanStartTime: number;
}) => {
  // Stable context for useMemo inside usePluginLinks
  const context: PluginExtensionResourceAttributesContext = useMemo(() => {
    const attributes = (process.tags ?? []).reduce<Record<string, string[]>>((acc, tag) => {
      if (acc[tag.key]) {
        acc[tag.key].push(tag.value);
      } else {
        acc[tag.key] = [tag.value];
      }
      return acc;
    }, {});

    const spanAttributes = (spanTags ?? []).reduce<Record<string, string[]>>((acc, tag) => {
      if (acc[tag.key]) {
        acc[tag.key].push(tag.value);
      } else {
        acc[tag.key] = [tag.value];
      }
      return acc;
    }, {});

    return {
      attributes,
      spanAttributes,
      timeRange: { from: timeRange.from.valueOf(), to: timeRange.to.valueOf() },
      datasource: {
        type: datasourceType,
        uid: datasourceUid,
      },
      traceID,
      spanID,
      spanStartTime,
    };
  }, [process.tags, spanTags, datasourceType, datasourceUid, timeRange, traceID, spanID, spanStartTime]);

  const { links } = usePluginLinks({
    extensionPointId: PluginExtensionPoints.TraceViewResourceAttributes,
    limitPerPlugin: 15,
    context,
  });

  const resourceLinksGetter = useCallback(
    (pairs: TraceKeyValuePair[], index: number) => {
      const { key } = pairs[index] ?? {};
      return links.filter((link) => (link.group?.name ?? link.category) === key);
    },
    [links]
  );

  return resourceLinksGetter;
};

const getStyles = (theme: GrafanaTheme2) => {
  return {
    card: css({
      ':not(:empty)': {
        border: '1px solid ' + theme.colors.border.weak,
        '&:hover': {
          border: '1px solid ' + theme.colors.border.strong,
        },
      },
      borderRadius: theme.shape.radius.lg,
      margin: '6px',
      padding: '5px',
      minWidth: 0,
    }),
    header: css({
      label: 'SpanDetailHeader',
      display: 'flex',
      alignItems: 'flex-start',
      justifyContent: 'space-between',
      gap: '0 1rem',
      marginBottom: '0.25rem',
      flexDirection: 'column',
    }),
    content: css({
      label: 'SpanDetailContent',
      fontSize: theme.typography.bodySmall.fontSize,
    }),
    cards: css({
      label: 'SpanDetailCards',
      display: 'grid',
      gridTemplateColumns: 'minmax(0, 1fr)',
      alignItems: 'start',
      // Side-by-side when the span detail container is wide enough; otherwise stack.
      [theme.breakpoints.container.up(1000)]: {
        gridTemplateColumns: 'minmax(0, 1fr) minmax(0, 1fr)',
      },
    }),
    listWrapper: css({
      label: 'SpanDetailListWrapper',
      overflow: 'hidden',
      flexGrow: 1,
      display: 'flex',
      justifyContent: 'flex-end',
    }),
    list: css({
      textAlign: 'left',
    }),
    spanDetailComponent: css({
      label: 'SpanDetailComponent',
      display: 'flex',
      flexDirection: 'column', // On bigger screens display attributes below service name
      containerType: 'inline-size',
    }),
    serviceNameAndLinks: css({
      label: 'ServiceNameAndLinks',
      display: 'flex',
      alignItems: 'center',
      width: '100%',
      marginBottom: theme.spacing(1),
    }),
    operationName: css({
      label: 'SpanDetailOperationName',
      margin: 0,
      overflow: 'hidden',
      textOverflow: 'ellipsis',
      whiteSpace: 'nowrap',
      maxWidth: '50%',
      flexGrow: 1,
      flexShrink: 0,
    }),
    summaryHeader: css({
      label: 'SpanDetailSummaryHeader',
      display: 'inline-flex',
      alignItems: 'center',
      flexShrink: 0,
    }),
    summaryCountBadge: cx(
      getSummaryCountBadgeStyle(theme),
      css({ label: 'SpanDetailSummaryCountBadge', marginInline: '0.25rem' })
    ),
    unpruneButton: css({
      label: 'SpanDetailUnpruneButton',
      flexShrink: 0,
      marginLeft: theme.spacing(1),
    }),
    summaryLabel: css({
      label: 'SpanDetailSummaryLabel',
      color: theme.colors.text.secondary,
    }),
    inheritedNote: css({
      label: 'SpanDetailInheritedNote',
      color: theme.colors.text.secondary,
      fontWeight: theme.typography.fontWeightRegular,
    }),
    AccordionWarnings: css({
      label: 'AccordionWarnings',
      background: theme.colors.background.primary,
      border: `1px solid ${theme.colors.warning.borderTransparent}`,
      marginBottom: '0.25rem',
    }),
    AccordionWarningsHeader: css({
      label: 'AccordionWarningsHeader',
      background: theme.colors.warning.transparent,
      padding: '0.25rem 0.5rem',
    }),
    AccordionWarningsHeaderOpen: css({
      label: 'AccordionWarningsHeaderOpen',
      borderBottom: `1px solid ${theme.colors.warning.borderTransparent}`,
    }),
    AccordionWarningsLabel: css({
      label: 'AccordionWarningsLabel',
      color: theme.colors.warning.text,
    }),
    Textarea: css({
      wordBreak: 'break-all',
      whiteSpace: 'pre',
    }),
    linkList: css({
      display: 'flex',
      flexWrap: 'wrap',
      gap: '10px',
      marginBottom: theme.spacing(2),
    }),
    debugInfo: css({
      label: 'debugInfo',
      display: 'block',
      letterSpacing: '0.25px',
      margin: '0.5em 0 -0.75em',
      textAlign: 'right',
    }),
    debugLabel: css({
      label: 'debugLabel',
      '&::before': {
        color: theme.colors.text.secondary,
        content: 'attr(data-label)',
      },
    }),
    LinkIcon: css({
      fontSize: '1.5em',
    }),
  };
};

export const alignIcon = css({
  margin: '-0.2rem 0.25rem 0 0',
});

export type TraceFlameGraphs = {
  [spanID: string]: DataFrame;
};

export type SpanDetailProps = {
  color: string;
  detailState: DetailState;
  logItemToggle: (spanID: string, log: TraceLog) => void;
  logsToggle: (spanID: string) => void;
  processToggle: (spanID: string) => void;
  span: TraceSpan;
  traceToProfilesOptions?: TraceToProfilesOptions;
  timeZone: TimeZone;
  tagsToggle: (spanID: string) => void;
  summaryAttributesToggle: (spanID: string) => void;
  traceStartTime: number;
  traceDuration: number;
  traceName: string;
  warningsToggle: (spanID: string) => void;
  stackTracesToggle: (spanID: string) => void;
  referenceItemToggle: (spanID: string, reference: TraceSpanReference) => void;
  referencesToggle: (spanID: string) => void;
  createSpanLink?: SpanLinkFunc;
  focusedSpanId?: string;
  createFocusSpanLink: (traceId: string, spanId: string) => LinkModel;
  onUnprune?: (target: UnpruneTarget) => void;
  datasourceType: string;
  datasourceUid: string;
  traceFlameGraphs: TraceFlameGraphs;
  setTraceFlameGraphs: (flameGraphs: TraceFlameGraphs) => void;
  setRedrawListView: (redraw: {}) => void;
  timeRange: TimeRange;
  app: CoreApp | string;
};

export default function SpanDetail(props: SpanDetailProps) {
  const {
    color,
    detailState,
    logItemToggle,
    logsToggle,
    processToggle,
    span,
    tagsToggle,
    summaryAttributesToggle,
    traceStartTime,
    traceDuration,
    traceName,
    warningsToggle,
    stackTracesToggle,
    referencesToggle,
    referenceItemToggle,
    createSpanLink,
    createFocusSpanLink,
    onUnprune,
    datasourceType,
    datasourceUid,
    traceFlameGraphs,
    setTraceFlameGraphs,
    traceToProfilesOptions,
    setRedrawListView,
    timeRange,
    app,
  } = props;
  const {
    isTagsOpen,
    isProcessOpen,
    isSummaryAttributesOpen,
    logs: logsState,
    isWarningsOpen,
    references: referencesState,
    isStackTracesOpen,
  } = detailState;
  const {
    operationName,
    process,
    duration,
    relativeStartTime,
    startTime,
    traceID,
    spanID,
    logs,
    tags,
    warnings,
    references,
    stackTraces,
  } = span;

  const { timeZone } = props;
  const durationIcon: IconName = 'hourglass';
  const startIcon: IconName = 'clock-nine';

  // Summary spans carry aggregate stats over the collapsed group; their wall-clock
  // duration is a window across many operations, so show min/median/max instead of a
  // single figure and surface the group's end time.
  const isSummarySpan = span.aggregation?.isSummary === true;
  const summaryDurationStats = isSummarySpan && span.aggregation ? getSummaryDurationStats(span.aggregation) : null;
  const unpruneSpanCount = span.aggregation?.spanCount;
  const unpruneParent = isSummarySpan && onUnprune ? getUnpruneParent(span) : undefined;
  // On summary spans, present the raw `aggregation.*` tags in their own accordion rather
  // than mixed into the regular span attributes.
  const { aggregationTags, otherTags } = isSummarySpan
    ? partitionAggregationTags(tags)
    : { aggregationTags: [], otherTags: tags };
  const durationValue = summaryDurationStats
    ? summaryDurationStats.map((stat) => `${stat.value} (${stat.labelLower})`).join(' | ')
    : formatDuration(duration);

  let overviewItems = [
    {
      key: 'svc',
      label: t('explore.span-detail.overview-items.label.service', 'Service:'),
      value: getServiceDisplayName(process),
    },
    {
      key: 'duration',
      label: t('explore.span-detail.overview-items.label.duration', 'Duration:'),
      value: durationValue,
      icon: durationIcon,
    },
    {
      key: 'start',
      label: t('explore.span-detail.overview-items.label.start-time', 'Start Time:'),
      value: formatDuration(relativeStartTime) + getAbsoluteTime(startTime, timeZone),
      icon: startIcon,
    },
    ...(isSummarySpan
      ? [
          {
            key: 'end',
            label: t('explore.span-detail.overview-items.label.end-time', 'End Time:'),
            value: formatDuration(relativeStartTime + duration) + getAbsoluteTime(startTime + duration, timeZone),
            icon: startIcon,
          },
        ]
      : []),
    ...(span.childSpanCount > 0
      ? [
          {
            key: 'child_count',
            label: t('explore.span-detail.overview-items.label.child-count', 'Child Count:'),
            value: span.childSpanCount,
          },
        ]
      : []),
  ];

  const styles = useStyles2(getStyles);
  const theme = useTheme2();
  if (span.kind) {
    overviewItems.push({
      key: KIND,
      label: t('explore.span-detail.label.kind', 'Kind:'),
      value: span.kind,
    });
  }
  if (span.statusCode !== undefined) {
    overviewItems.push({
      key: STATUS,
      label: t('explore.span-detail.label.status', 'Status:'),
      value: SpanStatusCode[span.statusCode].toLowerCase(),
    });
  }
  if (span.statusMessage) {
    overviewItems.push({
      key: STATUS_MESSAGE,
      label: t('explore.span-detail.label.status-message', 'Status Message:'),
      value: span.statusMessage,
    });
  }
  if (span.instrumentationLibraryName) {
    overviewItems.push({
      key: LIBRARY_NAME,
      label: t('explore.span-detail.label.library-name', 'Library Name:'),
      value: span.instrumentationLibraryName,
    });
  }
  if (span.instrumentationLibraryVersion) {
    overviewItems.push({
      key: LIBRARY_VERSION,
      label: t('explore.span-detail.label.library-version', 'Library Version:'),
      value: span.instrumentationLibraryVersion,
    });
  }
  if (span.traceState) {
    overviewItems.push({
      key: TRACE_STATE,
      label: t('explore.span-detail.label.trace-state', 'Trace State:'),
      value: span.traceState,
    });
  }

  const { interpolatedParams, ...focusSpanLink } = createFocusSpanLink(traceID, spanID);
  const resourceLinksGetter = useResourceAttributesExtensionLinks({
    process,
    spanTags: tags,
    datasourceType,
    datasourceUid,
    timeRange,
    traceID,
    spanID,
    spanStartTime: startTime,
  });
  const promoAttributeKeys = useMemo(
    () => [...tags.map((tag) => tag.key), ...(process.tags ?? []).map((tag) => tag.key)],
    [tags, process.tags]
  );
  const promoGetter = useAttributePluginPromoGetter(promoAttributeKeys);
  // Explore, Traces Drilldown, and embedded drilldown (Unknown). Dashboard panels stay new-tab.
  const openLinksInSameTab = app === CoreApp.Explore || isDrilldownContext(app);

  const listOfContentCards = [];

  if (isSummarySpan && aggregationTags.length > 0) {
    listOfContentCards.push(
      <AccordionKeyValues
        data={aggregationTags}
        label={t('explore.span-detail.label-summary-attributes', 'Summary attributes')}
        isOpen={isSummaryAttributesOpen}
        linksGetter={resourceLinksGetter}
        onToggle={() => summaryAttributesToggle(spanID)}
        promoGetter={promoGetter}
        datasourceType={datasourceType}
        openLinksInSameTab={openLinksInSameTab}
      />
    );
  }

  listOfContentCards.push(
    <AccordionCategorizedKeyValues
      data={otherTags}
      sectionType="span"
      label={t('explore.span-detail.label-span-attributes', 'Span attributes')}
      isOpen={isTagsOpen}
      linksGetter={resourceLinksGetter}
      onToggle={() => tagsToggle(spanID)}
      promoGetter={promoGetter}
      datasourceType={datasourceType}
      openLinksInSameTab={openLinksInSameTab}
    />
  );

  listOfContentCards.push(
    <AccordionCategorizedKeyValues
      data={process.tags ?? []}
      sectionType="resource"
      label={
        isSummarySpan ? (
          <>
            {t('explore.span-detail.label-resource-attributes', 'Resource attributes')}{' '}
            <span className={styles.inheritedNote}>
              {t('explore.span-detail.resource-attributes-inherited', '(inherited from slowest span)')}
            </span>
          </>
        ) : (
          t('explore.span-detail.label-resource-attributes', 'Resource attributes')
        )
      }
      linksGetter={resourceLinksGetter}
      isOpen={isProcessOpen}
      onToggle={() => processToggle(spanID)}
      promoGetter={promoGetter}
      datasourceType={datasourceType}
      openLinksInSameTab={openLinksInSameTab}
    />
  );

  if (logs && logs.length > 0) {
    listOfContentCards.push(
      <AccordionLogs
        logs={logs}
        isOpen={logsState.isOpen}
        openedItems={logsState.openedItems}
        onToggle={() => logsToggle(spanID)}
        onItemToggle={(logItem) => logItemToggle(spanID, logItem)}
        timestamp={traceStartTime}
      />
    );
  }

  if (warnings && warnings.length > 0) {
    listOfContentCards.push(
      <AccordionKeyValues
        data={warnings.map((warning) => ({
          key: '',
          value: warning,
          type: 'warning',
        }))}
        onlyValues={true}
        showSummary={false}
        showCountBadge={true}
        isOpen={isWarningsOpen}
        onToggle={() => warningsToggle(spanID)}
        label={t('explore.span-detail.label-warnings', 'Warnings')}
      />
    );
  }

  if (stackTraces?.length) {
    listOfContentCards.push(
      <AccordionKeyValues
        data={stackTraces.map((stackTrace) => ({
          key: '',
          value: stackTrace,
          type: 'code',
        }))}
        onlyValues={true}
        showSummary={false}
        showCountBadge={true}
        isOpen={isStackTracesOpen}
        onToggle={() => stackTracesToggle(spanID)}
        label={t('explore.span-detail.label-stack-trace', 'Stack trace')}
      />
    );
  }

  if (references && references.length > 0 && (references.length > 1 || references[0].refType !== 'CHILD_OF')) {
    listOfContentCards.push(
      <AccordionReferences
        data={references}
        isOpen={referencesState.isOpen}
        openedItems={referencesState.openedItems}
        onToggle={() => referencesToggle(spanID)}
        onItemToggle={(reference) => referenceItemToggle(spanID, reference)}
        createFocusSpanLink={createFocusSpanLink}
      />
    );
  }

  if (span.tags.some((tag) => tag.key === pyroscopeProfileIdTagKey)) {
    listOfContentCards.push(
      <SpanFlameGraph
        span={span}
        timeZone={timeZone}
        traceFlameGraphs={traceFlameGraphs}
        setTraceFlameGraphs={setTraceFlameGraphs}
        traceToProfilesOptions={traceToProfilesOptions}
        setRedrawListView={setRedrawListView}
        traceDuration={traceDuration}
        traceName={traceName}
      />
    );
  }

  return (
    <div data-testid="span-detail-component" className={styles.spanDetailComponent}>
      <div className={styles.header}>
        <div className={styles.serviceNameAndLinks}>
          <h6 className={styles.operationName} title={operationName}>
            {operationName}
          </h6>
          {isSummarySpan && (
            <span className={styles.summaryHeader}>
              {span.aggregation && (span.aggregation.spanCount ?? 0) > 0 && (
                <span
                  className={styles.summaryCountBadge}
                  style={color ? { background: color, color: theme.colors.getContrastText(color) } : undefined}
                  aria-label={t('explore.span-detail.summary-count-aria', '', {
                    count: span.aggregation.spanCount,
                    defaultValue_one: '{{count}} aggregated span',
                    defaultValue_other: '{{count}} aggregated spans',
                  })}
                >
                  {span.aggregation.spanCount}
                </span>
              )}
              <span className={styles.summaryLabel}>{t('explore.span-detail.summary-label', '(summary)')}</span>
            </span>
          )}
          {isSummarySpan && onUnprune && (
            <Button
              className={styles.unpruneButton}
              size="sm"
              icon="eye"
              variant="secondary"
              fill="outline"
              disabled={!unpruneParent}
              tooltip={
                unpruneParent
                  ? t(
                      'explore.span-detail.unprune-tooltip',
                      'Show the individual "{{name}}" spans that were grouped into this summary, in a drawer',
                      { name: span.operationName }
                    )
                  : t(
                      'explore.span-detail.unprune-unavailable-tooltip',
                      'Unavailable: no parent span was found for this summary'
                    )
              }
              onClick={() =>
                unpruneParent &&
                onUnprune({
                  summarySpanId: span.spanID,
                  summaryName: span.operationName,
                  spanCount: span.aggregation?.spanCount,
                  parentSpanId: unpruneParent.spanID,
                  parentService: unpruneParent.process.serviceName,
                  parentOperation: unpruneParent.operationName,
                })
              }
            >
              {unpruneSpanCount !== undefined && unpruneSpanCount > 0
                ? t('explore.span-detail.unprune-button', '', {
                    count: unpruneSpanCount,
                    defaultValue_one: 'Show {{count}} span',
                    defaultValue_other: 'Show {{count}} spans',
                  })
                : t('explore.span-detail.unprune-button-no-count', 'Show spans')}
            </Button>
          )}
          <SpanDetailLinkButtons
            span={span}
            createSpanLink={createSpanLink}
            datasourceType={datasourceType}
            datasourceUid={datasourceUid}
            traceToProfilesOptions={traceToProfilesOptions}
            timeRange={timeRange}
            app={app}
            focusSpanLink={focusSpanLink}
          />
        </div>
        <div className={styles.listWrapper}>
          <LabeledList className={styles.list} divider={false} items={overviewItems} color={color} />
        </div>
      </div>
      <div className={styles.content}>
        <CardsContainer listOfContentCards={listOfContentCards} />

        <small className={styles.debugInfo}>
          {/* TODO: fix keyboard a11y */}
          {/* eslint-disable-next-line jsx-a11y/click-events-have-key-events, jsx-a11y/no-static-element-interactions */}
          <a
            {...focusSpanLink}
            onClick={(e) => {
              // click handling logic copied from react router:
              // https://github.com/remix-run/react-router/blob/997b4d67e506d39ac6571cb369d6d2d6b3dda557/packages/react-router-dom/index.tsx#L392-L394s
              if (
                focusSpanLink.onClick &&
                e.button === 0 && // Ignore everything but left clicks
                (!e.currentTarget.target || e.currentTarget.target === '_self') && // Let browser handle "target=_blank" etc.
                !(e.metaKey || e.altKey || e.ctrlKey || e.shiftKey) // Ignore clicks with modifier keys
              ) {
                e.preventDefault();
                focusSpanLink.onClick(e);
              }
            }}
          >
            <Icon name={'link'} className={cx(alignIcon, styles.LinkIcon)}></Icon>
          </a>
          <span className={styles.debugLabel} data-label="SpanID:" /> {spanID}
        </small>
      </div>
    </div>
  );
}

export const getAbsoluteTime = (startTime: number, timeZone: TimeZone) => {
  const dateStr = dateTimeFormat(startTime / 1000, { timeZone, defaultWithMS: true });
  const match = dateStr.split(' ');
  const absoluteTime = match[1] ? match[1] : dateStr;
  return ` (${absoluteTime})`;
};

const CardsContainer = ({ listOfContentCards }: { listOfContentCards: React.ReactNode[] }) => {
  const styles = useStyles2(getStyles);

  return (
    <div data-testid="span-detail-cards-column" className={styles.cards}>
      {listOfContentCards.map((card, index) => (
        <div className={styles.card} key={index}>
          {card}
        </div>
      ))}
    </div>
  );
};

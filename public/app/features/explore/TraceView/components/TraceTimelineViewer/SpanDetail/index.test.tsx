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

jest.mock('../../utils/date');

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  useAppPluginInstalled: jest.fn().mockReturnValue({ loading: false, value: false, error: undefined }),
  // Resolve synchronously so SpanDetailLinkButtons doesn't trigger un-acted state updates.
  useDataSourceInstanceSettings: jest.fn().mockReturnValue({ isLoading: false, settings: undefined }),
}));

jest.mock('./pluginPromo/attributePluginPromos', () => ({
  ...jest.requireActual('./pluginPromo/attributePluginPromos'),
  useAttributePluginPromoGetter: jest.fn(() => () => undefined),
}));

import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { createDataFrame, type DataSourceInstanceSettings, dateTime } from '@grafana/data';
import { data } from '@grafana/flamegraph';
import { type DataSourceSrv, setDataSourceSrv, setPluginLinksHook } from '@grafana/runtime';

import { pyroscopeProfileIdTagKey } from '../../../createSpanLink';
import traceGenerator from '../../demo/trace-generators';
import transformTraceData from '../../model/transform-trace-data';
import { type TraceSpanReference } from '../../types/trace';
import { formatDuration } from '../../utils/date';

import DetailState from './DetailState';

import SpanDetail, { getAbsoluteTime, type SpanDetailProps } from './index';

describe('<SpanDetail>', () => {
  // use `transformTraceData` on a fake trace to get a fully processed span
  const span = transformTraceData(traceGenerator.trace({ numberOfSpans: 1 }))!.spans[0];
  // Span/resource attributes default open; only open the sections that start collapsed.
  const detailState = new DetailState().toggleLogs().toggleReferences();
  const traceStartTime = 5;
  const topOfExploreViewRef = jest.fn();
  const request = {
    targets: [{ refId: 'A', target: 'query' }],
  };
  const traceToProfilesOptions = {
    datasourceUid: 'profiling1_uid',
    tags: [{ key: 'someTag', value: 'newName' }],
    customQuery: true,
    query: '{${__tags}}',
    type: 'grafana-pyroscope-datasource',
  };
  const pyroSettings = {
    uid: 'profiling1_uid',
    name: 'profiling1',
    type: 'grafana-pyroscope-datasource',
    meta: { info: { logos: { small: '' } } },
  } as unknown as DataSourceInstanceSettings;

  const props = {
    detailState,
    span,
    traceStartTime,
    request,
    traceToProfilesOptions,
    topOfExploreViewRef,
    logItemToggle: jest.fn(),
    logsToggle: jest.fn(),
    processToggle: jest.fn(),
    tagsToggle: jest.fn(),
    summaryAttributesToggle: jest.fn(),
    warningsToggle: jest.fn(),
    referencesToggle: jest.fn(),
    createFocusSpanLink: jest.fn().mockReturnValue({}),
    traceFlameGraphs: { [span.spanID]: createDataFrame(data) },
    setRedrawListView: jest.fn(),
    timeRange: {
      from: dateTime(0),
      to: dateTime(1000000000000),
      raw: {
        from: 0,
        to: 1000000000000,
      },
    },
    datasourceType: 'tempo',
    datasourceUid: 'grafanacloud-traces',
  };

  span.tags = [
    ...span.tags,
    {
      key: pyroscopeProfileIdTagKey,
      value: span.spanID,
    },
  ];

  span.spanID = 'test-spanID';
  span.kind = 'test-kind';
  span.statusCode = 2;
  span.statusMessage = 'test-message';
  span.instrumentationLibraryName = 'test-name';
  span.instrumentationLibraryVersion = 'test-version';
  span.traceState = 'test-state';

  span.logs = [
    {
      timestamp: 10,
      fields: [
        { key: 'message', value: 'oh the log message' },
        { key: 'something', value: 'else' },
      ],
    },
    {
      timestamp: 20,
      fields: [
        { key: 'message', value: 'oh the next log message' },
        { key: 'more', value: 'stuff' },
      ],
    },
  ];

  span.warnings = ['Warning 1', 'Warning 2'];

  span.references = [
    {
      refType: 'CHILD_OF',
      span: {
        spanID: 'span2',
        traceID: 'trace1',
        operationName: 'op1',
        process: {
          serviceName: 'service1',
        },
      },
      spanID: 'span1',
      traceID: 'trace1',
    } as TraceSpanReference,
    {
      refType: 'CHILD_OF',
      span: {
        spanID: 'span3',
        traceID: 'trace1',
        operationName: 'op2',
        process: {
          serviceName: 'service2',
        },
      },
      spanID: 'span4',
      traceID: 'trace1',
    } as TraceSpanReference,
    {
      refType: 'CHILD_OF',
      span: {
        spanID: 'span6',
        traceID: 'trace2',
        operationName: 'op2',
        process: {
          serviceName: 'service2',
        },
      },
      spanID: 'span5',
      traceID: 'trace2',
    } as TraceSpanReference,
  ];

  beforeEach(() => {
    jest.mocked(formatDuration).mockReset();
    props.tagsToggle.mockReset();
    props.processToggle.mockReset();
    props.logsToggle.mockReset();
    props.logItemToggle.mockReset();
    props.summaryAttributesToggle.mockReset();

    setPluginLinksHook(() => ({
      isLoading: false,
      links: [],
    }));

    setDataSourceSrv({
      getList() {
        return [pyroSettings];
      },
      getInstanceSettings() {
        return pyroSettings;
      },
    } as unknown as DataSourceSrv);
  });

  it('renders without exploding', () => {
    expect(() => render(<SpanDetail {...(props as unknown as SpanDetailProps)} />)).not.toThrow();
  });

  it('renders attribute cards', () => {
    render(<SpanDetail {...(props as unknown as SpanDetailProps)} />);
    expect(screen.getByTestId('span-detail-cards-column')).toBeInTheDocument();
  });

  it('shows the operation name without an error icon when the span failed', () => {
    render(<SpanDetail {...(props as unknown as SpanDetailProps)} />);
    expect(screen.getByRole('heading', { name: span.operationName })).toBeInTheDocument();
    expect(screen.queryByLabelText('Span has an error')).not.toBeInTheDocument();
  });

  it('lists the service name, duration, start time and kind', () => {
    render(<SpanDetail {...(props as unknown as SpanDetailProps)} />);
    expect(screen.getByText('Duration:')).toBeInTheDocument();
    expect(screen.getByText('Service:')).toBeInTheDocument();
    expect(screen.getByText('Start Time:')).toBeInTheDocument();
    expect(screen.getByText('Kind:')).toBeInTheDocument();
    expect(screen.getByText('test-kind')).toBeInTheDocument();
    expect(screen.getByText('Status:')).toBeInTheDocument();
    expect(screen.getByText('Status Message:')).toBeInTheDocument();
    expect(screen.getByText('test-message')).toBeInTheDocument();
    expect(screen.getByText('Library Name:')).toBeInTheDocument();
    expect(screen.getByText('test-name')).toBeInTheDocument();
    expect(screen.getByText('Library Version:')).toBeInTheDocument();
    expect(screen.getByText('test-version')).toBeInTheDocument();
    expect(screen.getByText('Trace State:')).toBeInTheDocument();
    expect(screen.getByText('test-state')).toBeInTheDocument();
  });

  it('start time shows the absolute time', () => {
    render(<SpanDetail {...(props as unknown as SpanDetailProps)} />);
    const absoluteTime = getAbsoluteTime(span.startTime, 'browser');
    expect(
      screen.getByText((text) => {
        return text.includes(absoluteTime);
      })
    ).toBeInTheDocument();
  });

  it('renders the span tags', async () => {
    render(<SpanDetail {...(props as unknown as SpanDetailProps)} />);
    await userEvent.click(screen.getByRole('switch', { name: /Span attributes/ }));
    expect(props.tagsToggle).toHaveBeenLastCalledWith(span.spanID);
  });

  it('renders the process tags', async () => {
    render(<SpanDetail {...(props as unknown as SpanDetailProps)} />);
    await userEvent.click(screen.getByRole('switch', { name: /Resource attributes/ }));
    expect(props.processToggle).toHaveBeenLastCalledWith(span.spanID);
  });

  it('keeps Resource attributes visible with an empty-state message when process.tags is empty', () => {
    const spanWithoutResourceAttributes = {
      ...span,
      process: {
        ...span.process,
        tags: [],
      },
    };

    render(<SpanDetail {...(props as unknown as SpanDetailProps)} span={spanWithoutResourceAttributes} />);

    expect(screen.getByText('Resource attributes')).toBeInTheDocument();
    expect(screen.getAllByText('No attributes').length).toBeGreaterThanOrEqual(1);
    expect(screen.getByRole('switch', { name: /Span attributes/ })).toBeInTheDocument();
    expect(screen.queryByRole('switch', { name: /Resource attributes/ })).not.toBeInTheDocument();
  });

  it('keeps Span attributes visible with an empty-state message when tags are empty', () => {
    const spanWithoutSpanAttributes = {
      ...span,
      tags: [],
    };

    render(<SpanDetail {...(props as unknown as SpanDetailProps)} span={spanWithoutSpanAttributes} />);

    expect(screen.getByText('Span attributes')).toBeInTheDocument();
    expect(screen.getByText('No attributes')).toBeInTheDocument();
    expect(screen.queryByRole('switch', { name: /Span attributes/ })).not.toBeInTheDocument();
  });

  it('renders the logs', async () => {
    render(<SpanDetail {...(props as unknown as SpanDetailProps)} />);
    await userEvent.click(screen.getByRole('switch', { name: /Events/ }));
    expect(props.logsToggle).toHaveBeenLastCalledWith(span.spanID);
    await userEvent.click(screen.getByRole('switch', { name: /oh the log/ }));
    expect(props.logItemToggle).toHaveBeenLastCalledWith(span.spanID, props.span.logs[0]);
  });

  it('renders the warnings', async () => {
    render(<SpanDetail {...(props as unknown as SpanDetailProps)} />);
    await userEvent.click(screen.getByRole('switch', { name: /Warnings/ }));
    expect(props.warningsToggle).toHaveBeenLastCalledWith(span.spanID);
  });

  it('renders the references', async () => {
    render(<SpanDetail {...(props as unknown as SpanDetailProps)} />);
    await userEvent.click(screen.getByRole('switch', { name: /References/ }));
    expect(props.referencesToggle).toHaveBeenLastCalledWith(span.spanID);
  });

  it('renders deep link URL', () => {
    render(<SpanDetail {...(props as unknown as SpanDetailProps)} />);
    expect(screen.getByTestId('share-span-button')).toBeInTheDocument();
    expect(screen.getByText('test-spanID')).toBeInTheDocument();
  });

  it('renders the flame graph', async () => {
    render(<SpanDetail {...(props as unknown as SpanDetailProps)} />);
    await act(async () => {
      expect(screen.getByText(/16.5 Bil/)).toBeInTheDocument();
      expect(screen.getByText(/(Count)/)).toBeInTheDocument();
    });
  });

  describe('summary spans', () => {
    const summarySpan = {
      ...span,
      aggregation: {
        isSummary: true,
        isPreservedOutlier: false,
        spanCount: 3,
        durationMinNs: 30_010_000,
        durationMedianNs: 168_450_000,
        durationMaxNs: 262_010_000,
      },
    };
    const summaryProps = { ...props, span: summarySpan };

    beforeEach(() => {
      jest.mocked(formatDuration).mockImplementation((duration: number) => `${duration}us`);
    });

    it('labels the span as a summary in the header', () => {
      render(<SpanDetail {...(summaryProps as unknown as SpanDetailProps)} />);
      expect(screen.getByText('(summary)')).toBeInTheDocument();
    });

    it('shows the aggregated span count', () => {
      render(<SpanDetail {...(summaryProps as unknown as SpanDetailProps)} />);
      expect(screen.getByLabelText('3 aggregated spans')).toBeInTheDocument();
    });

    it('hides the count badge when the span count is zero', () => {
      const zeroCount = { ...summarySpan.aggregation, spanCount: 0 };
      render(
        <SpanDetail
          {...({ ...summaryProps, span: { ...summarySpan, aggregation: zeroCount } } as unknown as SpanDetailProps)}
        />
      );
      expect(screen.getByText('(summary)')).toBeInTheDocument();
      expect(screen.queryByLabelText(/aggregated span/)).not.toBeInTheDocument();
    });

    it('shows min, median and max in the duration overview item', () => {
      render(<SpanDetail {...(summaryProps as unknown as SpanDetailProps)} />);
      expect(screen.getByText(/\(min\).*\(median\).*\(max\)/)).toBeInTheDocument();
    });

    it('omits median from the duration stats when it is not present', () => {
      const { durationMedianNs, ...noMedian } = summarySpan.aggregation;
      render(
        <SpanDetail
          {...({ ...summaryProps, span: { ...summarySpan, aggregation: noMedian } } as unknown as SpanDetailProps)}
        />
      );
      expect(screen.getByText(/\(min\).*\(max\)/)).toBeInTheDocument();
      expect(screen.queryByText(/\(median\)/)).not.toBeInTheDocument();
    });

    it('adds an End Time overview item', () => {
      render(<SpanDetail {...(summaryProps as unknown as SpanDetailProps)} />);
      expect(screen.getByText('End Time:')).toBeInTheDocument();
    });

    it('annotates resource attributes as inherited from the slowest span', () => {
      render(<SpanDetail {...(summaryProps as unknown as SpanDetailProps)} />);
      expect(screen.getByText('(inherited from slowest span)')).toBeInTheDocument();
    });

    it('does not show summary affordances for non-summary spans', () => {
      render(<SpanDetail {...(props as unknown as SpanDetailProps)} />);
      expect(screen.queryByText('(summary)')).not.toBeInTheDocument();
      expect(screen.queryByText('End Time:')).not.toBeInTheDocument();
      expect(screen.queryByText('(inherited from slowest span)')).not.toBeInTheDocument();
    });

    describe('unprune button', () => {
      const parentSpan = { ...span, spanID: 'abc123', references: [] };
      const withParent = {
        ...summarySpan,
        references: [{ refType: 'CHILD_OF', spanID: 'abc123', traceID: span.traceID, span: parentSpan }],
      };

      it('is not shown without onUnprune', () => {
        render(<SpanDetail {...({ ...summaryProps, span: withParent } as unknown as SpanDetailProps)} />);
        expect(screen.queryByRole('button', { name: 'Show 3 spans' })).not.toBeInTheDocument();
      });

      it('is not shown for non-summary spans', () => {
        render(<SpanDetail {...({ ...props, onUnprune: jest.fn() } as unknown as SpanDetailProps)} />);
        expect(screen.queryByRole('button', { name: 'Show 3 spans' })).not.toBeInTheDocument();
      });

      it('calls onUnprune with the summary and real parent details', async () => {
        const onUnprune = jest.fn();
        render(<SpanDetail {...({ ...summaryProps, span: withParent, onUnprune } as unknown as SpanDetailProps)} />);
        await userEvent.click(screen.getByRole('button', { name: 'Show 3 spans' }));
        expect(onUnprune).toHaveBeenCalledWith(
          expect.objectContaining({
            summarySpanId: span.spanID,
            summaryName: span.operationName,
            spanCount: 3,
            parentSpanId: 'abc123',
            parentService: parentSpan.process.serviceName,
            parentOperation: parentSpan.operationName,
          })
        );
      });

      it('falls back to a generic label without a span count', () => {
        const noCount = { ...withParent, aggregation: { ...summarySpan.aggregation, spanCount: undefined } };
        render(
          <SpanDetail {...({ ...summaryProps, span: noCount, onUnprune: jest.fn() } as unknown as SpanDetailProps)} />
        );
        expect(screen.getByRole('button', { name: 'Show spans' })).toBeInTheDocument();
      });

      it('is disabled when the parent is missing', async () => {
        const onUnprune = jest.fn();
        render(<SpanDetail {...({ ...summaryProps, onUnprune } as unknown as SpanDetailProps)} />);
        const button = screen.getByRole('button', { name: 'Show 3 spans' });
        expect(button).toHaveAttribute('aria-disabled', 'true');
        await userEvent.click(button);
        expect(onUnprune).not.toHaveBeenCalled();
      });
    });
  });

  describe('summary attribute tags', () => {
    const summarySpanWithTags = {
      ...span,
      aggregation: { isSummary: true, isPreservedOutlier: false, spanCount: 3 },
      tags: [
        { key: 'http.method', value: 'POST' },
        { key: 'aggregation.is_summary', value: 'true' },
        { key: 'aggregation.span_count', value: '3' },
      ],
    };
    // Collapse span/resource attributes (open by default) so each accordion renders its abbreviated key preview.
    const summaryTagsProps = {
      ...props,
      span: summarySpanWithTags,
      detailState: new DetailState().toggleTags().toggleProcess(),
    };

    beforeEach(() => {
      jest.mocked(formatDuration).mockImplementation((duration: number) => `${duration}us`);
    });

    it('renders a dedicated Summary attributes accordion for summary spans', () => {
      render(<SpanDetail {...(summaryTagsProps as unknown as SpanDetailProps)} />);
      expect(screen.getByRole('switch', { name: /Summary attributes/ })).toBeInTheDocument();
    });

    it('moves aggregation.* tags out of Span attributes into Summary attributes', () => {
      render(<SpanDetail {...(summaryTagsProps as unknown as SpanDetailProps)} />);
      // The aggregation key is shown once (in the Summary attributes preview), not duplicated
      // under Span attributes.
      expect(screen.getAllByText('aggregation.span_count')).toHaveLength(1);
      expect(screen.getByText('http.method')).toBeInTheDocument();
    });

    it('toggles the Summary attributes accordion', async () => {
      render(<SpanDetail {...(summaryTagsProps as unknown as SpanDetailProps)} />);
      await userEvent.click(screen.getByRole('switch', { name: /Summary attributes/ }));
      expect(props.summaryAttributesToggle).toHaveBeenLastCalledWith(span.spanID);
    });

    it('does not render a Summary attributes accordion for non-summary spans', () => {
      render(<SpanDetail {...({ ...props, detailState: new DetailState() } as unknown as SpanDetailProps)} />);
      expect(screen.queryByRole('switch', { name: /Summary attributes/ })).not.toBeInTheDocument();
    });
  });

  it('does not render an exception alert when the span has an exception', () => {
    const exceptionSpan = {
      ...span,
      logs: [
        {
          timestamp: 10,
          name: 'exception',
          fields: [
            { key: 'exception.type', value: 'java.lang.NullPointerException' },
            { key: 'exception.message', value: 'Cannot invoke User.getId()' },
            { key: 'exception.stacktrace', value: 'at UserService.getUserId' },
          ],
        },
      ],
    };

    render(<SpanDetail {...({ ...props, span: exceptionSpan } as unknown as SpanDetailProps)} />);

    expect(screen.queryByRole('alert', { name: 'Exception' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Stacktrace' })).not.toBeInTheDocument();
  });

  it('should load plugin links for resource attributes', () => {
    const usePluginLinksMock = jest.fn().mockReturnValue({ links: [] });
    setPluginLinksHook(usePluginLinksMock);
    jest.requireMock('@grafana/runtime').usePluginLinks = usePluginLinksMock;

    render(<SpanDetail {...(props as unknown as SpanDetailProps)} />);
    expect(usePluginLinksMock).toHaveBeenCalledWith(
      expect.objectContaining({
        context: expect.objectContaining({
          attributes: expect.objectContaining({
            'http.url': expect.arrayContaining([expect.any(String)]),
          }),
          timeRange: {
            from: 0,
            to: 1000000000000,
          },
          datasource: {
            type: 'tempo',
            uid: 'grafanacloud-traces',
          },
        }),
      })
    );
  });
});

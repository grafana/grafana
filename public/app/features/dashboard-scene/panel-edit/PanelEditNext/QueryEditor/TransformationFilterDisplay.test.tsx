import { render, screen } from '@testing-library/react';

import {
  type DataTransformerConfig,
  FrameMatcherID,
  getDefaultTimeRange,
  LoadingState,
  type PanelData,
} from '@grafana/data';
import { DataTopic } from '@grafana/schema';

import { TransformationFilterEditor } from './TransformationFilterDisplay';
import { usePreviousTransformationOutput } from './hooks/usePreviousTransformationOutput';
import { NO_CONFIGS } from './hooks/useTransformedFrames';
import { type Transformation } from './types';

// Wrapped rather than replaced, so the picker still gets real frames.
jest.mock('./hooks/usePreviousTransformationOutput', () => {
  const actual = jest.requireActual('./hooks/usePreviousTransformationOutput');
  return { usePreviousTransformationOutput: jest.fn(actual.usePreviousTransformationOutput) };
});

const queryData: PanelData = {
  state: LoadingState.Done,
  series: [{ refId: 'A', fields: [], length: 0 }],
  timeRange: getDefaultTimeRange(),
};

function renderFilter(config: Partial<DataTransformerConfig>) {
  const transformation: Transformation = {
    transformId: 'organize-0',
    registryItem: undefined,
    transformConfig: { id: 'organize', options: {}, ...config },
  };

  render(
    <TransformationFilterEditor
      transformation={transformation}
      transformations={[transformation]}
      systemTransformations={NO_CONFIGS}
      queryData={queryData}
      onUpdate={jest.fn()}
    />
  );
}

describe('TransformationFilterEditor', () => {
  beforeEach(() => {
    jest.mocked(usePreviousTransformationOutput).mockClear();
  });

  it.each([
    { desc: 'there is no filter', config: {} },
    { desc: 'only the topic is set', config: { topic: DataTopic.Annotations } },
  ])('does not replay the pipeline when $desc', ({ config }) => {
    // The editor already replays it for its input, so an unseen picker would pay for a second pass.
    renderFilter(config);

    expect(usePreviousTransformationOutput).not.toHaveBeenCalled();
  });

  it('replays the pipeline for the frame picker', () => {
    renderFilter({ filter: { id: FrameMatcherID.byRefId, options: 'A' } });

    expect(screen.getByText('Apply transformation to')).toBeInTheDocument();
    expect(usePreviousTransformationOutput).toHaveBeenCalled();
  });
});

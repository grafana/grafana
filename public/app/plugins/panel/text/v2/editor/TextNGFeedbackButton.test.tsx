import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { EventBusSrv, type EventBus } from '@grafana/data';
import { getAppEvents, setAppEvents } from '@grafana/runtime';
import { FlagKeys } from '@grafana/runtime/internal';
import { setTestFlags } from '@grafana/test-utils/unstable';
import { TextPanelFeedbackEvent } from 'app/types/events';

import { FEEDBACK_BUTTON_TEST_ID, TextNGFeedbackButton } from './TextNGFeedbackButton';

let originalAppEvents: EventBus;

beforeEach(() => {
  originalAppEvents = getAppEvents();
  setAppEvents(new EventBusSrv());
  setTestFlags({ [FlagKeys.GrafanaNewTextPanel]: true });
});

afterEach(() => {
  setAppEvents(originalAppEvents);
  setTestFlags({});
});

describe('TextNGFeedbackButton', () => {
  it('publishes a feedback event that setupguide can pick up', async () => {
    const onFeedback = jest.fn();
    getAppEvents().subscribe(TextPanelFeedbackEvent, onFeedback);
    render(<TextNGFeedbackButton />);

    await userEvent.click(screen.getByTestId(FEEDBACK_BUTTON_TEST_ID));

    expect(onFeedback).toHaveBeenCalledTimes(1);
  });

  it('offers feedback independently of the entry-point flag', () => {
    setTestFlags({});

    render(<TextNGFeedbackButton />);

    expect(screen.getByRole('button', { name: 'Give feedback' })).toBeInTheDocument();
  });
});

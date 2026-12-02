import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { EventBusSrv, type EventBus } from '@grafana/data';
import { getAppEvents, setAppEvents } from '@grafana/runtime';
import { TextPanelFeedbackEvent } from 'app/types/events';

import { FEEDBACK_BUTTON_TEST_ID, TextNGFeedbackButton } from './TextNGFeedbackButton';

let originalAppEvents: EventBus;

beforeEach(() => {
  originalAppEvents = getAppEvents();
  setAppEvents(new EventBusSrv());
});

afterEach(() => {
  setAppEvents(originalAppEvents);
});

describe('TextNGFeedbackButton', () => {
  it('publishes a feedback event that setupguide can pick up', async () => {
    const onFeedback = jest.fn();
    getAppEvents().subscribe(TextPanelFeedbackEvent, onFeedback);
    render(<TextNGFeedbackButton />);

    await userEvent.click(screen.getByTestId(FEEDBACK_BUTTON_TEST_ID));

    expect(onFeedback).toHaveBeenCalledTimes(1);
  });
});

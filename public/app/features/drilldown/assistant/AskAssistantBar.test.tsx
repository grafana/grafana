import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { createAssistantContextItem, useAssistant } from '@grafana/assistant';

import { type KgEntity } from '../kg/kgTypes';

import { AskAssistantBar } from './AskAssistantBar';

jest.mock('@grafana/assistant', () => ({
  ...jest.requireActual('@grafana/assistant'),
  useAssistant: jest.fn(),
}));

const useAssistantMock = jest.mocked(useAssistant);
const openAssistant = jest.fn();

const entities: KgEntity[] = [
  { id: 1, name: 'banking', type: 'Service', env: 'prod', properties: {}, severity: 'critical', insights: [] },
];
const range = { startMs: 1_700_000_040_000, endMs: 1_700_003_640_000 };

function mockAssistant(state: { isAvailable: boolean; withOpen?: boolean }) {
  useAssistantMock.mockReturnValue({
    isAvailable: state.isAvailable,
    isLoading: false,
    openAssistant: state.withOpen === false ? undefined : openAssistant,
    closeAssistant: jest.fn(),
    toggleAssistant: jest.fn(),
  } as unknown as ReturnType<typeof useAssistant>);
}

function setup() {
  render(<AskAssistantBar entities={entities} allEntities={entities} complete range={range} />);
  return { user: userEvent.setup(), input: screen.queryByRole('textbox', { name: 'Ask the Assistant' }) };
}

describe('AskAssistantBar', () => {
  beforeEach(() => {
    openAssistant.mockReset();
    useAssistantMock.mockReset();
    mockAssistant({ isAvailable: true });
  });

  it.each([
    { name: 'the Assistant is unavailable', state: { isAvailable: false } },
    { name: 'the Assistant cannot be opened', state: { isAvailable: true, withOpen: false } },
  ])('renders nothing when $name', ({ state }) => {
    mockAssistant(state);

    const { input } = setup();

    expect(input).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Ask' })).not.toBeInTheDocument();
  });

  it('sends a typed question to the Assistant when the user presses Enter, then clears the input', async () => {
    const { user, input } = setup();

    await user.type(input!, 'Why is banking erroring?{Enter}');

    expect(openAssistant).toHaveBeenCalledTimes(1);
    expect(openAssistant).toHaveBeenCalledWith({
      origin: 'grafana/drilldown-home/ask',
      prompt: 'Why is banking erroring?',
      autoSend: true,
      context: expect.any(Array),
    });
    expect(input).toHaveValue('');
  });

  it('sends the typed question when the user clicks Ask', async () => {
    const { user, input } = setup();

    await user.type(input!, 'Where should I start?');
    await user.click(screen.getByRole('button', { name: 'Ask' }));

    expect(openAssistant).toHaveBeenCalledWith(
      expect.objectContaining({ prompt: 'Where should I start?', autoSend: true })
    );
  });

  it('opens the Assistant on the default question without sending it when nothing is typed', async () => {
    const { user } = setup();

    await user.click(screen.getByRole('button', { name: 'Ask' }));

    expect(openAssistant).toHaveBeenCalledWith(
      expect.objectContaining({
        prompt: 'What needs my attention right now, and where should I start?',
        autoSend: false,
      })
    );
  });

  it('attaches the services the page lists and the window to the question', async () => {
    jest.mocked(createAssistantContextItem).mockImplementation((type, params) => ({ type, params }) as never);
    const { user } = setup();

    await user.click(screen.getByRole('button', { name: 'Ask' }));

    const [request] = openAssistant.mock.calls[0];
    expect(request.context).toEqual([
      {
        type: 'structured',
        params: expect.objectContaining({
          data: expect.objectContaining({
            totalServices: 1,
            topServices: [expect.objectContaining({ name: 'banking', severity: 'critical' })],
            selectedWindow: expect.objectContaining({ from: 1_700_000_040_000, to: 1_700_003_640_000 }),
          }),
        }),
      },
    ]);
  });

  it('does not ask on other keys', async () => {
    const { user, input } = setup();

    await user.type(input!, 'abc');

    expect(openAssistant).not.toHaveBeenCalled();
    expect(input).toHaveValue('abc');
  });
});

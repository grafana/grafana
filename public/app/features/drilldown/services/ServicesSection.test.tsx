import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { type KgEntity } from '../kg/kgTypes';
import { type ScopeChoice } from '../scope/scope';
import { type ServiceTargets, type SignalTargetsState } from '../telemetry/useSignalTargets';

import { ServiceCard } from './ServiceCard';
import { ServicesSection } from './ServicesSection';
import { type ServiceListState } from './useServiceList';

jest.mock('./ServiceCard', () => ({
  ServiceCard: jest.fn(({ entity, lastSearched }) => (
    <div data-testid="card">{`${entity.name}${lastSearched ? ' (last searched)' : ''}`}</div>
  )),
}));

jest.mock('../scope/ScopeFilter', () => ({
  ScopeFilter: jest.fn(({ scope, onChange }) => (
    <button onClick={() => onChange({ ...scope, namespace: 'shop' })}>pick namespace</button>
  )),
}));

const cardMock = jest.mocked(ServiceCard);
const range = { startMs: 1_700_000_040_000, endMs: 1_700_003_640_000 };

function entity(id: number, name: string): KgEntity {
  return { id, name, type: 'Service', properties: {}, insights: [] };
}

const a = entity(1, 'a');
const b = entity(2, 'b');

const serviceTargets = (): ServiceTargets => ({
  trace: { status: 'not-configured' },
  metric: { status: 'not-configured' },
  log: { status: 'not-configured' },
  profile: { status: 'not-configured' },
});

const ready = (overrides: Partial<Extract<ServiceListState, { status: 'ready' }>> = {}): ServiceListState => ({
  status: 'ready',
  entities: [a, b],
  allEntities: [a, b],
  capped: false,
  complete: true,
  ...overrides,
});

const targetsFor = (...entities: KgEntity[]): SignalTargetsState => ({
  status: 'ready',
  targets: new Map(entities.map((e) => [e.id, serviceTargets()])),
});

function setup(list: ServiceListState, targets: SignalTargetsState = targetsFor(a, b), scope: ScopeChoice = {}) {
  const onSearch = jest.fn();
  const onScopeChange = jest.fn();
  const onClearSearch = jest.fn();
  const onUnpin = jest.fn();
  render(
    <ServicesSection
      list={list}
      targets={targets}
      range={range}
      onSearch={onSearch}
      onClearSearch={onClearSearch}
      onUnpin={onUnpin}
      scope={scope}
      onScopeChange={onScopeChange}
    />
  );
  return { onSearch, onClearSearch, onUnpin, onScopeChange, user: userEvent.setup() };
}

describe('ServicesSection', () => {
  beforeEach(() => {
    cardMock.mockClear();
  });

  it('shows a card for each listed service, with the targets and range of that service', () => {
    const forA = serviceTargets();
    const forB = serviceTargets();
    setup(ready(), {
      status: 'ready',
      targets: new Map([
        [1, forA],
        [2, forB],
      ]),
    });

    expect(screen.getByRole('heading', { name: 'Your services' })).toBeInTheDocument();
    expect(screen.getAllByTestId('card').map((card) => card.textContent)).toEqual(['a', 'b']);
    expect(cardMock.mock.calls[0][0]).toMatchObject({ entity: a, range, lastSearched: false });
    expect(cardMock.mock.calls[0][0].targets).toBe(forA);
    expect(cardMock.mock.calls[1][0]).toMatchObject({ entity: b, range });
    expect(cardMock.mock.calls[1][0].targets).toBe(forB);
  });

  it('marks only the service the user searched last', () => {
    setup(ready({ lastSearchedId: 2 }));

    expect(screen.getAllByTestId('card').map((card) => card.textContent)).toEqual(['a', 'b (last searched)']);
  });

  it('shows a loading message while the list loads, and no cards', () => {
    setup({ status: 'loading' });

    expect(screen.getByText('Loading services')).toBeInTheDocument();
    expect(screen.queryByTestId('card')).not.toBeInTheDocument();
  });

  it('shows the error of a failed search', () => {
    setup({ status: 'error', message: 'kg down', httpStatus: 503 });

    expect(screen.getByText('Could not load the services')).toBeInTheDocument();
    expect(screen.getByText('kg down')).toBeInTheDocument();
    expect(screen.queryByTestId('card')).not.toBeInTheDocument();
  });

  it('shows a loading message for a service whose targets are not ready, and for one the targets do not hold', () => {
    const { rerender } = render(
      <ServicesSection
        list={ready()}
        targets={{ status: 'loading' }}
        range={range}
        onSearch={jest.fn()}
        onClearSearch={jest.fn()}
        onUnpin={jest.fn()}
        scope={{}}
        onScopeChange={jest.fn()}
      />
    );
    expect(screen.getByText('Loading a')).toBeInTheDocument();
    expect(screen.getByText('Loading b')).toBeInTheDocument();
    expect(screen.queryByTestId('card')).not.toBeInTheDocument();

    rerender(
      <ServicesSection
        list={ready()}
        targets={targetsFor(a)}
        range={range}
        onSearch={jest.fn()}
        onClearSearch={jest.fn()}
        onUnpin={jest.fn()}
        scope={{}}
        onScopeChange={jest.fn()}
      />
    );
    expect(screen.getAllByTestId('card').map((card) => card.textContent)).toEqual(['a']);
    expect(screen.getByText('Loading b')).toBeInTheDocument();
  });

  it('says so when the Knowledge Graph has no services', () => {
    setup(ready({ entities: [], allEntities: [] }));

    expect(screen.getByText('The Knowledge Graph has no services to list yet.')).toBeInTheDocument();
  });

  describe('notices', () => {
    it('says the search hit its result limit', () => {
      setup(ready({ capped: true, complete: false }));

      expect(screen.getByText('The Knowledge Graph search hit its result limit')).toBeInTheDocument();
      expect(screen.getByText(/a more urgent service may be missing/)).toBeInTheDocument();
      expect(screen.queryByText('The search returned only some of the services')).not.toBeInTheDocument();
    });

    it('says the search returned only some of the services when it did not hit the limit', () => {
      setup(ready({ capped: false, complete: false }));

      expect(screen.getByText('The search returned only some of the services')).toBeInTheDocument();
      expect(screen.queryByText('The Knowledge Graph search hit its result limit')).not.toBeInTheDocument();
    });

    it('has no notice when the search returned everything', () => {
      setup(ready());

      expect(screen.queryByText(/result limit|only some of the services/)).not.toBeInTheDocument();
    });
  });

  describe('search', () => {
    it('searches for the typed name on Enter and on the Search button', async () => {
      const { user, onSearch } = setup(ready());
      const input = screen.getByRole('textbox', { name: 'Search for a service by name' });

      await user.type(input, 'banking{Enter}');
      await user.click(screen.getByRole('button', { name: 'Search' }));

      expect(onSearch).toHaveBeenCalledTimes(2);
      expect(onSearch).toHaveBeenNthCalledWith(1, 'banking');
      expect(onSearch).toHaveBeenNthCalledWith(2, 'banking');
    });

    it('offers to clear the search only while one is shown, and clears the text and the search', async () => {
      const { user, onClearSearch } = setup(ready({ searchedName: 'banking', lastSearchedId: 1 }));
      await user.type(screen.getByRole('textbox', { name: 'Search for a service by name' }), 'banking');

      await user.click(screen.getByRole('button', { name: 'Clear the search' }));

      expect(onClearSearch).toHaveBeenCalledTimes(1);
      expect(screen.getByRole('textbox', { name: 'Search for a service by name' })).toHaveValue('');
    });

    it('gives every card the unpin handler', () => {
      const { onUnpin } = setup(ready({ lastSearchedId: 1 }));

      expect(cardMock.mock.calls.length).toBeGreaterThan(0);
      expect(cardMock.mock.calls.every(([props]) => props.onUnpin === onUnpin)).toBe(true);
    });

    it('has no clear button without a search', () => {
      setup(ready());

      expect(screen.queryByRole('button', { name: 'Clear the search' })).not.toBeInTheDocument();
    });

    it('says when no service has the searched name, and still lists the most urgent services', () => {
      setup(ready({ searchedName: 'team/banking' }));

      expect(
        screen.getByText('No service is named team/banking. These are the most urgent services.')
      ).toBeInTheDocument();
      expect(screen.getAllByTestId('card')).toHaveLength(2);
    });

    it('does not say no service matched when the search found one', () => {
      setup(ready({ searchedName: 'a', lastSearchedId: 1 }));

      expect(screen.queryByText(/No service is named/)).not.toBeInTheDocument();
    });
  });
  describe('scope', () => {
    it('passes the chosen scope to the filter and reports a change', async () => {
      const { onScopeChange, user } = setup(ready(), targetsFor(a, b), { cluster: 'prod' });

      await user.click(screen.getByRole('button', { name: 'pick namespace' }));

      expect(onScopeChange).toHaveBeenCalledWith({ cluster: 'prod', namespace: 'shop' });
    });

    it('says no service was found in the scope when the list is empty under one', () => {
      setup(ready({ entities: [] }), targetsFor(), { namespace: 'shop' });

      expect(screen.getByText('No service was found in this cluster and namespace.')).toBeInTheDocument();
    });

    it('keeps the empty-graph text when no scope is chosen', () => {
      setup(ready({ entities: [] }), targetsFor());

      expect(screen.getByText('The Knowledge Graph has no services to list yet.')).toBeInTheDocument();
    });

    it('shows no filter while the list is loading', () => {
      setup({ status: 'loading' });

      expect(screen.queryByRole('button', { name: 'pick namespace' })).not.toBeInTheDocument();
    });
  });
});

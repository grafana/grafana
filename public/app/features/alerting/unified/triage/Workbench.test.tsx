import { render, screen, within } from 'test/test-utils';

import { selectors } from '@grafana/e2e-selectors';
import { type SceneQueryRunner } from '@grafana/scenes';
import { mockBoundingClientRect } from '@grafana/test-utils';

import { Workbench } from './Workbench';
import { type AlertRuleRow, type Domain, type GenericGroupedRow } from './types';

// The labels column runs scene queries of its own, which need a scene context that is irrelevant here.
jest.mock('./scene/filters/LabelsColumn', () => ({ LabelsColumn: () => null }));
// The charts filter the page's queries, which need a scene as well.
jest.mock('./scene/AlertRuleSummary', () => ({ AlertRuleSummary: () => null }));
jest.mock('./scene/SummaryChart', () => ({ SummaryChartReact: () => null }));

beforeAll(() => {
  mockBoundingClientRect({ height: 400 });
});

function rule(ruleUID: string): AlertRuleRow {
  return {
    type: 'alertRule',
    metadata: { title: `Rule ${ruleUID}`, folder: 'folder', ruleUID },
    instanceCounts: { firing: 1, pending: 0 },
  };
}

const domain: Domain = [new Date(0), new Date(60_000)];

function renderWorkbench(props: Partial<React.ComponentProps<typeof Workbench>> = {}) {
  return render(<Workbench data={[]} domain={domain} queryRunner={{} as SceneQueryRunner} {...props} />);
}

describe('Workbench', () => {
  it('says the data source query was denied instead of reporting that nothing is alerting', () => {
    renderWorkbench({ error: { status: 403, message: 'Access denied to data source' } });

    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent(/do not have permission to query it/i);
    expect(alert).toHaveTextContent('Access denied to data source');
    expect(screen.queryByText(/no firing or pending instances/i)).not.toBeInTheDocument();
  });

  it('reports any other query failure without claiming that nothing is alerting', () => {
    renderWorkbench({ error: { status: 500, message: 'Query error: 500 Internal Server Error' } });

    const alert = screen.getByRole('alert');
    expect(alert).toHaveTextContent(/cannot tell which alerts are firing or pending/i);
    expect(alert).toHaveTextContent('Query error: 500 Internal Server Error');
    expect(screen.queryByText(/no firing or pending instances/i)).not.toBeInTheDocument();
  });

  it('keeps the empty state when the query succeeded and returned nothing', () => {
    renderWorkbench();

    expect(screen.getByText(/no firing or pending instances/i)).toBeInTheDocument();
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('renders only the rows near the viewport when there are thousands of rules', () => {
    renderWorkbench({ data: Array.from({ length: 5000 }, (_, i) => rule(String(i))) });

    expect(screen.getByText('Rule 0')).toBeInTheDocument();
    expect(screen.queryByText('Rule 4999')).not.toBeInTheDocument();
  });

  it('hides the rules of a group when the group is collapsed', async () => {
    const teamA: GenericGroupedRow = {
      type: 'group',
      metadata: { label: 'team', value: 'a' },
      rows: [rule('1')],
      instanceCounts: { firing: 1, pending: 0 },
    };
    const { user } = renderWorkbench({ data: [teamA], groupBy: ['team'] });

    expect(screen.getByText('Rule 1')).toBeInTheDocument();

    const groupRow = screen.getByTestId(selectors.pages.Alerting.Triage.groupRow('a'));
    await user.click(within(groupRow).getByRole('button', { name: 'Toggle group' }));

    expect(screen.queryByText('Rule 1')).not.toBeInTheDocument();
  });
});

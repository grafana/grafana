import { cache } from '@emotion/css';
import { render, screen } from 'test/test-utils';

import { DynamicTable, type DynamicTableColumnProps, type DynamicTableItemProps } from './DynamicTable';

interface RowData {
  name: string;
  actions: string;
}

function getEmotionCssForElement(element: HTMLElement): string {
  return Array.from(element.classList)
    .map((cls) => cache.registered[cls] ?? '')
    .join(';');
}

describe('DynamicTable', () => {
  const cols: Array<DynamicTableColumnProps<RowData>> = [
    {
      id: 'name',
      label: 'Name',
      renderCell: ({ data }) => data.name,
      size: 4,
    },
    {
      id: 'actions',
      label: 'Aktionen',
      renderCell: ({ data }) => data.actions,
      size: 'minmax(min-content, max-content)',
    },
  ];

  const items: Array<DynamicTableItemProps<RowData>> = [
    {
      id: 'row-1',
      data: { name: 'error rate', actions: 'Anzeigen Bearbeiten Mehr' },
    },
  ];

  it('shares column tracks on the container and uses subgrid on header and body rows without clipping headers', () => {
    render(<DynamicTable cols={cols} items={items} isExpandable renderExpandedContent={() => <div>Details</div>} />);

    const container = screen.getByTestId('dynamic-table');
    const header = screen.getByTestId('header');
    const row = screen.getByTestId('row');
    const headerTitle = screen.getByText('Name');
    const bodyCell = screen.getByText('error rate');

    const containerCss = getEmotionCssForElement(container);
    const headerCss = getEmotionCssForElement(header);
    const rowCss = getEmotionCssForElement(row);
    const headerCellCss = getEmotionCssForElement(headerTitle);
    const bodyCellCss = getEmotionCssForElement(bodyCell);

    expect(containerCss).toContain('display:grid');
    expect(containerCss).toContain('grid-template-columns:calc(1em + 16px) 4fr minmax(min-content, max-content)');
    expect(headerCss).toContain('grid-column:1 / -1');
    expect(headerCss).toContain('grid-template-columns:subgrid');
    expect(rowCss).toContain('grid-column:1 / -1');
    expect(rowCss).toContain('grid-template-columns:subgrid');
    // Header cells must not clip titles with overflow:hidden; body cells wrap/stack cleanly
    expect(headerCellCss).not.toContain('overflow:hidden');
    expect(headerCellCss).toContain('overflow-wrap:break-word');
    expect(bodyCellCss).toContain('min-width:0');
    expect(bodyCellCss).toContain('overflow-wrap:anywhere');
  });

  it('expands and collapses row details when toggle button is clicked', async () => {
    const { user } = render(
      <DynamicTable cols={cols} items={items} isExpandable renderExpandedContent={() => <div>Expanded details</div>} />
    );

    expect(screen.queryByText('Expanded details')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Expand row' }));
    expect(screen.getByText('Expanded details')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Collapse row' }));
    expect(screen.queryByText('Expanded details')).not.toBeInTheDocument();
  });
});

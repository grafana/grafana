import { render, screen } from '@testing-library/react';

import { defaultStyleConfig } from '../style/types';

import { StyleEditor } from './StyleEditor';

const renderEditor = (displayStroke?: boolean) =>
  render(
    <StyleEditor
      value={defaultStyleConfig}
      onChange={jest.fn()}
      context={{ data: [] }}
      item={{ settings: { displayStroke } }}
    />
  );

describe('StyleEditor', () => {
  it('shows the stroke controls when displayStroke is set', () => {
    renderEditor(true);

    expect(screen.getByText('Stroke color')).toBeInTheDocument();
    expect(screen.getByText('Stroke width')).toBeInTheDocument();
  });

  it('hides the stroke controls by default', () => {
    renderEditor();

    expect(screen.queryByText('Stroke color')).not.toBeInTheDocument();
    expect(screen.queryByText('Stroke width')).not.toBeInTheDocument();
  });
});

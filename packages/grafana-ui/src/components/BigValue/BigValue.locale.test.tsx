import { render, screen } from '@testing-library/react';

import { createTheme, FieldType } from '@grafana/data';

import { BigValueColorMode, BigValueGraphMode } from './BigValueTypes';

describe('BigValue', () => {
  it('renders the value and its sparkline when navigator.language is en-US@posix', async () => {
    jest.spyOn(window.navigator, 'language', 'get').mockReturnValue('en-US@posix');
    const { BigValue } = await import('./BigValue');

    render(
      <BigValue
        colorMode={BigValueColorMode.Value}
        graphMode={BigValueGraphMode.Area}
        width={300}
        height={300}
        theme={createTheme()}
        value={{ text: '25', numeric: 25, color: 'red' }}
        sparkline={{
          y: {
            name: 'y',
            type: FieldType.number,
            config: {},
            values: [1, 2, 3, 4, 5],
            state: { range: { min: 1, max: 5, delta: 4 } },
          },
        }}
      />
    );

    expect(screen.getByText('25')).toBeInTheDocument();
    expect(screen.getByTestId('uplot-main-div')).not.toBeEmptyDOMElement();
  });
});

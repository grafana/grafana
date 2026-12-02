import { render, screen } from '@testing-library/react';

import { createTheme } from '@grafana/data';

import { BigValue } from './BigValue';
import { BigValueColorMode, BigValueGraphMode, BigValueTextMode, type Props } from './BigValueTypes';

const valueObject = {
  text: '25',
  numeric: 25,
  color: 'red',
};

function getProps(propOverrides?: Partial<Props>): Props {
  const props: Props = {
    colorMode: BigValueColorMode.Background,
    graphMode: BigValueGraphMode.Line,
    height: 300,
    width: 300,
    value: valueObject,
    theme: createTheme(),
  };

  Object.assign(props, propOverrides);
  return props;
}

describe('BigValue', () => {
  describe('Render with basic options', () => {
    it('should render', () => {
      render(<BigValue {...getProps()} />);

      expect(screen.getByText('25')).toBeInTheDocument();
    });

    it('should render with percent change', () => {
      render(
        <BigValue
          {...getProps({
            value: { ...valueObject, percentChange: 0.5 },
          })}
        />
      );

      expect(screen.getByText('0.5%')).toBeInTheDocument();
    });

    it('should render without percent change', () => {
      render(<BigValue {...getProps()} />);
      expect(screen.queryByText('%')).not.toBeInTheDocument();
    });

    // grafana/grafana#139285 — WCAG 1.4.12 text spacing can wrap the name; a flex-shrunk
    // title then clips to nothing inside the fixed-height Stat panel.
    it('keeps a long series name from being flex-shrunk off the panel', () => {
      render(
        <BigValue
          {...getProps({
            height: 80,
            width: 180,
            sparkline: undefined,
            textMode: BigValueTextMode.ValueAndName,
            value: {
              ...valueObject,
              title: 'Overall Service Api Latency my-resource-name',
            },
          })}
        />
      );

      const title = screen.getByText('Overall Service Api Latency my-resource-name');
      expect(title).toBeInTheDocument();
      expect(title).toHaveStyle({ flexShrink: 0, maxWidth: '100%' });
    });
  });
});

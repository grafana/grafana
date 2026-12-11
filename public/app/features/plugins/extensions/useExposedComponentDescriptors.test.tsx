import { render, screen } from '@testing-library/react';

import { getAppPluginMetas } from '@grafana/runtime/internal';

import { ExtensionRegistriesProvider } from './ExtensionRegistriesContext';
import { initRegistries } from './registry/setup';
import { useExposedComponentDescriptors } from './useExposedComponentDescriptors';

jest.mock('@grafana/runtime/internal', () => ({
  ...jest.requireActual('@grafana/runtime/internal'),
  getAppPluginMetas: jest.fn(),
}));

function DescriptorConsumer() {
  const { loading } = useExposedComponentDescriptors();
  return <span>{loading ? 'Loading descriptors' : 'Descriptors loaded'}</span>;
}

it('should load descriptors on first use and share them across nested providers', async () => {
  jest.mocked(getAppPluginMetas).mockResolvedValue([]);
  const registries = initRegistries([]);
  const { rerender } = render(<ExtensionRegistriesProvider registries={registries} />);

  expect(getAppPluginMetas).not.toHaveBeenCalled();

  rerender(
    <ExtensionRegistriesProvider registries={registries}>
      <DescriptorConsumer />
      <ExtensionRegistriesProvider registries={registries}>
        <DescriptorConsumer />
      </ExtensionRegistriesProvider>
    </ExtensionRegistriesProvider>
  );

  expect(await screen.findAllByText('Descriptors loaded')).toHaveLength(2);
  expect(getAppPluginMetas).toHaveBeenCalledTimes(1);
});

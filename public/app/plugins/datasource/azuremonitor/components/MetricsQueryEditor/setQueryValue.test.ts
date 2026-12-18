import { setCustomNamespace } from './setQueryValue';

describe('setQueryValue', () => {
  describe('setCustomNamespace', () => {
    it('The metricnamespace must be: microsoft.storage/storageaccounts for storage accounts.', () => {
      const result = setCustomNamespace({ refId: 'A' }, 'microsoft.storage/storageaccounts/fileservices');
      expect(result.azureMonitor?.customNamespace).toBeUndefined();
      expect(result.azureMonitor?.metricNamespace).toEqual('microsoft.storage/storageaccounts/fileservices');
    });

    it('Set a custom namespace for non storage accounts.', () => {
      const result = setCustomNamespace({ refId: 'A' }, 'foo/bar');
      expect(result.azureMonitor?.customNamespace).toEqual('foo/bar');
    });

    it('does not set a custom namespace when the selection is the resource namespace', () => {
      const query = {
        refId: 'A',
        azureMonitor: { metricNamespace: 'Microsoft.Compute/virtualMachines', metricName: 'Percentage CPU' },
      };
      const result = setCustomNamespace(query, 'microsoft.compute/virtualmachines');
      expect(result).toBe(query);
      expect(result.azureMonitor?.customNamespace).toBeUndefined();
    });

    it('compares template variables exactly', () => {
      const result = setCustomNamespace({ refId: 'A', azureMonitor: { metricNamespace: '$NS' } }, '$ns');
      expect(result.azureMonitor?.customNamespace).toEqual('$ns');
    });

    it('clears the custom namespace when switching back to the resource namespace', () => {
      const result = setCustomNamespace(
        {
          refId: 'A',
          azureMonitor: {
            metricNamespace: 'Microsoft.Compute/virtualMachines',
            customNamespace: 'azure.vm.windows.guestmetrics',
            metricName: 'LogicalDisk\\% Free Space',
          },
        },
        'microsoft.compute/virtualmachines'
      );
      expect(result.azureMonitor?.customNamespace).toBeUndefined();
      expect(result.azureMonitor?.metricNamespace).toEqual('Microsoft.Compute/virtualMachines');
      expect(result.azureMonitor?.metricName).toBeUndefined();
    });
  });
});

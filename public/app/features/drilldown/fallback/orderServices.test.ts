import { type FiringAlert } from './firingAlerts';
import { orderValues } from './orderServices';

const alert = (service: string, namespace?: string): FiringAlert => ({
  fingerprint: `${namespace}/${service}`,
  alertname: 'HighErrors',
  service,
  namespace,
  startsAt: '2026-12-15T10:00:00Z',
});

const metrics = { signal: 'metrics', label: 'job' } as const;

describe('orderValues', () => {
  it('puts the values of the most urgent alerts first, in the order of the alerts', () => {
    expect(
      orderValues(['shop/auth', 'shop/cart', 'shop/search'], {
        ...metrics,
        alerts: [alert('search', 'shop'), alert('cart', 'shop')],
      })
    ).toEqual(['shop/search', 'shop/cart', 'shop/auth']);
  });

  it('puts values that start with an underscore or an angle bracket after the others', () => {
    expect(orderValues(['__internal__', '<aggregated>', 'shop/auth', 'shop/cart'], { ...metrics, alerts: [] })).toEqual(
      ['shop/auth', 'shop/cart', '__internal__', '<aggregated>']
    );
  });

  it('ranks a value of an alert above the placeholder values even when it starts with an underscore', () => {
    expect(orderValues(['shop/auth', '_probe'], { ...metrics, alerts: [alert('_probe')] })).toEqual([
      '_probe',
      'shop/auth',
    ]);
  });

  it('does not match a service of the same name in another namespace', () => {
    expect(
      orderValues(['shop/cart', 'blog/cart', 'blog/auth'], { ...metrics, alerts: [alert('cart', 'blog')] })
    ).toEqual(['blog/cart', 'shop/cart', 'blog/auth']);
  });

  it('matches by name when the alert or the value has no namespace', () => {
    expect(
      orderValues(['shop/auth', 'cart'], {
        signal: 'traces',
        label: 'resource.service.name',
        alerts: [alert('cart', 'shop')],
      })
    ).toEqual(['cart', 'shop/auth']);
    expect(orderValues(['shop/auth', 'shop/cart'], { ...metrics, alerts: [alert('cart')] })).toEqual([
      'shop/cart',
      'shop/auth',
    ]);
  });

  it('ranks a service by its most urgent alert when several name it', () => {
    expect(
      orderValues(['shop/auth', 'shop/cart'], {
        ...metrics,
        alerts: [alert('auth', 'shop'), alert('cart', 'shop'), alert('cart', 'shop')],
      })
    ).toEqual(['shop/auth', 'shop/cart']);
  });

  it('reads the service of a Pyroscope value that carries an ebpf prefix', () => {
    expect(
      orderValues(['shop/auth', 'ebpf/shop/cart'], {
        signal: 'profiles',
        label: 'service_name',
        alerts: [alert('cart', 'shop')],
      })
    ).toEqual(['ebpf/shop/cart', 'shop/auth']);
  });
});

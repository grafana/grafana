import { EchoEventType, type EchoSrv, setEchoSrv } from '@grafana/runtime';

export interface ReportedEvent {
  name: string;
  properties: Record<string, unknown>;
}

// events reported through reportInteraction, which is what the analytics framework calls
export function captureReportedEvents() {
  const addEvent = jest.fn();
  setEchoSrv({ addEvent } as unknown as EchoSrv);
  // events reported before the first setEchoSrv in a test file are replayed into it
  addEvent.mockClear();

  return (namePrefix = 'grafana_plugins_catalog_'): ReportedEvent[] =>
    addEvent.mock.calls
      .map(([event]) => event)
      .filter(
        (event) => event.type === EchoEventType.Interaction && event.payload.interactionName.startsWith(namePrefix)
      )
      .map((event) => ({ name: event.payload.interactionName, properties: event.payload.properties }));
}

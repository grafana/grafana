import { store } from '@grafana/data';
import { setTestFlags } from '@grafana/test-utils/unstable';
import {
  EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY,
  EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY,
  getComponentIdFromComponentMeta,
} from 'app/core/components/AppChrome/ExtensionSidebar/extensionSidebarUtils';

import { getAssistantChatIdToContinue } from './assistantSidebarState';

// The repo-wide stub of the package defines no plugin id.
jest.mock('@grafana/assistant', () => ({ ASSISTANT_PLUGIN_ID: 'grafana-assistant-app' }));

const ASSISTANT = getComponentIdFromComponentMeta('grafana-assistant-app', 'Grafana Assistant');
const PATHFINDER = getComponentIdFromComponentMeta('grafana-pathfinder-app', 'Pathfinder');
const CHAT_KEY = 'grafana-assistant-active-chat-id';

describe('getAssistantChatIdToContinue', () => {
  beforeEach(() => {
    localStorage.clear();
    store.set(CHAT_KEY, 'chat-1');
  });

  afterEach(async () => {
    localStorage.clear();
    setTestFlags({});
  });

  describe('while more than one sidebar may be open', () => {
    beforeEach(() => {
      setTestFlags({
        'grafana.extensionSidebarFloating': true,
        'grafana.extensionSidebarPlacements': true,
        'grafana.extensionSidebarMultiple': true,
      });
    });

    it('continues the chat when the assistant is open beside another plugin', () => {
      store.setObject(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY, [ASSISTANT, PATHFINDER]);

      expect(getAssistantChatIdToContinue()).toBe('chat-1');
    });

    it('starts a new chat when the assistant is not open', () => {
      store.setObject(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY, [PATHFINDER]);

      expect(getAssistantChatIdToContinue()).toBeUndefined();
    });
  });

  describe.each([
    ['placements are off', { 'grafana.extensionSidebarFloating': true }],
    ['floating is off', { 'grafana.extensionSidebarPlacements': true }],
    ['multiple is off', { 'grafana.extensionSidebarFloating': true, 'grafana.extensionSidebarPlacements': true }],
    ['both are off', {}],
  ])('while only one sidebar may be open, when %s', (_name, flags) => {
    beforeEach(() => {
      setTestFlags(flags);
    });

    it('ignores an open list a page with the flags on left behind', () => {
      store.setObject(EXTENSION_SIDEBAR_OPEN_LOCAL_STORAGE_KEY, [ASSISTANT, PATHFINDER]);
      store.set(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY, PATHFINDER);

      expect(getAssistantChatIdToContinue()).toBeUndefined();
    });

    it('continues the chat when the older key says the assistant is the one open', () => {
      store.set(EXTENSION_SIDEBAR_DOCKED_LOCAL_STORAGE_KEY, ASSISTANT);

      expect(getAssistantChatIdToContinue()).toBe('chat-1');
    });
  });
});

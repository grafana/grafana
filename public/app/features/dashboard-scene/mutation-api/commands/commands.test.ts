import { LAZY_DASHBOARD_COMMANDS } from './lazyRegistry';
import { DASHBOARD_COMMANDS } from './registry';
import { DASHBOARD_COMMAND_SCHEMAS } from './schemaRegistry';

describe('Command consistency', () => {
  it('every command has an UPPER_CASE name', () => {
    for (const cmd of DASHBOARD_COMMANDS) {
      expect(cmd.name).toMatch(/^[A-Z_]+$/);
    }
  });

  it('every command has a non-empty description', () => {
    for (const cmd of DASHBOARD_COMMANDS) {
      expect(cmd.description.length).toBeGreaterThan(0);
    }
  });

  it('every command has a Zod payload schema with safeParse', () => {
    for (const cmd of DASHBOARD_COMMANDS) {
      expect(cmd.payloadSchema).toBeDefined();
      expect(typeof cmd.payloadSchema.safeParse).toBe('function');
    }
  });

  it('every command has a permission check function', () => {
    for (const cmd of DASHBOARD_COMMANDS) {
      expect(typeof cmd.permission).toBe('function');
    }
  });

  it('every command has a handler function', () => {
    for (const cmd of DASHBOARD_COMMANDS) {
      expect(typeof cmd.handler).toBe('function');
    }
  });

  it('payload schemas accept empty objects for commands that require no fields', () => {
    for (const cmd of DASHBOARD_COMMANDS) {
      if (
        cmd.name === 'LIST_VARIABLES' ||
        cmd.name === 'LIST_ANNOTATIONS' ||
        cmd.name === 'ENTER_EDIT_MODE' ||
        cmd.name === 'GET_LAYOUT' ||
        cmd.name === 'LIST_PANELS' ||
        cmd.name === 'GET_PANEL_ERRORS' ||
        cmd.name === 'GET_DASHBOARD_INFO'
      ) {
        const result = cmd.payloadSchema.safeParse({});
        expect(result.success).toBe(true);
      }
    }
  });

  it('registers the expected set of commands', () => {
    const names = DASHBOARD_COMMANDS.map((cmd) => cmd.name).sort();
    expect(names).toEqual([
      'ADD_ANNOTATION',
      'ADD_PANEL',
      'ADD_ROW',
      'ADD_TAB',
      'ADD_VARIABLE',
      'APPLY_SPEC',
      'END_BATCH',
      'END_PLANNING',
      'ENTER_EDIT_MODE',
      'GET_DASHBOARD_INFO',
      'GET_LAST_ACTION',
      'GET_LAYOUT',
      'GET_METADATA_ANNOTATIONS',
      'GET_PANEL_ERRORS',
      'GET_PLAN',
      'GET_SPEC',
      'LIST_ANNOTATIONS',
      'LIST_PANELS',
      'LIST_VARIABLES',
      'MOVE_PANEL',
      'MOVE_ROW',
      'MOVE_TAB',
      'REDO',
      'RELOAD_FROM_SERVER',
      'REMOVE_ANNOTATION',
      'REMOVE_PANEL',
      'REMOVE_ROW',
      'REMOVE_TAB',
      'REMOVE_VARIABLE',
      'RENDER_PLAN',
      'START_BATCH',
      'UNDO',
      'UPDATE_ANNOTATION',
      'UPDATE_DASHBOARD_SETTINGS',
      'UPDATE_LAYOUT',
      'UPDATE_METADATA_ANNOTATIONS',
      'UPDATE_PANEL',
      'UPDATE_PLAN',
      'UPDATE_ROW',
      'UPDATE_TAB',
      'UPDATE_VARIABLE',
    ]);
  });

  it('keeps lazy command loaders and the synchronous schema registry aligned', async () => {
    const eagerCommands = new Map(DASHBOARD_COMMANDS.map((command) => [command.name, command]));

    expect(LAZY_DASHBOARD_COMMANDS.map((command) => command.name)).toEqual(
      DASHBOARD_COMMANDS.map((command) => command.name)
    );
    expect(DASHBOARD_COMMAND_SCHEMAS.map((command) => command.name)).toEqual(
      DASHBOARD_COMMANDS.map((command) => command.name)
    );

    for (const schemaRegistration of DASHBOARD_COMMAND_SCHEMAS) {
      expect(schemaRegistration.payloadSchema).toBe(eagerCommands.get(schemaRegistration.name)?.payloadSchema);
    }

    for (const lazyCommand of LAZY_DASHBOARD_COMMANDS) {
      const loadedCommand = await lazyCommand.load();
      expect(loadedCommand).toBe(eagerCommands.get(lazyCommand.name));
      expect(lazyCommand.readOnly ?? false).toBe(loadedCommand.readOnly ?? false);
    }
  });
});

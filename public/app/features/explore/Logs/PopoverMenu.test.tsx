import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { createLogRow } from '../../logs/components/mocks/logRow';

import { PopoverMenu } from './PopoverMenu';

const row = createLogRow();

test('Does not render if the filter functions are not defined', () => {
  render(
    <PopoverMenu
      selection="test"
      x={0}
      y={0}
      refId={row.dataFrame.refId}
      datasourceType={row.datasourceType}
      close={() => {}}
      onDisable={() => {}}
    />
  );

  expect(screen.queryByText('Copy selection')).not.toBeInTheDocument();
});

test('Renders copy and line contains filter', async () => {
  const onClickFilterString = jest.fn();
  render(
    <PopoverMenu
      selection="test"
      x={0}
      y={0}
      refId={row.dataFrame.refId}
      datasourceType={row.datasourceType}
      close={() => {}}
      onDisable={() => {}}
      onClickFilterString={onClickFilterString}
    />
  );

  expect(screen.getByText('Copy selection')).toBeInTheDocument();
  expect(screen.getByText('Add as line contains filter')).toBeInTheDocument();

  await userEvent.click(screen.getByText('Add as line contains filter'));

  expect(onClickFilterString).toHaveBeenCalledTimes(1);
  expect(onClickFilterString).toHaveBeenCalledWith('test', row.dataFrame.refId);
});

test('Renders copy and line does not contain filter', async () => {
  const onClickFilterOutString = jest.fn();
  render(
    <PopoverMenu
      selection="test"
      x={0}
      y={0}
      refId={row.dataFrame.refId}
      datasourceType={row.datasourceType}
      close={() => {}}
      onDisable={() => {}}
      onClickFilterOutString={onClickFilterOutString}
    />
  );

  expect(screen.getByText('Copy selection')).toBeInTheDocument();
  expect(screen.getByText('Add as line does not contain filter')).toBeInTheDocument();

  await userEvent.click(screen.getByText('Add as line does not contain filter'));

  expect(onClickFilterOutString).toHaveBeenCalledTimes(1);
  expect(onClickFilterOutString).toHaveBeenCalledWith('test', row.dataFrame.refId);
});

test('Renders copy, line contains filter, and line does not contain filter', () => {
  render(
    <PopoverMenu
      selection="test"
      x={0}
      y={0}
      refId={row.dataFrame.refId}
      datasourceType={row.datasourceType}
      close={() => {}}
      onDisable={() => {}}
      onClickFilterString={() => {}}
      onClickFilterOutString={() => {}}
    />
  );

  expect(screen.getByText('Copy selection')).toBeInTheDocument();
  expect(screen.getByText('Add as line contains filter')).toBeInTheDocument();
  expect(screen.getByText('Add as line does not contain filter')).toBeInTheDocument();
});

test('Can be dismissed with escape', async () => {
  const close = jest.fn();
  render(
    <PopoverMenu
      selection="test"
      x={0}
      y={0}
      refId={row.dataFrame.refId}
      datasourceType={row.datasourceType}
      close={close}
      onDisable={() => {}}
      onClickFilterString={() => {}}
      onClickFilterOutString={() => {}}
    />
  );

  expect(close).not.toHaveBeenCalled();
  expect(screen.getByText('Copy selection')).toBeInTheDocument();
  await userEvent.keyboard('{Escape}');
  expect(close).toHaveBeenCalledTimes(1);
});

test('Can be disabled', async () => {
  const onDisable = jest.fn();
  render(
    <PopoverMenu
      selection="test"
      x={0}
      y={0}
      refId={row.dataFrame.refId}
      datasourceType={row.datasourceType}
      close={() => {}}
      onDisable={onDisable}
      onClickFilterString={() => {}}
      onClickFilterOutString={() => {}}
    />
  );

  expect(onDisable).not.toHaveBeenCalled();
  expect(screen.getByText('Disable menu')).toBeInTheDocument();
  await userEvent.click(screen.getByText('Disable menu'));
  expect(onDisable).toHaveBeenCalledTimes(1);
});

test.each([
  ['{"method":"GET"}', '"method": "GET"', '"method":"GET"'],
  ['{"msg" \t:  "a  b : c"}', '"msg": "a  b : c"', '"msg" \t:  "a  b : c"'],
  ['[{"id":10},{"id" :2}]', '"id": 2', '"id" :2'],
  ['[{"id":2},{"id" :2}]', '"id": 2', '"id": 2'],
  ['prefix {"id":2}', '"id": 2', '"id": 2'],
  ['{"id":20}', '"id": 2', '"id": 2'],
  ['{"method":"GET"}', '"method": "GE', '"method": "GE'],
  ['{"msg":"a\\nb"}', '"msg": "a\\nb"', '"msg": "a\\nb"'],
  ['{"msg":"a  b"}', '"msg": "a b"', '"msg": "a b"'],
])('filters %s using the raw text for %s only when unambiguous', async (rawLine, selection, expected) => {
  const include = jest.fn();
  const exclude = jest.fn();
  const search = jest.fn();
  render(
    <PopoverMenu
      selection={selection}
      rawLine={rawLine}
      x={0}
      y={0}
      refId="A"
      close={() => {}}
      onDisable={() => {}}
      onClickFilterString={include}
      onClickFilterOutString={exclude}
      onClickSearchString={search}
    />
  );

  await userEvent.click(screen.getByText('Add as line contains filter'));
  await userEvent.click(screen.getByText('Add as line does not contain filter'));
  await userEvent.click(screen.getByText('Search in results'));

  expect(include).toHaveBeenCalledWith(expected, 'A');
  expect(exclude).toHaveBeenCalledWith(expected, 'A');
  expect(search).toHaveBeenCalledWith(selection);
});

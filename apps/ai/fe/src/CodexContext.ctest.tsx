import { afterEach, expect, test } from 'vitest';
import { createSignal } from 'solid-js';
import { cleanup, render, fireEvent, screen } from '@solidjs/testing-library';
import { CodexContext, CodexContextMenu } from './CodexContext.tsx';

afterEach(cleanup);

test('selecting a preset or adapter default only applies on Save', () => {
  const [length, setLength] = createSignal(272000);
  const view = render(() => <CodexContext tokens={length()} onSave={setLength} />);
  const menu = view.getByRole('combobox') as HTMLSelectElement;
  const save = view.getByText('Save');
  expect(Array.from(menu.options, (o) => o.value)).toEqual(['0', '272000', '500000', '872000', 'custom']);
  expect(menu.value).toBe('272000');
  expect(view.queryByRole('textbox')).toBeNull();
  fireEvent.input(menu, { target: { value: '872000' } });
  expect(length()).toBe(272000);
  fireEvent.click(save);
  expect(length()).toBe(872000);
  fireEvent.input(menu, { target: { value: '0' } });
  fireEvent.click(save);
  expect(length()).toBe(0);
  fireEvent.input(menu, { target: { value: 'custom' } });
  expect(view.getByRole('textbox')).toBeTruthy();
});

test('existing custom sizes stay editable and require a positive integer', () => {
  const [length, setLength] = createSignal(128000);
  const view = render(() => <CodexContext tokens={length()} onSave={setLength} />);
  const field = view.getByLabelText('Custom token count') as HTMLInputElement;
  const save = view.getByText('Save') as HTMLButtonElement;
  expect(field.value).toBe('128000');
  for (const value of ['', '0', '-3', '1.2', '100k']) {
    fireEvent.input(field, { target: { value } });
    expect(save.disabled).toBe(true);
  }
  fireEvent.input(field, { target: { value: '262144' } });
  fireEvent.click(save);
  expect(length()).toBe(262144);
});

test('Session popout marks the default and saves presets directly', () => {
  const [length, setLength] = createSignal(500000);
  render(() => (
    <CodexContextMenu x={10} y={20} tokens={length()} sessionSize={258400}
      onSave={setLength} onDismiss={() => {}} />
  ));
  expect(screen.getByText(/258,400 usable tokens/)).toBeTruthy();
  expect(screen.getByText('500,000').closest('button')?.textContent).toContain('✓');
  fireEvent.click(screen.getByText('872,000'));
  expect(length()).toBe(872000);
  fireEvent.click(screen.getByText(/Adapter default/));
  expect(length()).toBe(0);
});

test('Session popout edits custom counts inline and displays save errors', () => {
  const [length, setLength] = createSignal(128000);
  render(() => (
    <CodexContextMenu x={10} y={20} tokens={length()} error="Save failed"
      onSave={setLength} onDismiss={() => {}} />
  ));
  const field = screen.getByLabelText('Custom token count') as HTMLInputElement;
  expect(field.value).toBe('128000');
  fireEvent.input(field, { target: { value: '1.5' } });
  expect((screen.getByText('Save') as HTMLButtonElement).disabled).toBe(true);
  fireEvent.input(field, { target: { value: '262144' } });
  fireEvent.click(screen.getByText('Save'));
  expect(length()).toBe(262144);
  expect(screen.getByRole('alert').textContent).toBe('Save failed');
});

import { afterEach, expect, test } from 'vitest';
import { cleanup, fireEvent, render } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { SearchField, ServiceBadge, SmallBtn } from './panel-kit';
import { tokens } from './tokens';

afterEach(cleanup);

test('toolbar shortcuts can focus the named native search input', () => {
  let field!: HTMLInputElement;
  const [query, setQuery] = createSignal('');
  const { getByRole } = render(() => (
    <SearchField ref={field} aria-label="Filter journal" value={query()}
      onInput={e => setQuery(e.currentTarget.value)} />
  ));
  expect(getByRole('textbox', { name: 'Filter journal' })).toBe(field);
  field.focus();
  expect(document.activeElement).toBe(field);
  expect(field.hasAttribute('data-wash-field')).toBe(true);
  fireEvent.input(field, { target: { value: 'sshd' } });
  expect(query()).toBe('sshd');
});

test('service chip follows status changes without remounting', () => {
  const [active, setActive] = createSignal(false);
  const { getByTestId } = render(() => (
    <ServiceBadge tone={active() ? 'on' : 'off'} label={active() ? 'Running' : 'Stopped'} />
  ));
  const badge = getByTestId('service-badge');
  expect(badge.style.color).toBe(tokens.fgMuted);
  setActive(true);
  expect(badge.textContent).toBe('Running');
  expect(badge.style.color).toBe(tokens.fgSuccess);
});

test('compact primary actions follow disabled state', () => {
  const [busy, setBusy] = createSignal(true);
  let clicks = 0;
  const { getByRole } = render(() => (
    <SmallBtn variant="primary" disabled={busy()} onClick={() => clicks++}>Save</SmallBtn>
  ));
  const button = getByRole('button');
  expect(button.style.color).toBe(tokens.fgOnAccent);
  button.click();
  expect(clicks).toBe(0);
  setBusy(false);
  button.click();
  expect(clicks).toBe(1);
});

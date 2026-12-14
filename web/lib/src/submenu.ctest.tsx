import { test, expect, afterEach, vi } from 'vitest';
import { render, cleanup, fireEvent, screen } from '@solidjs/testing-library';
import { Menu, MenuItem } from './menu';
import { CascadeMenu, Submenu } from './submenu';

afterEach(() => { cleanup(); vi.useRealTimers(); });

test('hover, portal containment, level navigation and outside dismissal', async () => {
  vi.useFakeTimers();
  const close = vi.fn();
  render(() => <CascadeMenu onDismiss={close}>
    <Submenu label="Model">{at => <Menu {...at} onDismiss={close}>
      <MenuItem label="One" onClick={close} />
    </Menu>}</Submenu>
  </CascadeMenu>);
  const model = screen.getByText('Model').closest('button')!;
  fireEvent.pointerMove(model);
  vi.advanceTimersByTime(120);
  expect(model.getAttribute('aria-expanded')).toBe('true');
  fireEvent.pointerDown(screen.getByText('One'));
  expect(close).not.toHaveBeenCalled();
  fireEvent.keyDown(document, { key: 'Escape' });
  expect(screen.queryByText('One')).toBeNull();
  expect(document.activeElement).toBe(model);
  fireEvent.keyDown(model, { key: 'ArrowRight' });
  await Promise.resolve();
  expect(document.activeElement?.textContent).toBe('One');
  fireEvent.keyDown(document, { key: 'ArrowLeft' });
  expect(screen.queryByText('One')).toBeNull();
  fireEvent.click(model);
  expect(screen.getByText('One')).toBeTruthy();
  fireEvent.pointerDown(document.body);
  expect(close).toHaveBeenCalledTimes(1);
});

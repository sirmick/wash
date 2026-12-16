import { afterEach, expect, test, vi } from 'vitest';
import { cleanup, fireEvent, render, waitFor } from '@solidjs/testing-library';
import { createSignal } from 'solid-js';
import { pathResolver, type agentproto } from '@wash/ui';
import { References } from './References';

afterEach(cleanup);

test('groups paths, preserves anchors, filters tools and handles streamed replacements', async () => {
  const anchor = 'analysis/README.md#first-live-psk31';
  const [events, setEvents] = createSignal<agentproto.Event[]>([
    { seq: 1, kind: 'message', at_ms: 0, text: '[listening journal](' + anchor + ') and https://example.org/.' },
    { seq: 2, kind: 'tool', at_ms: 0, path: '/repo/analysis/README.md', text: 'build/tmp.log' },
    { seq: 3, kind: 'image', at_ms: 0, text: 'abc/xyz.png' },
    { seq: 4, kind: 'tool', at_ms: 0, tool_kind: 'attach', path: '/repo/test.iq' },
  ]);
  const open = vi.fn();
  const probe = vi.fn(async (tokens: string[]) => tokens.map(token => ({
    token, path: token.startsWith('/') ? token : '/repo/' + token.split('#')[0],
  })));
  const jump = vi.fn();
  const resolver = pathResolver({ probe, open });
  const v = render(() => <References events={events()} cwd="/repo" resolver={resolver}
    onJump={jump} onClose={vi.fn()} onInsert={vi.fn()} onReveal={vi.fn()} />);
  await v.findByText('analysis/README.md');
  expect(v.getByText('https://example.org/').getAttribute('rel')).toBe('noopener noreferrer');
  expect(v.getByText('test.iq')).toBeTruthy();
  expect(v.queryByText('build/tmp.log')).toBeNull();
  expect(probe.mock.calls.flat(2)).not.toContain('abc/xyz.png');
  fireEvent.click(v.getByText('2 ▸'));
  fireEvent.click(v.getByText('listening journal'));
  expect(open.mock.calls[0][0].token).toBe(anchor);
  fireEvent.click(v.getByText('↩ Message 1'));
  expect(jump).toHaveBeenCalledWith(1);
  fireEvent.input(v.container.querySelector('select')!, { target: { value: 'all' } });
  await v.findByText('build/tmp.log');
  setEvents(prev => [{ ...prev[0], text: 'https://example.com/revised' }, ...prev.slice(1)]);
  await v.findByText('https://example.com/revised');
  await waitFor(() => expect(v.queryByText('https://example.org/')).toBeNull());
  expect(probe.mock.calls.flat(2).filter(x => x === anchor)).toHaveLength(1);
  setEvents([]);
  await v.findByText('No references found');
});

test('a slow lookup leaves URLs, images and independent results usable', async () => {
  const resolver = pathResolver({
    probe: async tokens => {
      if (tokens.includes('0.md')) return new Promise(() => {});
      if (tokens.includes('64.md')) await new Promise(resolve => setTimeout(resolve, 200));
      return tokens.map(token => ({ token, path: '/repo/' + token }));
    },
    open: vi.fn(),
  });
  const events = [
    { seq: 1, kind: 'message', text: 'https://example.org/docs', at_ms: 0 },
    { seq: 2, kind: 'image', at_ms: 0 },
    ...Array.from({length: 257}, (_, i) => ({ seq: 3+i, kind: 'tool', path: i+'.md', at_ms: 0 })),
  ];
  const v = render(() => <References events={events} cwd="/repo" resolver={resolver}
    onJump={vi.fn()} onClose={vi.fn()} onInsert={vi.fn()} onReveal={vi.fn()} />);
  await v.findByText('https://example.org/docs');
  expect(v.getByText(/Image #2/)).toBeTruthy();
  await v.findByText('64.md');
  await v.findByText('256.md');
  expect(v.queryByText(/^Unavailable/)).toBeNull();
});

test('a timeout offers retry without claiming a local file is missing', async () => {
  let interrupted = true;
  const resolver = pathResolver({
    probe: async () => {
      if (interrupted) throw new Error('timeout');
      return [{ token: 'notes.md', path: '/repo/notes.md' }];
    },
    open: vi.fn(),
  });
  const v = render(() => <References events={[{ seq: 1, kind: 'message', text: 'notes.md', at_ms: 0 }]}
    cwd="/repo" resolver={resolver} onJump={vi.fn()} onClose={vi.fn()} onInsert={vi.fn()} onReveal={vi.fn()} />);
  const retry = await v.findByText('Retry interrupted lookups');
  expect(v.queryByText(/^Unavailable/)).toBeNull();
  interrupted = false;
  fireEvent.click(retry);
  await v.findByText('notes.md');
  expect(v.queryByText('Retry interrupted lookups')).toBeNull();
});

test('sandbox links appear as local references and open with their original token', async () => {
  const token = 'sandbox:/tmp/report%20one.html';
  const open = vi.fn();
  const resolver = pathResolver({
    probe: async () => [{ token, path: '/tmp/report one.html', artifact: 'html' }],
    open,
  });
  const v = render(() => <References events={[{ seq: 1, kind: 'message', at_ms: 0, text: '[Download](' + token + ')' }]}
    cwd="/repo" resolver={resolver} onJump={vi.fn()} onClose={vi.fn()} onInsert={vi.fn()} onReveal={vi.fn()} />);
  fireEvent.click(await v.findByText('/tmp/report one.html'));
  expect(open.mock.calls[0][0].token).toBe(token);
});

import { expect, test, vi } from 'vitest';
import { pathProbes } from './path-probes';

test('timeouts and reconnects release probes and ignore late replies', async () => {
  vi.useFakeTimers();
  try {
    const probes = pathProbes(() => {});
    const lost = probes.probe(['a']);
    vi.advanceTimersByTime(4000);
    await expect(lost).rejects.toThrow();
    const cancelled = probes.probe(['a']);
    probes.cancel();
    await expect(cancelled).rejects.toThrow();
    const current = probes.probe(['a']);
    probes.reply('p1', []);
    probes.reply('p2', []);
    const hits = [{ token: 'a', path: '/a' }];
    probes.reply('p3', hits);
    await expect(current).resolves.toEqual(hits);
    expect(vi.getTimerCount()).toBe(0);
  } finally {
    vi.useRealTimers();
  }
});

import type { PathHit } from '@wash/ui';

// A missing reply says nothing about file existence. Reject it so the
// resolver releases this batch without caching negative answers.
export function pathProbes(send: (id: string, paths: string[]) => void) {
  const pending = new Map<string, (hits?: PathHit[]) => void>();
  let next = 0;
  return {
    probe: (paths: string[]) => new Promise<PathHit[]>((resolve, reject) => {
      const id = 'p' + ++next;
      const finish = (hits?: PathHit[]) => {
        clearTimeout(timer);
        pending.delete(id);
        if (hits) resolve(hits);
        else reject(new Error('Path probe interrupted'));
      };
      const timer = setTimeout(finish, 4000);
      pending.set(id, finish);
      try { send(id, paths); } catch { finish(); }
    }),
    reply: (id: string, hits: PathHit[]) => pending.get(id)?.(hits),
    cancel: () => { for (const finish of pending.values()) finish(); },
  };
}

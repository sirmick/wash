// Component test (Tier B) for the workspace sidebar's Team tree.

import { createSignal } from 'solid-js';
import { test, expect, afterEach } from 'vitest';
import { render, fireEvent, cleanup } from '@solidjs/testing-library';
import type { agentproto } from '@wash/ui';
import { WorkspaceSidebar } from './WorkspaceSidebar.tsx';

afterEach(cleanup);

const frame = (members: Partial<agentproto.Member>[]) => ({
  workspace: { id: 'w', name: 'W', state: 'active', plan: [{ id: 'K1', title: 'Timers', state: 'active' }], qa: [], messages: [], members },
}) as unknown as agentproto.WorkspaceState;

const sidebar = (members: Partial<agentproto.Member>[]) =>
  render(() => <WorkspaceSidebar frame={frame(members)} selected="" onSelect={() => {}} onAction={() => {}} />);

// A long run ends dozens of members; they are hidden until asked for, and a
// node whose members have all ended leaves the tree with them.
test('ended members leave the Team tree until asked for', () => {
  const { getByTestId, queryByTestId } = sidebar([
    { id: 'lead', name: 'Orchestrator', state: 'available' },
    { id: 'old', name: 'Old implementer', state: 'ended', node: 'K1' },
    { id: 'gone', name: 'Gone reviewer', state: 'ended' },
  ]);
  expect(queryByTestId('workspace-member-lead')).not.toBeNull();
  expect(queryByTestId('workspace-member-old')).toBeNull();
  expect(queryByTestId('workspace-member-gone')).toBeNull();
  expect(queryByTestId('workspace-team-K1')).toBeNull();

  const toggle = getByTestId('workspace-show-ended') as HTMLInputElement;
  expect(toggle.closest('label')?.textContent).toContain('Show ended (2)');
  fireEvent.click(toggle);
  expect(queryByTestId('workspace-member-old')).not.toBeNull();
  expect(queryByTestId('workspace-member-gone')).not.toBeNull();
  expect(queryByTestId('workspace-team-K1')).not.toBeNull();
});

test('with nobody ended there is no toggle', () => {
  const { queryByTestId } = sidebar([{ id: 'lead', name: 'Orchestrator', state: 'available' }]);
  expect(queryByTestId('workspace-show-ended')).toBeNull();
});

// What Wash recorded shows on the member: an unreported turn, the asks
// queued for it, and the checkout its last result came from.
test('a member shows unreported work, its queue and its last checkout', () => {
  const f = {
    workspace: {
      id: 'w', name: 'W', state: 'active', plan: [{ id: 'K1', title: 'Timers', state: 'active' }], qa: [],
      members: [{ id: 'lead', name: 'Orchestrator', state: 'available' }, { id: 'red', name: 'Red', state: 'available', node: 'K1', unreported: 'a2' }],
      assignments: [
        { id: 'a1', member_id: 'red', text: 'Review round 1', state: 'completed', identity: { dir: '/w', branch: 'wp-k1', commit: '0123456789abcdef', dirty: true, read_at: 1 } },
        { id: 'a2', member_id: 'red', text: 'Review round 2', state: 'active' },
      ],
      messages: [
        { id: 'm1', sender: 'lead', recipient: 'red', type: 'instruction', body: 'Review B12\nbrief', delivery: 'queued' },
        { id: 'm2', sender: 'lead', recipient: 'red', type: 'progress', body: 'fyi', delivery: 'queued' },
      ],
    },
  } as unknown as agentproto.WorkspaceState;
  const { getByTestId, queryByTestId } = render(() => <WorkspaceSidebar frame={f} selected="" onSelect={() => {}} onAction={() => {}} />);
  expect(getByTestId('workspace-unreported-red').textContent).toContain('Review round 2');
  expect(getByTestId('workspace-queue-red').textContent).toContain('Queued: 1 · Review B12');
  expect(getByTestId('workspace-checkout-red').textContent).toContain('wp-k1 at 0123456789 · dirty');
  expect(queryByTestId('workspace-queue-lead')).toBeNull();
});

test('managed Git status updates independently of the last result and clears after retry', () => {
  const checkout = { branch: 'wash/team/worker', base: 'abc', port_base: 12000, runtime: '/tmp/test' };
  const initial = frame([
    { id: 'dev', name: 'Builder', state: 'available', checkout },
    { id: 'rev', name: 'Reviewer', state: 'available', checkout: { ...checkout, branch: '' } },
  ]);
  Object.assign(initial.workspace!, {
    code_repo: '/work/firmware', target: 'main',
    assignments: [{ member_id: 'dev', identity: { branch: 'feature', commit: 'aaaaaa' } }],
  });
  const path = '/work/firmware-project';
  initial.project_status = { path, state: 'pending' };
  const [value, update] = createSignal(initial);
  const view = render(() => <WorkspaceSidebar frame={value()} selected="" onSelect={() => {}} onAction={() => {}} />);
  const text = (key: string) => view.getByTestId(`workspace-${key}`).textContent!;
  expect(text('git')).toContain('Save pending');
  expect(text('git')).toContain('Target · firmware / main');
  expect(text('worktree-dev')).toContain('Checking');
  update({ ...initial, project_status: { path, state: 'error', error: 'index locked' }, worktrees: {
    dev: { branch: checkout.branch, commit: 'bbbbbb', ahead: 2, behind: 1, untracked: true, backing: 'local' },
    rev: { branch: 'detached', commit: 'aaaaaa', ahead: 0, behind: 0, backing: 'refs/remotes/origin/main' },
  } });
  expect(view.getByRole('alert').textContent).toContain('index locked');
  expect(text('worktree-dev')).toContain('wash/team/worker · bbbbbb');
  expect(text('worktree-dev')).toContain('2 ahead · 1 behind main');
  expect(text('worktree-dev')).toContain('Local only · dirty');
  expect(text('worktree-rev')).toContain('On origin · clean');
  expect(text('checkout-dev')).toContain('Last result: feature at aaaaaa');
  expect(text('worktree-rev')).toContain('Detached · aaaaaa');
  update({ ...initial, project_status: { path, state: 'saved', updated_at: 1000 },
    worktrees: { dev: { ahead: 0, behind: 0, error: 'missing target' } } });
  expect(view.queryByRole('alert')).toBeNull();
  expect(text('git')).toContain('firmware-project · Last saved locally');
  expect(text('worktree-dev')).toBe('Worktree unavailable');
});

test('worker activity, latest review and plan state are independent', () => {
  const f = frame([{ id: 'r', name: 'Reviewer', node: 'K1', state: 'available' }]);
  f.workspace!.verdicts = [
    { member_id: 'r', node: 'K1', text: 'OK', at: 1 },
    { member_id: 'r', node: 'K1', text: 'BLOCK: failed replay', at: 2 },
  ];
  const view = render(() => <WorkspaceSidebar frame={f} selected="" onSelect={() => {}} onAction={() => {}} />);
  expect(view.getByTestId('workspace-activity-r').dataset.activity).toBe('idle');
  expect(view.getByTestId('workspace-team-K1').textContent).toContain('Timers · active');
  expect(view.getByTestId('workspace-member-r').textContent).toContain('Last review: BLOCK: failed replay');
});

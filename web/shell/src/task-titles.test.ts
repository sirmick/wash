import { test } from 'node:test';
import { strict as assert } from 'node:assert';
import { fileLabel, taskTitles, type Task } from './task-titles.ts';

const term: Task = { origin: 'local', appID: 'com.wash.term', instanceID: 'i-1', windowID: 3, title: 'Terminal' };
test('same native title remains distinguishable without inference', () => {
  const wins = [term, { ...term, instanceID: 'i-2', windowID: 7 }];
  assert.deepEqual(
    taskTitles(wins, new Map(), () => ''),
    ['Terminal · 3', 'Terminal · 7'],
  );
});
test('host-scoped labels never replace privileged captions', () => {
  const remote = { ...term, origin: 'other', instanceID: 'other␟i-1' };
  const states = new Map([
    ['local', { titles: { 'i-1': 'Build' } }],
    ['other', { titles: { 'i-1': 'Simulation' } }],
  ]);
  assert.deepEqual(
    taskTitles([term, remote, { ...term, isRoot: true }], states, () => ''),
    ['Build', 'Simulation @other', 'Terminal'],
  );
});
test('file titles use a basename and original mode ignores it', () => {
  const win = { ...term, appID: 'com.wash.edit', title: 'Editor' };
  const path = () => fileLabel({ active: '/tmp/src/main.ts' });
  assert.deepEqual(taskTitles([win], new Map(), path), ['Editor · main.ts']);
  assert.deepEqual(taskTitles([win], new Map([['local', { settings: { original_titles: true } }]]), path), [
    'Editor',
  ]);
});

test('leave other apps in control of their captions', () => {
  const w = { ...term, appID: 'com.wash.test', title: 'wash test' };
  assert.deepEqual(
    taskTitles([w, { ...w, windowID: 4 }], new Map(), () => ''),
    ['wash test', 'wash test'],
  );
});

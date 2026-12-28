import { For, Show, createSignal } from 'solid-js';
import {
  Button,
  Checkbox,
  Chip,
  ConfirmDialog,
  Input,
  Menu,
  MenuItem,
  MenuSeparator,
  Overlay,
  Select,
  tokens,
  type agentproto,
} from '@wash/ui';
import { Clock3, Ellipsis } from 'lucide-solid';

type Task = agentproto.Schedule;
type Controls = { restart: (task: Task) => void; edit: (task: Task) => void; act: (action: string, task: Task) => void };
const modes: [string, string][] = [
  ['continue', 'Continue conversation'],
  ['fresh', 'Start a new session'],
  ['reset', 'Reset context'],
  ['compact', 'Compact context (requires /compact)'],
];
const when = (t: Task) => (t.every ? 'Every ' + t.every : [t.cron, t.timezone].join(' '));
const line = { display: 'flex', 'align-items': 'center', gap: '6px', 'flex-wrap': 'wrap' } as const;
const date = (ms: number) => new Date(ms).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
const status = (t: Task, compact = false) =>
  t.pending
    ? 'Queued'
    : t.paused
      ? 'Paused'
      : t.result === 'Running'
        ? 'Running'
        : 'Next ' +
          (compact ? new Date(t.next).toLocaleTimeString(undefined, { timeStyle: 'short' }) : date(t.next));

export function ScheduleStatus(props: { task: Task; edit: Controls['edit'] }) {
  return (
    <button
      type="button"
      data-wash-hit
      data-testid="schedule-status"
      style={{
        display: 'inline-flex',
        'align-items': 'center',
        gap: '4px',
        font: 'inherit',
        color: tokens.fgMuted,
        background: 'transparent',
        border: 0,
        padding: '0 3px',
        'flex-shrink': 0,
      }}
      title={when(props.task) + ' · ' + status(props.task) + ' · Edit schedule'}
      onClick={() => props.edit(props.task)}
    >
      <Clock3 size={12} />
      <span>{when(props.task)}</span> · <span>{status(props.task, true)}</span>
    </button>
  );
}

export function ScheduleActions(props: Controls & { task: Task; close: () => void; remove: (t: Task) => void }) {
  const pick = (fn: (t: Task) => void) => {
    const task = props.task;
    props.close();
    fn(task);
  };
  return (
    <>
      <MenuItem label="Edit schedule…" onClick={() => pick(props.edit)} />
      <MenuItem
        label={props.task.paused ? 'Resume' : 'Pause'}
        onClick={() => pick((t) => props.act(t.paused ? 'resume' : 'pause', t))}
      />
      <MenuItem
        label="Run now"
        disabled={props.task.result === 'Running' || props.task.pending}
        onClick={() => pick((t) => props.act('run', t))}
      />
      <MenuItem
        label="Restart fresh…"
        disabled={props.task.result === 'Running' || props.task.pending}
        onClick={() => pick(props.restart)}
      />
      <MenuSeparator />
      <MenuItem label="Remove schedule…" onClick={() => pick(props.remove)} />
    </>
  );
}
export function RemoveSchedule(props: { task: Task; cancel: () => void; remove: () => void }) {
  return (
    <ConfirmDialog
      title="Remove schedule?"
      danger
      confirmLabel="Remove schedule"
      onCancel={props.cancel}
      onConfirm={props.remove}
    >
      Stop future runs of “{props.task.name}”.
    </ConfirmDialog>
  );
}

export function ScheduledPane(props: Controls & { tasks: Task[]; open: (task: Task) => void }) {
  const [menu, setMenu] = createSignal<{ id: string; x: number; y: number }>();
  const [remove, setRemove] = createSignal<Task>();
  const active = () => props.tasks.find((t) => t.id === menu()?.id);
  return (
    <section style={{ overflow: 'auto', padding: '8px', font: tokens.type.textMd }}>
      <For
        each={props.tasks}
        fallback={<p>Choose File → Schedule… in an Agent window to set up a recurring task.</p>}
      >
        {(task) => (
          <div
            style={{ ...line, 'flex-wrap': 'nowrap', 'border-bottom': `1px solid ${tokens.borderMenu}` }}
            onContextMenu={(e) => {
              e.preventDefault();
              setMenu({ id: task.id, x: e.clientX, y: e.clientY });
            }}
          >
            <button
              type="button"
              data-wash-hit="subtle"
              style={{
                flex: 1,
                'min-width': 0,
                display: 'grid',
                gap: '4px',
                padding: '9px 6px',
                color: tokens.fg,
                background: 'transparent',
                font: 'inherit',
                border: 0,
                'text-align': 'left',
                'overflow-wrap': 'anywhere',
              }}
              onClick={() => props.open(task)}
            >
              <strong>
                {task.unread ? '● ' : ''}
                {task.name}
              </strong>
              <span style={{ ...line, font: tokens.type.textSm, color: tokens.fgMuted }}>
                <Clock3 size={13} />
                {when(task)} · {status(task)}
              </span>
              <span style={{ ...line, font: tokens.type.textSm, color: tokens.fgMuted }}>
                {modes.find(([id]) => id === task.mode)?.[1] ?? task.mode}
                <Show when={task.last}>
                  {(last) => (
                    <Chip>
                      {task.result} · {date(last())}
                    </Chip>
                  )}
                </Show>
              </span>
            </button>
            <Button
              variant="icon"
              title="Schedule actions"
              aria-label={'Actions for ' + task.name}
              aria-haspopup="menu"
              onClick={(e) => {
                const r = e.currentTarget.getBoundingClientRect();
                setMenu({ id: task.id, x: r.left, y: r.bottom });
              }}
            >
              <Ellipsis size={16} />
            </Button>
          </div>
        )}
      </For>
      <Show when={active()}>
        {(t) => (
          <Menu x={menu()!.x} y={menu()!.y} onDismiss={() => setMenu(undefined)}>
            <ScheduleActions {...props} task={t()} close={() => setMenu(undefined)} remove={setRemove} />
          </Menu>
        )}
      </Show>
      <Show when={remove()} keyed>
        {(t) => (
          <RemoveSchedule
            task={t}
            cancel={() => setRemove(undefined)}
            remove={() => {
              setRemove(undefined);
              props.act('remove', t);
            }}
          />
        )}
      </Show>
    </section>
  );
}

export function ScheduleEditor(props: { task: Task; act: Controls['act']; close: () => void; error: string }) {
  const [draft, set] = createSignal({ ...props.task });
  const patch = (fields: Partial<Task>) => set((t) => ({ ...t, ...fields }));
  const [calendar, change] = createSignal(!!props.task.cron);
  const [removing, setRemoving] = createSignal(false);
  const input = { width: '100%', 'box-sizing': 'border-box' } as const;
  return (
    <Show
      when={!removing()}
      fallback={
        <RemoveSchedule
          task={props.task}
          cancel={() => setRemoving(false)}
          remove={() => {
            setRemoving(false);
            props.act('remove', props.task);
          }}
        />
      }
    >
      <Overlay onDismiss={props.close} innerStyle={{ overflow: 'auto', width: '480px' }}>
        <div style={{ display: 'grid', gap: '10px', font: tokens.type.textMd }}>
          <strong>Recurring task</strong>
          <label>
            Name
            <Input style={input} value={draft().name} onInput={(e) => patch({ name: e.currentTarget.value })} />
          </label>
          <label>
            When
            <Select
              value={calendar() ? 'calendar' : 'interval'}
              options={[
                ['interval', 'Interval'],
                ['calendar', 'Calendar (cron)'],
              ]}
              onChange={(v) => change(v === 'calendar')}
            />
          </label>
          <Show
            when={calendar()}
            fallback={
              <label>
                Every (15m, 2h)
                <Input
                  style={input}
                  value={draft().every ?? ''}
                  onInput={(e) => patch({ every: e.currentTarget.value })}
                />
              </label>
            }
          >
            <label>
              Minute · hour · day · month · weekday
              <Input
                style={input}
                placeholder="0 8 * * 1-5"
                value={draft().cron ?? ''}
                onInput={(e) => patch({ cron: e.currentTarget.value })}
              />
            </label>
            <label>
              Time zone
              <Input
                style={input}
                placeholder="Wash host time"
                value={draft().timezone ?? ''}
                onInput={(e) => patch({ timezone: e.currentTarget.value })}
              />
            </label>
          </Show>
          <label>
            Task
            <textarea
              style={{
                ...input,
                background: tokens.bgInset,
                color: tokens.fg,
                font: tokens.type.textMd,
                padding: '6px',
                border: '1px solid ' + tokens.borderMenu,
                'border-radius': tokens.radiusSm,
              }}
              rows={5}
              value={draft().prompt}
              onInput={(e) => patch({ prompt: e.currentTarget.value })}
            />
          </label>
          <label>
            Between runs
            <Select value={draft().mode} options={modes} onChange={(mode) => patch({ mode })} />
          </label>
          <Show when={draft().mode === 'reset'}>
            <span style={{ color: tokens.fgMuted }}>
              Uses Wash /reset to start a clean conversation here. Previous reports stay in History.
            </span>
          </Show>
          <Checkbox
            checked={!!draft().notify}
            label="Notify me after each run"
            onChange={(notify) => patch({ notify })}
          />
          <Show when={props.error}>
            <span role="alert" style={{ color: tokens.fgDanger }}>
              {props.error}
            </span>
          </Show>
          <div style={line}>
            <Show when={draft().id}>
              <Button variant="danger" onClick={() => setRemoving(true)}>
                Remove schedule…
              </Button>
            </Show>
            <span style={{ flex: 1 }} />
            <Button onClick={props.close}>Cancel</Button>
            <Button
              variant="primary"
              onClick={() =>
                props.act('save', {
                  ...draft(),
                  ...(calendar() ? { every: undefined } : { cron: undefined, timezone: undefined }),
                })
              }
            >
              Save
            </Button>
          </div>
        </div>
      </Overlay>
    </Show>
  );
}

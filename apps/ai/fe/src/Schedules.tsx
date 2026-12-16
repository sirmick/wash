import { For, Show, createSignal } from 'solid-js';
import { Button, Overlay, tokens, type agentproto } from '@wash/ui';
import { Clock3 } from 'lucide-solid';

type Task = agentproto.Schedule;
type Controls = {
  edit: (task: Task) => void;
  act: (action: string, task: Task) => void;
};
const when = (task: Task) => (task.every ? 'Every ' + task.every : [task.cron, task.timezone].join(' '));
const line = { display: 'flex', 'align-items': 'center', gap: '6px', 'flex-wrap': 'wrap' } as const;
const date = (ms: number) => new Date(ms).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });

export function ScheduleStrip(props: Controls & { task: Task }) {
  const task = () => props.task;
  return (
    <div
      style={{
        ...line,
        padding: '4px 8px',
        font: tokens.type.textMd,
        'border-bottom': '1px solid ' + tokens.borderMenu,
      }}
    >
      <Button onClick={() => props.edit(task())}>
        <Clock3 size={14} /> {task().id ? when(task()) : 'Schedule'}
      </Button>
      <Show when={task().id}>
        <span style={{ flex: 1, color: tokens.fgMuted }}>
          {task().pending ? 'Queued' : task().paused ? 'Paused' : 'Next ' + date(task().next)}
        </span>
        <Button onClick={() => props.act(task().paused ? 'resume' : 'pause', task())}>
          {task().paused ? 'Resume' : 'Pause'}
        </Button>
        <Button disabled={task().result === 'Running' || task().pending} onClick={() => props.act('run', task())}>
          Run now
        </Button>
      </Show>
    </div>
  );
}

export function ScheduledPane(props: Controls & { tasks: Task[]; open: (task: Task) => void }) {
  return (
    <section style={{ overflow: 'auto', padding: '12px', font: tokens.type.textMd }}>
      <For each={props.tasks} fallback={<p>Select Schedule in an Agent window to set up a recurring task.</p>}>
        {(task) => (
          <div style={{ 'margin-bottom': '16px' }}>
            <div style={line}>
              <Button onClick={() => props.open(task)}>
                {task.unread ? '● ' : ''}
                {task.name}
              </Button>
              <span>{task.mode}</span>
              <Show when={task.last}>
                {(last) => (
                  <span>
                    {task.result} · {date(last())}
                  </span>
                )}
              </Show>
            </div>
            <ScheduleStrip {...props} task={task} />
          </div>
        )}
      </For>
    </section>
  );
}

export function ScheduleEditor(props: { task: Task; act: Controls['act']; close: () => void; error: string }) {
  const [draft, set] = createSignal({ ...props.task });
  const patch = (fields: Partial<Task>) => set((t) => ({ ...t, ...fields }));
  const [calendar, change] = createSignal(!!props.task.cron);
  const field = {
    color: tokens.fg,
    background: tokens.bgInset,
    border: '1px solid ' + tokens.borderMenu,
    'border-radius': tokens.radiusMd,
    padding: '6px',
    font: tokens.type.textMd,
    width: '100%',
    'box-sizing': 'border-box',
  } as const;
  return (
    <Overlay onDismiss={props.close}>
      <div
        style={{
          display: 'grid',
          gap: '10px',
          width: '50ch',
          'max-width': '80vw',
          'max-height': '80vh',
          overflow: 'auto',
          font: tokens.type.textMd,
        }}
      >
        <strong>Recurring task</strong>
        <label>
          Name
          <input style={field} value={draft().name} onInput={(e) => patch({ name: e.currentTarget.value })} />
        </label>
        <label>
          When
          <select
            style={field}
            value={calendar() ? 'calendar' : 'interval'}
            onChange={(e) => change(e.currentTarget.value === 'calendar')}
          >
            <option value="interval">Interval</option>
            <option value="calendar">Calendar (cron)</option>
          </select>
        </label>
        <Show
          when={calendar()}
          fallback={
            <label>
              Every (15m, 2h)
              <input
                style={field}
                value={draft().every ?? ''}
                onInput={(e) => patch({ every: e.currentTarget.value })}
              />
            </label>
          }
        >
          <label>
            Minute · hour · day · month · weekday
            <input
              style={field}
              placeholder="0 8 * * 1-5"
              value={draft().cron ?? ''}
              onInput={(e) => patch({ cron: e.currentTarget.value })}
            />
          </label>
          <label>
            Time zone
            <input
              style={field}
              placeholder="Wash host time"
              value={draft().timezone ?? ''}
              onInput={(e) => patch({ timezone: e.currentTarget.value })}
            />
          </label>
        </Show>
        <label>
          Task
          <textarea
            style={field}
            rows={5}
            value={draft().prompt}
            onInput={(e) => patch({ prompt: e.currentTarget.value })}
          />
        </label>
        <label>
          Between runs
          <select style={field} value={draft().mode} onChange={(e) => patch({ mode: e.currentTarget.value })}>
            <option value="continue">Continue conversation</option>
            <option value="fresh">Start a new session</option>
            <option value="reset">Reset context</option>
            <option value="compact">Compact context (requires /compact)</option>
          </select>
        </label>
        <Show when={draft().mode === 'reset'}>
          <span style={{ color: tokens.fgMuted }}>Uses Wash /reset to start a clean conversation here. Previous reports stay in History.</span>
        </Show>
        <label>
          <input
            type="checkbox"
            checked={!!draft().notify}
            onChange={(e) => patch({ notify: e.currentTarget.checked })}
          />{' '}
          Notify me after each run
        </label>
        <Show when={props.error}>
          <span role="alert" style={{ color: tokens.fgDanger }}>
            {props.error}
          </span>
        </Show>
        <div style={line}>
          <Show when={draft().id}>
            <Button onClick={() => props.act('remove', draft())}>Remove schedule</Button>
          </Show>
          <span style={{ flex: 1 }} />
          <Button onClick={props.close}>Cancel</Button>
          <Button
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
  );
}

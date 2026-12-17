import { createMemo, createSignal, For, onCleanup, onMount, Show, type Component, type JSX } from 'solid-js';
import {
  Button,
  Input,
  Checkbox,
  Chip,
  Menu,
  MenuBar,
  MenuItem,
  MenuSeparator,
  PaneTabs,
  StatusBar,
  TextDialog,
  ConfirmDialog,
  tokens,
  createAppBus,
  type WashAppProps,
} from '@wash/ui';

interface Member {
  group?: string;
  project?: string;
  title?: string;
  pin?: string;
  brief?: string;
  provider?: string;
  at?: number;
  source?: string;
}
interface Project {
  name: string;
  excluded?: boolean;
}
interface Report {
  kind: 'commander.report';
  members: Record<string, Member>;
  projects: Record<string, Project>;
  settings: {
    automatic: boolean;
    original_titles?: boolean;
    catalog?: string;
    budget_per_hour: number;
    disabled?: string[];
    input_kib: number;
  };
  stats: {
    busy: boolean;
    provider?: string;
    reason?: string;
    last_error?: string;
    used: number;
    last_tick_at?: number;
    briefs: number;
    errors: number;
  };
}

const tabs = ['Summary', 'Activity', 'Window titles'];
const column: JSX.CSSProperties = { display: 'flex', 'flex-direction': 'column', gap: '10px', 'min-width': 0 };
const row: JSX.CSSProperties = { display: 'flex', 'align-items': 'center', gap: '9px', 'flex-wrap': 'wrap' };
const spread: JSX.CSSProperties = { ...row, 'justify-content': 'space-between' };
const subtle: JSX.CSSProperties = { font: tokens.type.textSm, color: tokens.fgMuted };
const box: JSX.CSSProperties = {
  ...column,
  padding: '12px',
  background: tokens.bgInset,
  border: `1px solid ${tokens.borderMenu}`,
  'border-radius': tokens.radiusSm,
};
const at = (timestamp?: number) =>
  timestamp ? new Date(timestamp).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : '—';
const cell: JSX.CSSProperties = {
  display: 'grid',
  'grid-template-columns': 'minmax(0, 2fr) 1fr 1fr',
  gap: '8px',
  'align-items': 'center',
  'text-align': 'left',
  padding: '8px 10px',
  font: tokens.type.textMd,
  border: 'none',
  color: tokens.fg,
  'overflow-wrap': 'anywhere',
};

export const Commander: Component<WashAppProps & { legacy: () => JSX.Element }> = (props) => {
  const [report, setReport] = createSignal<Report>();
  const [preview, setPreview] = createSignal('');
  const [unavailable, setUnavailable] = createSignal(false);
  const [error, setError] = createSignal('');
  const [page, setPage] = createSignal('Summary');
  const [events, setEvents] = createSignal<WashActivityEntry[]>([]);
  const [wins, setWins] = createSignal(window.wash.windows());
  const [selected, setSelected] = createSignal<string>();
  const [editing, setEditing] = createSignal('');
  const [pin, setPin] = createSignal('');
  const [group, setGroup] = createSignal('');
  const [rename, setRename] = createSignal<{ id: string; name: string }>();
  const [remove, setRemove] = createSignal<{ id: string; name: string }>();
  const [context, setContext] = createSignal<{ id: string; x: number; y: number }>();
  const [chosen, setChosen] = createSignal('');
  const view = (p: string) => {
    setPreview('');
    setEditing('');
    setPage(p);
  };
  const inspect = () => {
    view('Summary');
    setPreview('Reading abbreviated inputs…');
    bus.send({ kind: 'commander.inspect' });
  };
  const refresh = () => {
    view('Summary');
    setError('');
    bus.send({ kind: 'commander.refresh' });
  };

  const origin = props.origin || 'local';
  const id = (w: WashWindowInfo) => w.instanceID.split('␟').at(-1)!;
  const windows = createMemo(() => wins().filter((w) => w.origin === origin && w.instanceID !== props.instance));
  const member = (w: WashWindowInfo): Member => report()?.members[id(w)] ?? {};
  const project = (key: string) => report()?.projects[key];
  const stamp = (w: WashWindowInfo) => member(w).pin || w.taskTitle || w.title || w.appID;
  const groups = createMemo(() => {
    const byID = new Map<string, WashWindowInfo[]>();
    for (const key of Object.keys(report()?.projects ?? {})) byID.set(key, []);
    for (const w of windows()) {
      const m = member(w);
      const key = m.project || (m.group ? 'places:' + m.group : '');
      if (!byID.has(key)) byID.set(key, []);
      byID.get(key)!.push(w);
    }
    return [...byID]
      .map(([key, list]) => ({
        key,
        list,
        name:
          project(key)?.name ??
          (key ? 'Linked · ' + stamp(list.find((w) => w.appID === 'com.wash.ai') ?? list[0]) : 'Unassigned'),
        last: Math.max(0, ...list.map((w) => member(w).at ?? 0)),
        attention: list.some((w) => w.attention),
      }))
      .sort(
        (a, b) =>
          Number(b.attention) - Number(a.attention) ||
          b.last - a.last ||
          b.list.length - a.list.length ||
          a.name.localeCompare(b.name),
      );
  });
  const current = () => groups().find((g) => g.key === selected()) ?? groups()[0];
  const eventsFor = (list: WashWindowInfo[]) =>
    events().filter(
      (e) => e.kind !== 'brief' && list.some((w) => e.instance === id(w) || e.intent?.instance_id === id(w)),
    );
  const refreshView = () => bus.send({ kind: 'commander.view' });
  const bus = createAppBus<
    Report | { kind: 'commander.preview'; inputs: unknown[] } | { kind: 'commander.error'; msg: string }
  >(props, {
    onMsg: (m) => {
      if (m.kind === 'commander.report') {
        setReport(m);
        setUnavailable(false);
      }
      if (m.kind === 'commander.preview' && preview())
        setPreview(m.inputs.length ? JSON.stringify(m.inputs, null, 2) : 'No eligible inputs.');
      if (m.kind === 'commander.error') {
        setPreview('');
        setError(m.msg);
      }
    },
    onReconnect: refreshView,
  });
  onMount(() => {
    refreshView();
    const timeout = setTimeout(() => {
      if (!report()) setUnavailable(true);
    }, 2000);
    const off = window.wash.onWindowsChanged(setWins);
    const host = origin === 'local' ? undefined : origin;
    let live = true;
    const tail = window.wash.onActivity((e) => {
      if (e.host === origin || (!e.host && !host)) setEvents((old) => [e, ...old].slice(0, 120));
    });
    void window.wash
      .activityQuery(host, { limit: 120 })
      .then((p) => {
        if (live)
          setEvents((old) =>
            [...old, ...p.entries.filter((e) => !old.some((t) => t.seq === e.seq))]
              .sort((a, b) => b.ts - a.ts)
              .slice(0, 120),
          );
      })
      .catch(() => {
        if (live) setError('Activity history unavailable.');
      });
    onCleanup(() => {
      live = false;
      clearTimeout(timeout);
      off();
      tail();
    });
  });
  function focus(w: WashWindowInfo) {
    window.wash.setViewport(w.viewport.vx, w.viewport.vy);
    if (w.state === 'minimized') window.wash.restoreWindow(w.windowID, w.origin);
    window.wash.focusWindow(w.windowID, w.origin);
  }
  function edit(w: WashWindowInfo) {
    setEditing(id(w));
    setPin(member(w).pin ?? '');
    setGroup(project(member(w).project ?? '')?.name ?? '');
  }
  function change(data: Record<string, unknown>) {
    setError('');
    bus.send({ kind: 'commander.edit', ...data });
  }
  const activity = (list: WashActivityEntry[]) => (
    <For each={list} fallback={<span style={subtle}>No recorded events.</span>}>
      {(e) => (
        <div style={{ ...row, 'border-bottom': `1px solid ${tokens.borderMenu}`, padding: '5px 0' }}>
          <time style={subtle}>{at(e.ts)}</time>
          <span style={{ flex: 1, 'overflow-wrap': 'anywhere' }}>{e.line || e.title || e.kind}</span>
          <span style={subtle}>{e.kind}</span>
        </div>
      )}
    </For>
  );
  const titles = (list: WashWindowInfo[]) => (
    <For each={list} fallback={<span style={subtle}>No open windows.</span>}>
      {(w) => (
        <div style={{ ...column, 'border-bottom': `1px solid ${tokens.borderMenu}`, padding: '6px 0' }}>
          <div
            style={{ ...row, 'flex-wrap': 'nowrap', gap: '4px' }}
            onContextMenu={(e) => {
              e.preventDefault();
              setChosen(id(w));
              setContext({ id: id(w), x: e.clientX, y: e.clientY });
            }}
          >
            <button
              type="button"
              data-wash-hit="subtle"
              title="Double-click to show · Right-click for actions"
              style={{
                flex: 1,
                'min-width': 0,
                'text-align': 'left',
                background: chosen() === id(w) ? tokens.bgRowSelected : 'transparent',
                color: tokens.fg,
                border: 'none',
                padding: '4px',
                font: 'inherit',
                'overflow-wrap': 'anywhere',
              }}
              onClick={() => setChosen(id(w))}
              onDblClick={() => focus(w)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault();
                  focus(w);
                } else if (e.key === 'F2') {
                  e.preventDefault();
                  edit(w);
                }
              }}
            >
              <b>{stamp(w)}</b>{' '}
              <Show when={w.attention}>
                <Chip tone="warning">Needs attention</Chip>
              </Show>
              <span style={{ ...subtle, display: 'block' }}>
                {w.appID.replace('com.wash.', '')} · {w.title} {member(w).pin ? ' · Pinned' : ''}
              </span>
            </button>
            <Button
              variant="icon"
              aria-haspopup="menu"
              aria-label={'Actions for ' + stamp(w)}
              title="Window actions"
              data-testid={`commander-actions-${id(w)}`}
              onClick={(e) => {
                const b = e.currentTarget.getBoundingClientRect();
                setContext({ id: id(w), x: b.left, y: b.bottom });
              }}
            >
              •••
            </Button>
            <Show when={context()?.id === id(w)}>
              <Menu x={context()!.x} y={context()!.y} onDismiss={() => setContext(undefined)}>
                <MenuItem
                  label="Show window"
                  onClick={() => {
                    setContext(undefined);
                    focus(w);
                  }}
                />
                <MenuItem
                  label="Edit title and project…"
                  data-testid={`commander-edit-${id(w)}`}
                  onClick={() => {
                    setContext(undefined);
                    edit(w);
                  }}
                />
              </Menu>
            </Show>
          </div>
          <Show when={editing() === id(w)}>
            <div style={box}>
              <label>
                Taskbar title
                <Input
                  data-testid="commander-pin"
                  value={pin()}
                  placeholder="Automatic"
                  onInput={(e) => setPin((e.currentTarget as HTMLInputElement).value)}
                />
              </label>
              <label>
                Project
                <Input
                  data-testid="commander-group"
                  value={group()}
                  placeholder="New or existing name"
                  onInput={(e) => setGroup((e.currentTarget as HTMLInputElement).value)}
                />
              </label>
              <div style={row}>
                <For each={Object.values(report()?.projects ?? {})}>
                  {(p) => (
                    <Button variant="ghost" onClick={() => setGroup(p.name)}>
                      {p.name}
                    </Button>
                  )}
                </For>
              </div>
              <span style={subtle}>
                Clear a field to restore automatic naming or grouping. Windows stay in place.
              </span>
              <div style={row}>
                <Button
                  variant="primary"
                  data-testid="commander-save"
                  onClick={() => {
                    const old = project(member(w).project ?? '')?.name ?? '';
                    change({
                      instance: id(w),
                      pin: pin().trim(),
                      ...(old === group().trim() ? {} : { project: group().trim() }),
                    });
                    setEditing('');
                  }}
                >
                  Save
                </Button>
                <Button variant="ghost" onClick={() => setEditing('')}>
                  Cancel
                </Button>
              </div>
            </div>
          </Show>
        </div>
      )}
    </For>
  );
  return (
    <main
      style={{
        ...column,
        height: '100%',
        gap: '0px',
        color: tokens.fg,
        background: tokens.bgWindow,
        font: tokens.type.textMd,
      }}
    >
      <Show
        when={report()}
        fallback={
          <Show when={unavailable()} fallback={<div style={box}>Connecting to Commander…</div>}>
            <div style={row}>
              Commander service unavailable. <Button onClick={refreshView}>Reconnect</Button>
            </div>
            {props.legacy()}
          </Show>
        }
      >
        {(r) => (
          <>
            <MenuBar
              testidPrefix="commander-menu"
              menus={[
                {
                  id: 'file',
                  label: 'File',
                  render: (at, close) => (
                    <Menu {...at} onDismiss={close}>
                      <MenuItem
                        label="Refresh briefs"
                        disabled={r().stats.busy}
                        data-testid="commander-refresh"
                        onClick={() => {
                          close();
                          refresh();
                        }}
                      />
                      <MenuItem
                        label="Inspect inputs…"
                        data-testid="commander-inspect"
                        onClick={() => {
                          close();
                          inspect();
                        }}
                      />
                      <MenuSeparator />
                      <MenuItem
                        label="Settings…"
                        onClick={() => {
                          close();
                          window.wash.focusOrLaunch(origin, 'com.wash.settings');
                        }}
                      />
                    </Menu>
                  ),
                },
              ]}
            />
            <PaneTabs label="Commander" pages={tabs} current={page()} select={view} />
            <Show when={rename()} keyed>
              {(item) => (
                <TextDialog
                  label="Project name"
                  value={item.name}
                  maxLength={60}
                  cancel={() => setRename(undefined)}
                  submit={(name) => {
                    change({ project_id: item.id, name });
                    setRename(undefined);
                  }}
                />
              )}
            </Show>
            <Show when={remove()} keyed>
              {(item) => (
                <ConfirmDialog
                  title="Remove empty project?"
                  confirmLabel="Remove"
                  danger
                  onCancel={() => setRemove(undefined)}
                  onConfirm={() => {
                    change({ project_id: item.id, remove: true });
                    setRemove(undefined);
                  }}
                >
                  Remove “{item.name}” from Commander?
                </ConfirmDialog>
              )}
            </Show>
            <div style={{ flex: 1, overflow: 'auto', padding: '14px 18px', 'user-select': 'text' }}>
              <Show when={error()}>
                <p role="alert" style={{ color: tokens.fgDanger }}>
                  {error()}
                </p>
              </Show>
              <Show when={page() === 'Summary'}>
                <div style={column}>
                  <Show
                    when={
                      r().stats.last_error ||
                      r().stats.reason?.startsWith('hosted provider') ||
                      r().stats.reason?.startsWith('provider unavailable')
                    }
                  >
                    <div role="alert" style={{ color: tokens.fgWarning }}>
                      {r().stats.reason?.startsWith('hosted provider')
                        ? 'Remote processing is off. Check Settings → Intelligence → Privacy & data.'
                        : r().stats.last_error || r().stats.reason}
                    </div>
                  </Show>
                  <Show when={preview()}>
                    <div style={box}>
                      <div style={spread}>
                        <b>First batch · local preview</b>
                        <Button onClick={() => setPreview('')}>Dismiss</Button>
                      </div>
                      <span style={subtle}>
                        Refresh reads current inputs again and may include further batches.
                      </span>
                      <pre
                        data-testid="commander-preview"
                        style={{
                          'max-height': '220px',
                          overflow: 'auto',
                          'white-space': 'pre-wrap',
                          font: tokens.type.monoSm,
                        }}
                      >
                        {preview()}
                      </pre>
                    </div>
                  </Show>
                  <div style={{ ...column, gap: '0px', border: `1px solid ${tokens.borderMenu}` }}>
                    <div style={{ ...cell, ...subtle }}>
                      <span>Project</span>
                      <span>Windows</span>
                      <span>Last brief</span>
                    </div>
                    <For
                      each={groups()}
                      fallback={<span style={box}>Open another application to start organizing work.</span>}
                    >
                      {(g) => (
                        <button
                          data-wash-hit
                          style={{
                            ...cell,
                            background: current()?.key === g.key ? tokens.bgRowSelected : 'transparent',
                            cursor: 'pointer',
                          }}
                          onClick={() => {
                            setSelected(g.key);
                            setRename(undefined);
                          }}
                        >
                          <b>
                            {g.name}
                            {g.attention ? ' · Needs input' : ''}
                          </b>
                          <span>{g.list.length}</span>
                          <span>{at(g.last)}</span>
                        </button>
                      )}
                    </For>
                  </div>
                  <Show when={current()}>
                    {(g) => (
                      <>
                        <div style={spread}>
                          <b>{g().name}</b>
                          <Show when={g().key && !g().list.length}>
                            <Button variant="ghost" onClick={() => setRemove({ id: g().key, name: g().name })}>
                              Remove empty project…
                            </Button>
                          </Show>
                          <Show when={project(g().key)}>
                            <div style={row}>
                              <Button
                                variant="ghost"
                                onClick={() => {
                                  setRename({ id: g().key, name: g().name });
                                }}
                              >
                                Rename…
                              </Button>
                              <Checkbox
                                label="Include in briefs"
                                checked={!project(g().key)?.excluded}
                                onChange={(v) => change({ project_id: g().key, excluded: !v })}
                              />
                            </div>
                          </Show>
                        </div>
                        <div style={column}>
                          <b>Generated briefs</b>
                          <For
                            each={g().list.filter((w) => member(w).brief)}
                            fallback={
                              <span style={subtle}>
                                Use File → Inspect inputs before sending window excerpts with File → Refresh
                                briefs.
                              </span>
                            }
                          >
                            {(w) => (
                              <div style={{ 'overflow-wrap': 'anywhere' }}>
                                <b>{stamp(w)}</b> · {member(w).brief}
                                <div style={subtle}>
                                  {member(w).provider} · {member(w).source} · {at(member(w).at)}
                                </div>
                              </div>
                            )}
                          </For>
                        </div>
                        <div
                          style={{
                            display: 'grid',
                            'grid-template-columns': 'repeat(auto-fit,minmax(260px,1fr))',
                            gap: '20px',
                          }}
                        >
                          <div>
                            <b>Related windows</b>
                            {titles(g().list)}
                          </div>
                          <div>
                            <b>Recorded events</b>
                            {activity(eventsFor(g().list).slice(0, 6))}
                          </div>
                        </div>
                      </>
                    )}
                  </Show>
                </div>
              </Show>
              <Show when={page() === 'Activity'}>{activity(events())}</Show>
              <Show when={page() === 'Window titles'}>
                <Checkbox
                  label="Contextual taskbar titles"
                  checked={!r().settings.original_titles}
                  onChange={(v) => bus.send({ kind: 'commander.titles', original_titles: !v })}
                />
                <p style={subtle}>Pinned names take precedence. Application captions stay unchanged.</p>
                {titles(windows())}
              </Show>
            </div>
            <StatusBar style={{ 'justify-content': 'space-between', gap: '12px' }}>
              <span style={{ overflow: 'hidden', 'text-overflow': 'ellipsis' }}>
                {r().settings.automatic ? 'Automatic' : 'Manual'} ·{' '}
                {r().settings.catalog || r().stats.provider || 'One-shot provider'} ·{' '}
                {r().stats.busy ? 'Checking…' : r().stats.last_error || r().stats.reason || 'Ready'}
              </span>
              <span>
                {r().stats.used} / {r().settings.budget_per_hour} requests this hour
              </span>
            </StatusBar>
          </>
        )}
      </Show>
    </main>
  );
};

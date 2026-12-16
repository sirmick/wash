import { createMemo, createSignal, For, onCleanup, onMount, Show, type Component, type JSX } from 'solid-js';
import { Button, Input, tokens, createAppBus, type WashAppProps } from '@wash/ui';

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
  const [rename, setRename] = createSignal('');
  const [name, setName] = createSignal('');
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
          <div style={row}>
            <span style={{ flex: 1, 'overflow-wrap': 'anywhere' }}>
              <b>{stamp(w)}</b>
              {w.attention ? ' · Needs attention' : ''}
              <div style={subtle}>
                {w.appID.replace('com.wash.', '')} · {w.title} {member(w).pin ? ' · Pinned' : ''}
              </div>
            </span>
            <Button variant="ghost" onClick={() => focus(w)}>
              Show
            </Button>
            <Button data-testid={`commander-edit-${id(w)}`} onClick={() => edit(w)}>
              Edit
            </Button>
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
        gap: 0,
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
            <div style={{ ...row, padding: '8px 12px', background: tokens.bgMenu }}>
              <For each={tabs}>
                {(t) => (
                  <Button
                    onClick={() => {
                      setPreview('');
                      setPage(t);
                    }}
                    variant={page() === t ? 'primary' : 'ghost'}
                  >
                    {t}
                  </Button>
                )}
              </For>
              <div style={{ flex: 1 }} />
              <Button variant="ghost" onClick={() => window.wash.focusOrLaunch(origin, 'com.wash.settings')}>
                Settings
              </Button>
            </div>
            <div style={{ flex: 1, overflow: 'auto', padding: '14px 18px', 'user-select': 'text' }}>
              <Show when={error()}>
                <p role="alert" style={{ color: tokens.fgDanger }}>
                  {error()}
                </p>
              </Show>
              <Show when={page() === 'Summary'}>
                <div style={column}>
                  <div style={spread}>
                    <b>Desktop summary</b>
                    <div style={row}>
                      <Button
                        variant="ghost"
                        onClick={() => {
                          setPreview('Reading abbreviated inputs…');
                          bus.send({ kind: 'commander.inspect' });
                        }}
                      >
                        Inspect inputs
                      </Button>
                      <Button
                        variant="primary"
                        data-testid="commander-refresh"
                        disabled={r().stats.busy}
                        onClick={() => {
                          setPreview('');
                          setError('');
                          bus.send({ kind: 'commander.refresh' });
                        }}
                      >
                        {r().stats.busy ? 'Updating…' : 'Refresh briefs'}
                      </Button>
                    </div>
                  </div>
                  <span style={subtle}>
                    Refresh sends abbreviated observations of eligible windows on this host to the selected
                    provider. Raw activity is listed separately.
                  </span>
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
                  <div style={{ ...box, padding: 0, gap: 0 }}>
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
                            setRename('');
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
                            <Button variant="ghost" onClick={() => change({ project_id: g().key, remove: true })}>
                              Remove empty project
                            </Button>
                          </Show>
                          <Show when={project(g().key)}>
                            <div style={row}>
                              <Button
                                variant="ghost"
                                onClick={() => {
                                  setName(g().name);
                                  setRename(g().key);
                                }}
                              >
                                Rename
                              </Button>
                              <label>
                                <input
                                  type="checkbox"
                                  checked={!project(g().key)?.excluded}
                                  onChange={(e) =>
                                    change({ project_id: g().key, excluded: !e.currentTarget.checked })
                                  }
                                />{' '}
                                Include in briefs
                              </label>
                            </div>
                          </Show>
                        </div>
                        <Show when={rename() && rename() === g().key}>
                          <div style={row}>
                            <Input
                              value={name()}
                              onInput={(e) => setName((e.currentTarget as HTMLInputElement).value)}
                            />
                            <Button
                              onClick={() => {
                                change({ project_id: rename(), name: name() });
                                setRename('');
                              }}
                            >
                              Save
                            </Button>
                          </div>
                        </Show>
                        <div style={box}>
                          <b>Generated briefs</b>
                          <For
                            each={g().list.filter((w) => member(w).brief)}
                            fallback={
                              <span style={subtle}>
                                No brief yet. Assign windows manually under Window titles or refresh after
                                configuring Intelligence.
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
                <label>
                  <input
                    type="checkbox"
                    checked={!r().settings.original_titles}
                    onChange={(e) =>
                      bus.send({ kind: 'commander.titles', original_titles: !e.currentTarget.checked })
                    }
                  />{' '}
                  Contextual taskbar titles
                </label>
                <p style={subtle}>Pinned names take precedence. Application captions stay unchanged.</p>
                {titles(windows())}
              </Show>
            </div>
            <div style={{ ...spread, ...subtle, background: tokens.bgMenu, padding: '7px 12px' }}>
              <span>
                {r().settings.automatic ? 'Automatic' : 'Manual'} ·{' '}
                {r().settings.catalog || r().stats.provider || 'One-shot provider'} ·{' '}
                {r().stats.busy ? 'Checking…' : r().stats.last_error || r().stats.reason || 'Ready'}
              </span>
              <span>
                {r().stats.used} / {r().settings.budget_per_hour} requests this hour
              </span>
            </div>
          </>
        )}
      </Show>
    </main>
  );
};

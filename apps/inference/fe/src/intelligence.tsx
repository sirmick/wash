import { createSignal, For, onCleanup, onMount, Show, type Component } from 'solid-js';
import { Button, Input, Row, Section, SmallBtn, tokens, type SettingsPanelProps, type agentproto } from '@wash/ui';

const agentd = 'com.wash.agentd';
const commander = 'com.wash.commander';
type Controls = {
  automatic: boolean;
  hosted: boolean;
  catalog?: string;
  model?: string;
  original_titles?: boolean;
  disabled?: string[];
  input_kib?: number;
  turn_threshold: number;
  interval_sec: number;
  budget_per_hour: number;
  batch_max: number;
};
type Status = {
  settings: Controls;
  stats: {
    busy: boolean;
    reason?: string;
    requests: number;
    used: number;
    briefs: number;
    errors: number;
    input_tokens: number;
    output_tokens: number;
    elapsed_ms: number;
    provider?: string;
    last_error?: string;
    last_tick_at?: number;
  };
};
const style = {
  background: tokens.bgInset,
  color: tokens.fg,
  border: `1px solid ${tokens.borderMenu}`,
  'border-radius': tokens.radiusSm,
  padding: '5px 8px',
  font: tokens.type.textMd,
  'max-width': '100%',
};
const hint = { color: tokens.fgMuted, font: tokens.type.textSm, 'line-height': 1.5 };
const sources = [
  ['agent', 'Agent conversation excerpts'],
  ['terminal', 'Terminal output tails'],
  ['files', 'File and editor paths'],
  ['other', 'Other eligible apps'],
];
const pages = ['Providers', 'Commander', 'Privacy & data', 'Usage'];

export const Intelligence: Component<SettingsPanelProps & { legacy: () => import('solid-js').JSX.Element }> = (
  props,
) => {
  const [page, setPage] = createSignal(pages[0]);
  const [catalogs, setCatalogs] = createSignal<agentproto.CatalogView[]>([]);
  const [saved, setSaved] = createSignal('');
  let saving = '';
  const [interactive, setInteractive] = createSignal('');
  const [model, setModel] = createSignal('');
  const [background, setBackground] = createSignal('');
  const [briefModel, setBriefModel] = createSignal('');
  const [state, setState] = createSignal<Status>();
  const [notice, setNotice] = createSignal('');
  const settings = () => state()?.settings;
  const patch = (data: Partial<Controls>) => {
    setNotice('');
    props.port.send({ kind: 'commander.set', ...data }, commander);
  };
  onMount(() => {
    const off = props.port.onMessage((m) => {
      if (m.kind !== 'intelligence.defaults') return;
      setCatalogs(m.catalogs as agentproto.CatalogView[]);
      setInteractive(String(m.catalog ?? ''));
      setModel(String(m.model ?? ''));
      setNotice(String(m.error ?? ''));
      if (saving === 'interactive') {
        if (!m.error) setSaved('Interactive default saved.');
        saving = '';
      }
    }, agentd);
    const offState = props.port.onMessage((m) => {
      if (m.kind === 'commander.error') setNotice(String(m.msg));
      if (m.kind !== 'state') return;
      const st = m.state as Status;
      if (!st?.settings) return;
      if (!state() || settings()?.catalog !== st.settings.catalog || settings()?.model !== st.settings.model) {
        setBackground(st.settings.catalog ?? '');
        setBriefModel(st.settings.model ?? '');
      }
      if (
        saving === 'brief' &&
        (st.settings.catalog ?? '') === background() &&
        (st.settings.model ?? '') === briefModel()
      ) {
        setSaved('Background default saved.');
        saving = '';
      }
      setState(st);
    }, commander);
    props.port.send({ kind: 'intelligence.defaults' }, agentd);
    props.port.send({ kind: 'subscribe' }, commander);
    onCleanup(() => {
      off();
      offState();
      props.port.send({ kind: 'unsubscribe' }, commander);
    });
  });
  const toggle = (text: string, value: boolean, fn: (on: boolean) => void) => (
    <label data-wash-hit style={{ display: 'flex', gap: '8px', 'align-items': 'center', cursor: 'pointer' }}>
      <input type="checkbox" checked={value} onChange={(e) => fn(e.currentTarget.checked)} />
      {text}
    </label>
  );
  const picker = (isBrief: boolean) => {
    const id = isBrief ? background : interactive,
      setID = isBrief ? setBackground : setInteractive;
    const choice = isBrief ? briefModel : model,
      setChoice = isBrief ? setBriefModel : setModel;
    const catalog = () => catalogs().find((c) => c.id === id());
    return (
      <Section title={isBrief ? 'Background briefs' : 'Interactive agents'}>
        <Row label="Catalog">
          <select
            aria-label={isBrief ? 'Background catalog' : 'Interactive catalog'}
            style={style}
            value={id()}
            onChange={(e) => {
              setSaved('');
              setID(e.currentTarget.value);
              setChoice('');
            }}
          >
            <option value="">{isBrief ? 'Use one-shot provider below' : 'Most recently used'}</option>
            <For each={catalogs()}>
              {(c) => (
                <option value={c.id} disabled={!c.available} selected={c.id === id()}>
                  {c.name}
                  {!c.available ? ' · ' + c.note : ''}
                </option>
              )}
            </For>
          </select>
        </Row>
        <Show when={id()}>
          <Row label="Model">
            <Show
              when={catalog()?.slots?.length}
              fallback={
                <Input
                  value={choice()}
                  placeholder="Adapter default"
                  onInput={(e) => setChoice((e.currentTarget as HTMLInputElement).value)}
                />
              }
            >
              <select style={style} value={choice()} onChange={(e) => setChoice(e.currentTarget.value)}>
                <option value="">Catalog default</option>
                <For each={catalog()?.slots}>
                  {(s) => (
                    <option value={s.slot} selected={choice() === s.slot}>
                      {s.slot} · {s.model}
                    </option>
                  )}
                </For>
              </select>
            </Show>
          </Row>
        </Show>
        <div style={hint}>
          {isBrief
            ? 'Each ACP request starts a fresh adapter in a temporary folder. Wash offers no tools or approvals. Use only trusted adapters, which may have their own tools and remote services.'
            : 'Uses the same default as Agents → Setup. Existing sessions and their permissions stay unchanged.'}
        </div>
        <Button
          disabled={isBrief ? !settings() : !catalogs().length}
          onClick={() => {
            setNotice('');
            saving = isBrief ? 'brief' : 'interactive';
            setSaved('');
            if (isBrief) patch({ catalog: id(), model: choice() });
            else
              props.port.send(
                { kind: 'intelligence.defaults', save: true, catalog: id(), model: choice() },
                agentd,
              );
          }}
        >
          {isBrief ? 'Save background default' : 'Save interactive default'}
        </Button>
      </Section>
    );
  };
  const num = (
    key: 'turn_threshold' | 'interval_sec' | 'input_kib' | 'budget_per_hour',
    values: number[],
    unit: string,
  ) => {
    const value = () => settings()?.[key] ?? 0;
    return (
      <select style={style} value={value()} onChange={(e) => patch({ [key]: Number(e.currentTarget.value) })}>
        <For each={[...new Set([...values, value()])].sort((a, b) => a - b)}>
          {(n) => (
            <option value={n} selected={n === value()}>
              {n} {unit}
            </option>
          )}
        </For>
      </select>
    );
  };
  return (
    <div style={{ display: 'grid', gap: '16px', 'min-width': 0 }}>
      <div style={{ display: 'flex', gap: '4px', 'flex-wrap': 'wrap' }}>
        <For each={pages}>
          {(p) => (
            <button
              data-wash-hit
              style={{
                ...style,
                cursor: 'pointer',
                background: p === page() ? tokens.bgRowSelected : tokens.bgInset,
              }}
              aria-pressed={p === page()}
              onClick={() => setPage(p)}
            >
              {p}
            </button>
          )}
        </For>
      </div>
      <Show when={saved() && !notice() && page() === 'Providers'}>
        <small role="status" style={{ color: tokens.fgMuted }}>
          {saved()}
        </small>
      </Show>
      <Show when={notice()}>
        <span role="alert" style={{ color: tokens.fgDanger }}>
          {notice()}
        </span>
      </Show>
      <Show when={page() === 'Providers'}>
        {picker(false)}
        {picker(true)}
        <details open={!background()}>
          <summary data-wash-hit style={{ cursor: 'pointer' }}>
            One-shot providers and test prompt
          </summary>
          {props.legacy()}
        </details>
      </Show>
      <Show when={page() !== 'Providers' && !settings()}>
        <span>Waiting for Commander…</span>
      </Show>
      <Show when={settings()}>
        {(s) => (
          <>
            <Show when={page() === 'Commander'}>
              <Section title="Commander">
                {toggle('Automatic briefs', s().automatic, (v) => patch({ automatic: v }))}
                <Row label="Check for changes">{num('interval_sec', [60, 300, 900, 1800, 3600], 'seconds')}</Row>
                <Row label="Refresh early after">{num('turn_threshold', [1, 2, 4, 8, 16], 'agent turns')}</Row>
                <Row label="Hourly request limit">{num('budget_per_hour', [5, 10, 20, 40, 80], 'requests')}</Row>
                {toggle('Contextual taskbar titles', !s().original_titles, (v) => patch({ original_titles: !v }))}
                <div style={hint}>
                  Idle checks back off to four times this interval. Unchanged windows use no model calls. Pinned
                  titles take precedence.
                </div>
                <SmallBtn onClick={() => props.port.launch('com.wash.session-summary')}>Open Commander</SmallBtn>
              </Section>
            </Show>
            <Show when={page() === 'Privacy & data'}>
              <Section title="Processing">
                {toggle('Allow remote processing for Commander', s().hosted, (v) => patch({ hosted: v }))}
                <div style={hint}>
                  ACP and CLI providers may send data off this host. With this switch off, only a loopback HTTP
                  endpoint is eligible. Check where your endpoint forwards requests.
                </div>
                <Row label="Excerpt per window">{num('input_kib', [1, 2, 4, 8, 16, 32], 'KiB')}</Row>
              </Section>
              <Section title="Included in briefs">
                <For each={sources}>
                  {([key, name]) =>
                    toggle(name, !s().disabled?.includes(key), (on) => {
                      const disabled = (s().disabled ?? []).filter((x) => x !== key);
                      patch({ disabled: on ? disabled : [...disabled, key] });
                    })
                  }
                </For>
                <div style={hint}>
                  Generated briefs are saved in the activity journal. Exclude individual projects in Commander.
                </div>
              </Section>
            </Show>
            <Show when={page() === 'Usage'}>
              <Section title="Commander activity">
                <Show when={state()?.stats}>
                  {(st) => (
                    <>
                      <Row label="Provider">{st().provider || 'No checks yet'}</Row>
                      <Row label="Status">{st().busy ? 'Checking…' : st().reason || 'Ready'}</Row>
                      <Row label="Current budget">
                        {st().used} / {s().budget_per_hour} requests
                      </Row>
                      <Row label="Since service start">
                        {st().requests} requests · {st().briefs} briefs · {st().errors} errors
                      </Row>
                      <Row label="Reported tokens">
                        {st().input_tokens} in · {st().output_tokens} out
                      </Row>
                      <Row label="Reported runtime">{(st().elapsed_ms / 1000).toFixed(1)} seconds</Row>
                      <div style={hint}>ACP jobs do not report token counts here. {st().last_error}</div>
                    </>
                  )}
                </Show>
              </Section>
            </Show>
          </>
        )}
      </Show>
    </div>
  );
};

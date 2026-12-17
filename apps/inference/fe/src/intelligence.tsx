import { createSignal, For, onCleanup, onMount, Show, type Component } from 'solid-js';
import {
  Button,
  ServiceBadge,
  Input,
  Row,
  Select,
  PaneTabs,
  Checkbox,
  Section,
  SmallBtn,
  tokens,
  type SettingsPanelProps,
  type agentproto,
} from '@wash/ui';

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
    <Checkbox checked={value} label={text} onChange={fn} />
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
          <Select
            aria-label={isBrief ? 'Background catalog' : 'Interactive catalog'}
            value={id()}
            options={[
              ['', isBrief ? 'Use one-shot provider below' : 'Most recently used'],
              ...catalogs().map((c): [string, string, boolean] => [
                c.id,
                c.name + (!c.available && c.note ? ' · ' + c.note : ''),
                !c.available,
              ]),
            ]}
            onChange={(value) => {
              setSaved('');
              setID(value);
              setChoice('');
            }}
          />
        </Row>
        <Show when={catalog()}>
          {(c) => (
            <Row label="Adapter">
              <span>
                <ServiceBadge
                  tone={c().available ? 'on' : 'off'}
                  label={c().available ? 'Available' : c().note || 'Unavailable'}
                />
              </span>
            </Row>
          )}
        </Show>
        <Show when={id()}>
          <Row label="Model">
            <Show
              when={catalog()?.slots?.length}
              fallback={
                <Input
                  value={choice()}
                  placeholder="Adapter default"
                  onInput={(e) => {
                    setSaved('');
                    setChoice(e.currentTarget.value);
                  }}
                />
              }
            >
              <Select
                value={choice()}
                aria-label={isBrief ? 'Background model' : 'Interactive model'}
                options={[
                  ['', 'Catalog default'],
                  ...(catalog()?.slots ?? []).map((s): [string, string] => [s.slot, s.slot + ' · ' + s.model]),
                ]}
                onChange={(v) => {
                  setSaved('');
                  setChoice(v);
                }}
              />
            </Show>
          </Row>
        </Show>
        <div style={{ ...hint, margin: '6px 0' }}>
          {isBrief
            ? 'Fresh sessions use no Wash tools. Trusted adapters can still use their own tools and remote services.'
            : 'Shared with Agents → Setup. Applies to new sessions.'}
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
      <Select
        value={String(value())}
        aria-label={key}
        options={[...new Set([...values, value()])].sort((a, b) => a - b).map((n) => [String(n), n + ' ' + unit])}
        onChange={(v) => patch({ [key]: Number(v) })}
      />
    );
  };
  return (
    <div style={{ display: 'grid', gap: '16px', 'grid-template-columns': 'minmax(0,1fr)', 'min-width': 0 }}>
      <PaneTabs pages={pages} label="Intelligence" current={page()} select={setPage} />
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

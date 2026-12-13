import { createSignal, For, Show, type Component } from 'solid-js';
import { Button, Input, Menu, MenuItem, Select, tokens } from '@wash/ui';
import { fieldStyle, labelStyle } from './Launcher.tsx';

// Codex CLI 0.177.3 GPT catalog defaults and maximum. These are suggestions,
// not capability checks. The active model and provider can change per session.
const presets = [272000, 500000, 872000];
export const contextLabel = (count?: number) => count ? count.toLocaleString('en-US') : 'Adapter default';
const presetOptions: [string, string][] = [
  ['0', 'Adapter default (recommended)'],
  ...presets.map((n): [string, string] => [String(n), contextLabel(n)]),
];
const options: [string, string][] = [...presetOptions, ['custom', 'Custom…']];

const validCount = (value: string) =>
  /^[0-9]+$/.test(value) && Number.isSafeInteger(Number(value)) && Number(value) > 0;

export const CodexContext: Component<{
  tokens?: number;
  onSave: (length: number) => void;
}> = (props) => {
  const [choice, setChoice] = createSignal<string>();
  const [custom, setCustom] = createSignal<string>();
  const saved = () => props.tokens ?? 0;
  const selected = () => choice() ?? (saved() && !presets.includes(saved()) ? 'custom' : String(saved()));
  const value = () => selected() === 'custom' ? custom() ?? String(saved() || '') : selected();
  const valid = () => selected() !== 'custom' ||
    validCount(value());
  return (
    <section style={{ display: 'flex', 'flex-direction': 'column', gap: `${tokens.spaceXs}px` }}>
      <div style={{ display: 'flex', 'align-items': 'end', 'flex-wrap': 'wrap', gap: `${tokens.spaceSm}px` }}>
        <label style={fieldStyle}>
          <span style={labelStyle}>Codex context length (tokens)</span>
          <Select value={selected()} options={options} onChange={setChoice} />
        </label>
        <Show when={selected() === 'custom'}>
          <Input
            aria-label="Custom token count"
            inputmode="numeric"
            placeholder="Tokens"
            value={value()}
            onInput={(e: InputEvent) => setCustom((e.currentTarget as HTMLInputElement).value.trim())}
          />
        </Show>
        <Button
          size="sm"
          disabled={!valid() || Number(value()) === saved()}
          onClick={() => {
            props.onSave(Number(value()));
            setChoice(undefined);
            setCustom(undefined);
          }}
        >Save</Button>
      </div>
      <span style={{ font: tokens.type.textSm, color: tokens.fgMuted }}>
        <Show when={valid()} fallback="Enter a positive whole number.">
          Adapter default follows each model. A fixed size applies to all new and resumed Codex sessions.
        </Show>
      </span>
    </section>
  );
};

export const CodexContextMenu: Component<{
  x: number;
  y: number;
  tokens?: number;
  sessionSize?: number;
  error?: string;
  onSave: (length: number) => void;
  onDismiss: () => void;
}> = (props) => {
  const saved = () => props.tokens ?? 0;
  const [draft, setDraft] = createSignal<string>();
  const custom = () => draft() ?? (saved() && !presets.includes(saved()) ? String(saved()) : '');
  const canSave = () => validCount(custom()) && Number(custom()) !== saved();
  return (
    <Menu x={props.x} y={props.y} onDismiss={props.onDismiss} data-testid="ai-codex-context-menu">
      <div style={{ padding: '4px 10px', font: tokens.type.textSm, color: tokens.fgMuted }}>
        Default for new and resumed Codex sessions
        <Show when={props.sessionSize}>
          <div>This session: {props.sessionSize?.toLocaleString('en-US')} usable tokens</div>
        </Show>
      </div>
      <For each={presetOptions}>
        {([value, label]) => (
          <MenuItem
            label={label}
            trailing={Number(value) === saved() ? <span>✓</span> : undefined}
            onClick={() => Number(value) === saved() ? props.onDismiss() : props.onSave(Number(value))}
          />
        )}
      </For>
      <form
        style={{ display: 'flex', gap: `${tokens.spaceSm}px`, padding: '4px 10px' }}
        onSubmit={(ev) => { ev.preventDefault(); if (canSave()) props.onSave(Number(custom())); }}
        onKeyDown={(ev) => {
          if (ev.key === 'Escape') { ev.stopPropagation(); props.onDismiss(); }
        }}
      >
        <Input
          aria-label="Custom token count"
          inputmode="numeric"
          placeholder="Custom token count"
          value={custom()}
          onInput={(ev: InputEvent) => setDraft((ev.currentTarget as HTMLInputElement).value.trim())}
        />
        <Button size="sm" type="submit" disabled={!canSave()}>Save</Button>
      </form>
      <Show when={props.error}>
        <div role="alert" style={{ padding: '4px 10px', color: tokens.sevWarn }}>{props.error}</div>
      </Show>
    </Menu>
  );
};

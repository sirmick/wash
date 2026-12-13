import { createSignal, Show, type Component } from 'solid-js';
import { Button, Input, Select, tokens } from '@wash/ui';
import { fieldStyle, labelStyle } from './Launcher.tsx';

// Codex CLI 0.177.3 GPT catalog defaults and maximum. These are suggestions,
// not capability checks. The active model and provider can change per session.
const presets = [272000, 500000, 872000];
const options: [string, string][] = [
  ['0', 'Adapter default (recommended)'],
  ...presets.map((n): [string, string] => [String(n), n.toLocaleString('en-US')]),
  ['custom', 'Custom…'],
];

export const CodexContext: Component<{
  tokens?: number;
  /** Present in the Session menu. Zero means no usage report yet. */
  sessionSize?: number;
  onSave: (length: number) => void;
}> = (props) => {
  const [choice, setChoice] = createSignal<string>();
  const [custom, setCustom] = createSignal<string>();
  const saved = () => props.tokens ?? 0;
  const selected = () => choice() ?? (saved() && !presets.includes(saved()) ? 'custom' : String(saved()));
  const value = () => selected() === 'custom' ? custom() ?? String(saved() || '') : selected();
  const valid = () => selected() !== 'custom' ||
    (/^[0-9]+$/.test(value()) && Number.isSafeInteger(Number(value())) && Number(value()) > 0);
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
        >{props.sessionSize === undefined ? 'Save' : 'Save default'}</Button>
      </div>
      <span style={{ font: tokens.type.textSm, color: tokens.fgMuted }}>
        <Show when={valid()} fallback="Enter a positive whole number.">
          Adapter default follows each model. A fixed size applies to all new and resumed Codex sessions.
        </Show>
      </span>
      <Show when={props.sessionSize !== undefined}>
        <div style={{ font: tokens.type.textSm, 'max-width': '48ch' }}>
          <Show when={props.sessionSize}>
            This session has {props.sessionSize?.toLocaleString('en-US')} usable tokens.{' '}
          </Show>
          Saving leaves this session unchanged. To apply the default here, terminate the session and resume it from History.
        </div>
      </Show>
    </section>
  );
};

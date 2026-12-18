// panel-kit — the small set of styled primitives settings panels share:
// Section, Row, ServiceBadge, SmallBtn, Select, Input, Checkbox. Lifted out
// of the settings app once vscode + netd (+ display) each needed the same
// pieces for their app-supplied panels. Input/Checkbox were later lifted
// from the identical inline field style every app had copied. Framework-Solid,
// shipped in the @wash/ui vendor bundle so every panel resolves them via the
// importmap.

import { For, createEffect, splitProps } from 'solid-js';
import type { Component, JSX } from 'solid-js';
import { Search } from 'lucide-solid';
import { tokens } from './tokens';
import { Button, type ButtonProps } from './button';
import { Chip } from './chip';

const sectionTitleStyle: JSX.CSSProperties = {
  font: tokens.type.titleSm,
  opacity: 0.7,
  'text-transform': 'uppercase',
  'letter-spacing': '0.04em',
  'margin-bottom': '8px',
};

/** Section is a titled block in a settings pane. */
export const Section: Component<{ title: string; children: JSX.Element }> = (props) => (
  <div>
    <div style={sectionTitleStyle}>{props.title}</div>
    {props.children}
  </div>
);

/** Row is a label + control grid line. */
export const Row: Component<{ label: string; children: JSX.Element }> = (props) => (
  <div style={{
    display: 'grid',
    'grid-template-columns': 'var(--wash-row-columns, min(140px, 40%) minmax(0, 1fr))',
    gap: '4px 12px',
    'align-items': 'center',
  }}>
    <div style={{ opacity: 0.7, font: tokens.type.textMd }}>{props.label}</div>
    {props.children}
  </div>
);

/** SmallBtn is the compact action button used across panes: `<Button
 *  size="sm">` under the name the settings panels have always used, so
 *  there is one small-button style, not two. The inline-flex + gap is for
 *  an icon beside its label. */
export const SmallBtn: Component<{
  onClick: () => void;
  variant?: ButtonProps['variant'];
  disabled?: boolean;
  'data-testid'?: string;
  title?: string;
  children: JSX.Element;
}> = (props) => (
  <Button
    size="sm"
    variant={props.variant}
    disabled={props.disabled}
    data-testid={props['data-testid']}
    title={props.title}
    onClick={props.onClick}
    style={{ display: 'inline-flex', 'align-items': 'center', gap: '5px' }}
  >
    {props.children}
  </Button>
);

const selectStyle: JSX.CSSProperties = {
  background: tokens.bgMenu,
  color: tokens.fg,
  border: `1px solid ${tokens.borderMenu}`,
  'border-radius': `${tokens.radiusMd}`,
  padding: '4px 8px',
  font: tokens.type.textMd,
  cursor: 'pointer',
  'min-width': 0,
};

/** Select is a styled <select> over [value, label] option pairs. A third
 *  element `true` greys an option out: shown, with its label saying why,
 *  but not choosable.
 *
 *  The value is applied AFTER the options render, and again whenever they
 *  change. A <select> can only hold a value one of its <option>s has, and
 *  when the value and the options arrive in the same update (the Agents
 *  launcher's stack and the roster that lists the stacks), setting the
 *  value first left the browser on the first option: the form held one
 *  stack and showed another, and Start launched the one it did not show. */
export const Select: Component<{
  'aria-label'?: string;
  value: string;
  options: [string, string, boolean?][];
  onChange: (v: string) => void;
  disabled?: boolean;
  'data-testid'?: string;
}> = (props) => {
  let el!: HTMLSelectElement;
  createEffect(() => {
    props.options.length;
    el.value = props.value;
  });
  return (
    <select
      data-wash-field
      ref={el}
      aria-label={props['aria-label']}
      data-testid={props['data-testid']}
      disabled={props.disabled}
      onInput={(e) => props.onChange(e.currentTarget.value)}
      style={{ ...selectStyle, ...(props.disabled ? { opacity: 0.5, cursor: 'default' } : {}) }}
    >
      <For each={props.options}>{([v, l, off]) => <option value={v} disabled={off} selected={v === props.value}>{l}</option>}</For>
    </select>
  );
};

const inputStyle: JSX.CSSProperties = {
  background: tokens.bgInset,
  color: tokens.fg,
  border: `1px solid ${tokens.borderMenu}`,
  'border-radius': `${tokens.radiusSm}`,
  padding: '4px 8px',
  font: tokens.type.textMd,
  'min-width': 0,
  'box-sizing': 'border-box',
};

/**
 * Input is the shared sunken text/number/password/search field — the inline
 * style that every app had copied verbatim. Spreads native input attributes
 * (value, type, placeholder, onInput, disabled, data-testid…); callers extend
 * via `style` (merged last).
 */
export const Input: Component<JSX.InputHTMLAttributes<HTMLInputElement>> = (props) => {
  const [local, rest] = splitProps(props, ['style']);
  return <input data-wash-field {...rest} style={{ ...inputStyle, ...((local.style as JSX.CSSProperties | undefined) ?? {}) }} />;
};

/** Keep focus, keyboard shortcuts and the accessible name on the native
 * field. The wrapper owns toolbar sizing so the field can shrink with it. */
export const SearchField: Component<JSX.InputHTMLAttributes<HTMLInputElement> & {
  'aria-label': string;
  wrapperStyle?: JSX.CSSProperties;
}> = (props) => {
  const [local, rest] = splitProps(props, ['wrapperStyle', 'style']);
  return (
    <label style={{ position: 'relative', display: 'flex', 'min-width': 0, ...local.wrapperStyle }}>
      <Search size={14} aria-hidden="true" style={{
        position: 'absolute', left: '8px', top: '50%', transform: 'translateY(-50%)',
        color: tokens.fgMuted, 'pointer-events': 'none',
      }} />
      <Input {...rest} style={{
        width: '100%', padding: '2px 8px 2px 28px',
        ...(local.style as JSX.CSSProperties),
      }} />
    </label>
  );
};

const checkboxLabelStyle: JSX.CSSProperties = {
  display: 'inline-flex',
  'align-items': 'center',
  gap: '6px',
  font: tokens.type.textMd,
  color: tokens.fg,
  'user-select': 'none',
};

/** Checkbox is the shared label + accent-themed box + text form control. */
export const Checkbox: Component<{
  checked: boolean;
  onChange: (v: boolean) => void;
  label?: JSX.Element;
  disabled?: boolean;
  'data-testid'?: string;
}> = (props) => (
  <label data-wash-hit aria-disabled={props.disabled} style={{ ...checkboxLabelStyle, cursor: props.disabled ? 'default' : 'pointer' }}>
    <input
      data-wash-field
      type="checkbox"
      checked={props.checked}
      disabled={props.disabled}
      data-testid={props['data-testid']}
      onChange={(e) => props.onChange(e.currentTarget.checked)}
      style={{ 'accent-color': tokens.accentBlue, cursor: 'inherit', margin: 0 }}
    />
    {props.label != null ? <span>{props.label}</span> : null}
  </label>
);

const serviceTones = { on: 'success', off: 'neutral', busy: 'warning', absent: 'danger' } as const;

export const ServiceBadge: Component<{ tone: keyof typeof serviceTones; label: string }> = (props) => (
  <Chip data-testid="service-badge" data-tone={props.tone} tone={serviceTones[props.tone]}>
    {props.label}
  </Chip>
);

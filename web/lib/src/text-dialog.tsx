import { onMount, onCleanup, Show, type Component } from 'solid-js';
import { Portal } from 'solid-js/web';
import { Overlay } from './overlay';
import { Input } from './panel-kit';
import { Button } from './button';
import { tokens } from './tokens';

// Taskbar menus can be above a minimized window. Mount outside the window
// stack, and keep the prompt in the desktop's theme.
export const TextDialog: Component<{
  label: string;
  value: string;
  hint?: string;
  action?: string;
  maxLength?: number;
  cancel: () => void;
  submit: (value: string) => void;
}> = (props) => {
  let input!: HTMLInputElement;
  const previous = document.activeElement;
  onMount(() => {
    input.focus();
    input.select();
  });
  onCleanup(() => {
    if (previous instanceof HTMLElement && previous.isConnected) previous.focus();
  });
  return (
    <Portal>
      <div style={{ position: 'fixed', inset: 0, 'z-index': tokens.zModal, 'pointer-events': 'auto' }}>
        <Overlay onDismiss={props.cancel} innerStyle={{ width: '390px', color: tokens.fg }}>
          <form
            role="dialog"
            aria-modal="true"
            aria-label={props.label}
            onSubmit={(e) => {
              e.preventDefault();
              props.submit(input.value);
            }}
            onKeyDown={(e) => {
              e.stopPropagation();
              if (e.key === 'Escape') {
                e.preventDefault();
                props.cancel();
              }
              if (e.key === 'Tab') {
                const controls = e.currentTarget.querySelectorAll<HTMLElement>('input, button');
                const last = controls[controls.length - 1];
                if (e.shiftKey && e.target === input) {
                  e.preventDefault();
                  last.focus();
                } else if (!e.shiftKey && e.target === last) {
                  e.preventDefault();
                  input.focus();
                }
              }
            }}
          >
            <label style={{ display: 'grid', gap: '8px' }}>
              <strong>{props.label}</strong>
              <Input ref={input} value={props.value} maxLength={props.maxLength} autocomplete="off" />
            </label>
            <Show when={props.hint}>
              <p style={{ color: tokens.fgMuted, font: tokens.type.textSm }}>{props.hint}</p>
            </Show>
            <div style={{ display: 'flex', 'justify-content': 'flex-end', gap: '8px', 'margin-top': '14px' }}>
              <Button onClick={props.cancel}>Cancel</Button>
              <Button variant="primary" type="submit">
                {props.action ?? 'Save'}
              </Button>
            </div>
          </form>
        </Overlay>
      </div>
    </Portal>
  );
};

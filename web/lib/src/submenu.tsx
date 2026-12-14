import { createContext, createSignal, onCleanup, onMount, Show, useContext } from 'solid-js';
import type { Component, JSX } from 'solid-js';
import { ChildMenu, Menu, MenuItem, type MenuProps } from './menu';
import { aimingAt, recordPointer, type PointerSample } from './menu-aim';

interface Cascade {
  active: () => HTMLElement | undefined;
  open: (row?: HTMLElement, focus?: boolean) => void;
  child: (el: HTMLElement) => void;
}
const CascadeContext = createContext<Cascade>();

// One dismissal boundary for two separately portalled surfaces.
export const CascadeMenu: Component<MenuProps> = (props) => {
  const [active, setActive] = createSignal<HTMLElement>();
  let parent!: HTMLElement;
  let child: HTMLElement | undefined;
  let pending: ReturnType<typeof setTimeout> | undefined;
  let trail: PointerSample[] = [];
  let candidate: HTMLElement | undefined;
  const cancel = () => {
    clearTimeout(pending);
    pending = undefined;
  };
  const open = (row?: HTMLElement, focus = false) => {
    cancel();
    if (row !== active()) {
      child = undefined;
      setActive(row);
    }
    if (focus) queueMicrotask(() => child?.querySelector<HTMLElement>('input,button:enabled')?.focus());
  };
  const back = () => {
    active()?.focus();
    open();
  };
  onMount(() => {
    const down = (e: PointerEvent) => {
      if (!parent.contains(e.target as Node) && !child?.contains(e.target as Node)) props.onDismiss();
    };
    const move = (e: PointerEvent) => {
      if (e.pointerType === 'touch') return;
      const target = e.target as HTMLElement;
      const t = performance.now();
      trail = recordPointer(trail, { x: e.clientX, y: e.clientY, t });
      if (!parent.contains(target)) return cancel();
      const button = target.closest<HTMLButtonElement>('button');
      const row = button?.matches('[aria-haspopup=menu]:enabled') ? button : undefined;
      if (row === active()) return cancel();
      if (pending && candidate === row) return;
      cancel();
      candidate = row;
      const r = child?.getBoundingClientRect();
      const left = r && r.left < parent.getBoundingClientRect().left;
      const crossing = r && (left
        ? aimingAt(trail.map(p => ({ ...p, x: -p.x })), t, { left: -r.right, top: r.top, bottom: r.bottom })
        : aimingAt(trail, t, r));
      pending = setTimeout(() => open(row?.isConnected ? row : undefined), crossing ? 350 : 110);
    };
    const key = (e: KeyboardEvent) => {
      const target = document.activeElement as HTMLElement | null;
      const inChild = child?.contains(target);
      if (e.key === 'Escape' || (active() && e.key === 'ArrowLeft' && !(target instanceof HTMLInputElement))) {
        if (active()) back();
        else props.onDismiss();
      } else if (e.key === 'ArrowRight' && target && parent.contains(target) && target.matches('[aria-haspopup=menu]')) {
        open(target, true);
      } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        const menu = inChild ? child! : parent;
        const rows = [...menu.querySelectorAll<HTMLElement>('button:enabled')];
        const i = rows.indexOf(target!);
        if (!inChild) open();
        rows[e.key === 'ArrowDown' ? (i + 1) % rows.length : i <= 0 ? rows.length - 1 : i - 1]?.focus();
      } else return;
      e.stopPropagation();
      e.preventDefault();
    };
    document.addEventListener('pointerdown', down, true);
    document.addEventListener('pointermove', move, true);
    document.addEventListener('keydown', key, true);
    onCleanup(() => {
      cancel();
      document.removeEventListener('pointerdown', down, true);
      document.removeEventListener('pointermove', move, true);
      document.removeEventListener('keydown', key, true);
    });
  });
  return <CascadeContext.Provider value={{ active, open, child: el => { child = el; } }}>
    <Menu {...props} cascadeRoot={el => { parent = el; }} onScroll={() => open()} />
  </CascadeContext.Provider>;
};

export const Submenu: Component<{
  label: string; title?: string; disabled?: boolean; 'data-testid'?: string;
  children: (at: { x: number; y: number }) => JSX.Element;
}> = (props) => {
  const cascade = useContext(CascadeContext)!;
  let row!: HTMLButtonElement;
  const expanded = () => cascade.active() === row && !!row;
  onCleanup(() => { if (expanded()) cascade.open(); });
  return <>
    <MenuItem ref={el => { row = el; }} label={props.label} title={props.title} disabled={props.disabled}
      popup={{ expanded: expanded() }} trailing="▸" data-testid={props['data-testid']}
      onClick={() => cascade.open(row, true)} />
    <Show when={expanded()}>
      {(_open) => {
        const rect = row.getBoundingClientRect();
        return <ChildMenu.Provider value={{ row, mount: cascade.child }}>
          {props.children({ x: rect.right, y: rect.top })}
        </ChildMenu.Provider>;
      }}
    </Show>
  </>;
};

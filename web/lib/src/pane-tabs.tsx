import { For, type Component } from 'solid-js';
import { Tab } from './tab';
import { tokens } from './tokens';

// A fixed set of panes, with one keyboard stop for the entire strip.
export const PaneTabs: Component<{
  label: string;
  pages: readonly string[];
  current: string;
  select: (page: string) => void;
}> = (props) => (
  <div
    role="tablist"
    aria-label={props.label}
    style={{
      display: 'flex',
      'align-items': 'flex-end',
      'flex-shrink': 0,
      'overflow-x': 'auto',
      padding: '6px 8px 0',
      background: tokens.bgMenu,
      'border-bottom': `1px solid ${tokens.borderMenu}`,
    }}
  >
    <For each={props.pages}>
      {(page, index) => (
        <Tab
          role="tab"
          active={props.current === page}
          aria-selected={props.current === page}
          tabIndex={props.current === page ? 0 : -1}
          onClick={() => props.select(page)}
          onKeyDown={(e) => {
            const n = props.pages.length;
            const next = { ArrowLeft: (index() + n - 1) % n, ArrowRight: (index() + 1) % n, Home: 0, End: n - 1 }[
              e.key
            ];
            if (next === undefined) return;
            e.preventDefault();
            e.stopPropagation();
            props.select(props.pages[next]);
            e.currentTarget.parentElement?.querySelectorAll<HTMLButtonElement>('[role=tab]')[next]?.focus();
          }}
        >
          {page}
        </Tab>
      )}
    </For>
  </div>
);

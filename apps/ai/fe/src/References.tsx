import { For, Show, createEffect, createMemo, createSignal, onCleanup, type Component } from 'solid-js';
import { Button, Input, Select, WebLink, isWebURL, tokens, washCopyText, type agentproto, type PathHit, type PathResolver } from '@wash/ui';
import { groupReferences, isToolActivity, referenceScanner, sections, toolPath, type Reference } from './reference-index';

type Occurrence = Reference['mentions'][number];

export const References: Component<{
  events: agentproto.Event[];
  resolver: PathResolver;
  cwd?: string;
  onJump: (seq: number) => void;
  onInsert: (text: string) => void;
  onReveal: (token: string) => void;
  onClose: () => void;
}> = (props) => {
  const [search, setSearch] = createSignal('');
  const [source, setSource] = createSignal('conversation');
  const [order, setOrder] = createSignal('recent');
  const [groups, setGroups] = createSignal(new Map<string, Reference>());
  const [interrupted, setInterrupted] = createSignal(false);
  const scan = referenceScanner();
  const mentions = () => {
    const scope = source();
    return props.events.flatMap(e => {
      const tool = isToolActivity(e);
      if (scope === 'tools' && !tool) return [];
      if (scope === 'conversation' && tool) {
        const token = toolPath(e);
        return token ? [{ seq: e.seq, token, explicit: true }] : [];
      }
      return scan(e);
    });
  };
  // Sample live deltas at most once per 150ms. Restarting a debounce
  // timer on every chunk would starve the pane during long replies.
  let timer: ReturnType<typeof setTimeout> | undefined;
  let generation = 0;
  createEffect(() => {
    void props.events;
    props.resolver.epoch();
    source();
    if (timer) return;
    timer = setTimeout(async () => {
      timer = undefined;
      const version = ++generation;
      const all = mentions();
      const paths = [...new Set(all.filter(m => !m.image && !isWebURL(m.token)).map(m => m.token))];
      const hits = new Map<string, PathHit>();
      const resolver = props.resolver;
      const resolved = new Set<string>();
      let offset = 0;
      let partial: ReturnType<typeof setTimeout> | undefined;
      const publish = () => {
        partial = undefined;
        if (version !== generation) return;
        setGroups(groupReferences(all.filter(m => m.image || isWebURL(m.token) || resolved.has(m.token)), hits));
      };
      // Four independent workers. If one batch stalls, the others keep
      // advancing. Coalesce updates so cached lookups render just once.
      const worker = async () => {
        while (offset < paths.length && version === generation) {
          const batch = paths.slice(offset, offset + 64);
          offset += batch.length;
          const found = await resolver.resolve(batch);
          if (version !== generation) return;
          for (const [token, hit] of found) hits.set(token, hit);
          for (const token of batch) if (resolver.answered(token)) resolved.add(token);
          partial ??= setTimeout(publish, 100);
        }
      };
      partial = setTimeout(publish, 100);
      await Promise.all(Array.from({ length: 4 }, worker));
      clearTimeout(partial);
      if (version !== generation) return;
      setInterrupted(resolved.size < paths.length);
      publish();
    }, 150);
  });
  onCleanup(() => { generation++; clearTimeout(timer); });
  const display = (path: string) => props.cwd && path.startsWith(props.cwd + '/') ? path.slice(props.cwd.length + 1) : path;
  const rows = createMemo(() => {
    const q = search().toLowerCase().trim();
    return [...groups().values()].filter(g => !q || g.path.toLowerCase().includes(q)
      || g.mentions.some(m => (m.token + ' ' + (m.label ?? '')).toLowerCase().includes(q)))
      .sort((a, b) => order() === 'recent' ? b.mentions.at(-1)!.seq - a.mentions.at(-1)!.seq : display(a.path).localeCompare(display(b.path)));
  });
  const link = { background: 'transparent', color: tokens.accentBlue, border: 'none', padding: '2px', cursor: 'pointer', font: tokens.type.textSm, 'text-align': 'left' as const, 'overflow-wrap': 'anywhere' as const };
  const open = (m: Occurrence) => m.hit ? props.resolver.open(m.hit) : props.onJump(m.seq);
  const rowStyle = { display: 'flex', gap: '4px', 'align-items': 'center', 'flex-wrap': 'wrap' as const };
  return <aside aria-label="References" style={{ height: '100%', display: 'flex', 'flex-direction': 'column', 'min-height': 0, color: tokens.fg, background: tokens.bgMenu, font: tokens.type.textSm }}>
    <div style={{ padding: '8px', display: 'grid', 'grid-template-columns': 'minmax(0, 1fr)', gap: '6px' }}>
      <div style={rowStyle}><strong style={{ flex: 1 }}>References</strong>
        <Button size="sm" onClick={props.onClose}>Close</Button>
      </div>
      <Input style={{ 'min-width': 0 }} aria-label="Search references" placeholder="Search references…" value={search()} onInput={e => setSearch(e.currentTarget.value)} />
      <div style={rowStyle}>
        <Select value={source()} onChange={setSource} options={[['conversation', 'Conversation + files'], ['tools', 'Tool activity'], ['all', 'All']]} />
        <Select value={order()} onChange={setOrder} options={[['recent', 'Recent'], ['name', 'A–Z']]} />
      </div>
    </div>
    <div style={{ overflow: 'auto', flex: 1, padding: '0 8px 8px' }}>
      <Show when={interrupted()}>
        <Button size="sm" onClick={() => props.resolver.forget()}>Retry interrupted lookups</Button>
      </Show>
      <Show when={rows().length} fallback={interrupted() ? null : <p>No references found</p>}>
        <For each={sections}>{section => {
          const paths = createMemo(() => rows().filter(g => g.section === section).map(g => g.path));
          return <Show when={paths().length}>
            <details open style={{ 'margin-bottom': '12px' }}>
              <summary data-wash-hit style={{ cursor: 'pointer', padding: '5px 0', 'font-weight': 600 }}>{section} · {paths().length}</summary>
              <For each={paths()}>{path => {
                const entries = () => groups().get(path)!.mentions;
                const last = () => entries().at(-1)!;
                const [expanded, setExpanded] = createSignal(false);
                return <div style={{ 'border-top': `1px solid ${tokens.borderMenu}`, padding: '5px 0' }}>
                  <div style={{ display: 'flex', gap: '4px', 'align-items': 'baseline' }}>
                    <div style={{ flex: 1, 'min-width': 0 }}>
                      <Show when={section === 'URLs'} fallback={
                        <button data-wash-hit style={link} title={path} onClick={() => open(last())}>{display(path)}</button>
                      }><WebLink href={path} /></Show>
                    </div>
                    <button data-wash-hit style={{ ...link, color: tokens.fgMuted }} title="Mentions and actions" aria-label={`Mentions and actions for ${display(path)}`} aria-expanded={expanded()}
                      onClick={() => setExpanded(!expanded())}>{entries().length} {expanded() ? '▾' : '▸'}</button>
                  </div>
                  <Show when={expanded()}>
                    <Show when={!last().image}>
                      <div style={rowStyle}>
                        <Button size="sm" onClick={() => void washCopyText(path)}>Copy</Button>
                        <Button size="sm" onClick={() => props.onInsert(path)}>Insert</Button>
                        <Show when={last().hit}><Button size="sm" onClick={() => props.onReveal(last().token)}>Show in Files</Button></Show>
                      </div>
                    </Show>
                    <For each={[...entries()].reverse()}>{m => <div style={rowStyle}>
                      <button data-wash-hit style={link} onClick={() => props.onJump(m.seq)}>↩ Message {m.seq}</button>
                      <Show when={m.hit}><button data-wash-hit style={link} title={m.token} onClick={() => open(m)}>{m.label || m.token}</button></Show>
                      <Show when={!m.hit && m.label}>{m.label}</Show>
                    </div>}</For>
                  </Show>
                </div>;
              }}</For>
            </details>
          </Show>;
        }}</For>
      </Show>
    </div>
  </aside>;
};

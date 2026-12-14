import type { agentproto } from '@wash/ui';
import { For, Show, createEffect, createMemo, createSignal, createUniqueId, on, untrack } from 'solid-js';
import type { Component, JSX } from 'solid-js';
import { Splitter, Tab, tokens } from '@wash/ui';
import type { QuestionAnswers } from '@wash/ui';
import { WorkspaceSidebar } from './WorkspaceSidebar';
import { WorkspaceMemberPanel, type WorkspaceAction } from './WorkspacePanels';
import { WorkspacePlanGraph } from './WorkspacePlanGraph';
import { WorkspaceQA } from './WorkspaceQA';

const MIN_SPLIT = 35;
const MAX_SPLIT = 85;
const SPLIT_KEY = 'wash.agent.workspace.split';
const clamp = (value: number) => Math.max(MIN_SPLIT, Math.min(MAX_SPLIT, value));
const savedSplit = () => {
  try {
    const saved = Number(localStorage.getItem(SPLIT_KEY) ?? 70);
    return Number.isFinite(saved) ? clamp(saved) : 70;
  } catch { return 70; }
};

/** Navigation never replaces the owning session: keeping it mounted preserves
 * its draft, attachments, pending questions and transcript across workspace tabs. */
export const WorkspaceLayout: Component<{
  references?: JSX.Element;
  showReferences?: boolean;
  toggleReferences?: () => void;
  jumpTo?: () => { seq: number } | undefined;
  frame: agentproto.WorkspaceState; result?: agentproto.WorkspaceResult; currentSessionID?: string;
  onAnswer?: (id: string, decision: 'allow' | 'deny', rule?: string, scope?: 'workspace') => void;
  onQuestionAnswer?: (id: string, action: 'accept' | 'decline', answers?: QuestionAnswers) => void;
  onAction: WorkspaceAction; children: JSX.Element;
}> = (props) => {
  let container!: HTMLDivElement;
  let tablist!: HTMLDivElement;
  const prefix = createUniqueId();
  const [split, setSplit] = createSignal(savedSplit());
  const [opened, setOpened] = createSignal<string[]>([]);
  const [active, setActive] = createSignal('conversation');
  const [qaFocus, setQaFocus] = createSignal('');
  const [planFocus, setPlanFocus] = createSignal('');
  const [drafts, setDrafts] = createSignal<Record<string, string>>({});
  const workspace = () => props.frame.workspace;
  const ownMember = createMemo(() => (workspace()?.members ?? []).find((m) => m.session_id === props.currentSessionID)?.id);
  // The Plan tab stands beside Conversation for the whole workspace.
  const tabs = () => ['conversation', 'plan', ...opened()];
  // A member (or this session) waiting on the human carries a dot on its tab.
  const needsYou = (member?: string) => !!member && (
    (props.frame.questions ?? []).some((q) => q.member_id === member)
    || (props.frame.approvals ?? []).some((a) => a.member_id === member)
    || props.frame.activity?.[member] === 'needs-input');
  const dot = (member?: string) => needsYou(member) ? ' ●' : '';
  const label = (id: string) => id === 'conversation' ? `Conversation${dot(ownMember())}` : id === 'plan' ? 'Plan' : id === 'qa' ? 'Questions'
    : `${memberTab((workspace()?.members ?? []).find((m) => m.id === id)) ?? id}${dot(id)}`;
  // Role-only names repeat across packages ("Implementer" twice), so a tab
  // carries the package code unless the name already starts with it.
  function memberTab(m?: { name: string; node?: string }) {
    if (!m) return undefined;
    return m.node && !m.name.startsWith(m.node) ? `${m.node} · ${m.name}` : m.name;
  }
  const select = (id: string) => {
    if (id.startsWith('qa:')) {setQaFocus(id.slice(3));id='qa';}
    if (id.startsWith('plan:')) {setPlanFocus(id.slice(5));id='plan';}
    if (id === ownMember()) id = 'conversation';
    if (id !== 'conversation' && id !== 'plan' && !opened().includes(id)) setOpened([...opened(), id]);
    setActive(id);
  };
  const close = (id: string) => {
    if (id === 'conversation' || id === 'plan') return;
    const index = tabs().indexOf(id);
    if (active() === id) setActive(tabs()[index - 1] ?? 'conversation');
    setOpened(opened().filter((tab) => tab !== id));
  };
  const focusActive = () => tablist?.querySelector<HTMLButtonElement>('[aria-selected="true"]')?.focus();
  const persistSplit = () => {
    try { localStorage.setItem(SPLIT_KEY, String(split())); } catch { /* storage can be disabled */ }
  };
  const workspaceID = createMemo(() => workspace()?.id);
  createEffect(on(workspaceID, () => {
    setOpened([]);
    setActive('conversation');
    setQaFocus('');
    setPlanFocus('');
    setDrafts({});
  }));
  // Membership may change in a snapshot; retired members remain navigable.
  createEffect(() => {
    const members = workspace()?.members ?? [];
    const own = ownMember();
    untrack(() => {
      const valid = opened().filter((id) => id === 'qa' || members.some((m) => m.id === id && id !== own));
      if (valid.length !== opened().length) setOpened(valid);
      if (active() !== 'conversation' && active() !== 'plan' && !valid.includes(active())) setActive('conversation');
    });
  });
  createEffect(on(() => props.jumpTo?.(), target => {
    if (target) setActive('conversation');
  }));
  const sidebar = () => props.showReferences || !!workspace();
  const inspected = createMemo(() => workspace() && active() !== 'conversation' && active() !== 'plan' && active() !== 'qa' ? active() : '');
  createEffect(on([workspaceID, inspected], ([id, memberID]) => {
    // Only the visible member streams events. Also clear any server-side
    // preview restored on reload, when this window starts at Conversation.
    if (id) props.onAction('member_inspect', { member_id: memberID });
  }));
  return <div ref={container} data-testid="workspace-layout" style={{
    flex: 1, 'min-width': 0, 'min-height': 0, display: 'grid', overflow: 'hidden',
    'grid-template-rows': 'minmax(0, 1fr)',
    'grid-template-columns': sidebar() ? `minmax(0, ${split()}fr) 5px minmax(0, ${100 - split()}fr)` : 'minmax(0, 1fr)',
  }}>
    <div data-testid="workspace-main" style={{ 'min-width': 0, 'min-height': 0, display: 'flex', 'flex-direction': 'column' }}>
      <Show when={workspace()}>
        <div ref={tablist} role="tablist" aria-label="Workspace views" style={{ display: 'flex', overflow: 'auto', 'flex-shrink': 0, background: tokens.bgMenu }}>
          <For each={tabs()}>{(id) => <Tab role="tab" id={`${prefix}-tab-${id}`} aria-controls={`${prefix}-panel-${id}`}
            aria-selected={active() === id} tabIndex={active() === id ? 0 : -1} active={active() === id}
            onClick={() => select(id)} onClose={id === 'conversation' || id === 'plan' ? undefined : () => { close(id); focusActive(); }}
            closeTitle={`Close ${label(id)}`} closeTestId={`workspace-close-${id}`}
            onKeyDown={(event) => {
              const keys = ['ArrowLeft', 'ArrowRight', 'Home', 'End', 'Delete'];
              if (!keys.includes(event.key)) return;
              event.preventDefault();
              const all = tabs();
              if (event.key === 'Delete') close(id);
              else if (event.key === 'Home') select(all[0]);
              else if (event.key === 'End') select(all[all.length - 1]);
              else select(all[(all.indexOf(id) + (event.key === 'ArrowRight' ? 1 : all.length - 1)) % all.length]);
              focusActive();
            }}>{label(id)}</Tab>}</For>
        </div>
      </Show>
      <div role={workspace() ? 'tabpanel' : undefined} id={`${prefix}-panel-conversation`}
        aria-labelledby={workspace() ? `${prefix}-tab-conversation` : undefined}
        style={{ flex: 1, 'min-height': 0, display: active() === 'conversation' ? 'flex' : 'none', 'flex-direction': 'column' }}>
        {props.children}
      </div>
      <Show when={workspace() && active() !== 'conversation'}>
        <div role="tabpanel" id={`${prefix}-panel-${active()}`} aria-labelledby={`${prefix}-tab-${active()}`}
          style={{ flex: 1, 'min-height': 0, overflow: 'hidden' }}>
          <Show when={active() === 'qa'} fallback={
          <Show when={active() === 'plan'} fallback={
            <WorkspaceMemberPanel frame={props.frame} result={props.result} memberID={active()}
              draft={drafts()[active()] ?? ''} onDraft={(text) => setDrafts({ ...drafts(), [active()]: text })} onAction={props.onAction} onAnswer={props.onAnswer}
              onQuestionAnswer={props.onQuestionAnswer} onOpenNode={(id) => select(`plan:${id}`)} />
          }><WorkspacePlanGraph frame={props.frame} focus={planFocus()} onSelect={select} /></Show>
          }><div data-testid="workspace-qa" style={{height:'100%', overflow:'auto', padding:`${tokens.spaceMd}px`, 'box-sizing':'border-box'}}><Show when={workspace()?.qa_dir} fallback={<p style={{color:tokens.fgMuted}}>No QA directory configured.</p>}>
              <p data-testid="workspace-qa-path" style={{color:tokens.fgMuted,'overflow-wrap':'anywhere'}}>{workspace()?.qa_dir}</p>
            </Show>
            <Show when={props.frame.qa_document_status?.state === 'error'}><p>QA records are saved, but the Markdown file could not be updated: {props.frame.qa_document_status?.error}</p></Show>
            <Show when={props.frame.qa_document_status?.state === 'saved'}><p style={{color:tokens.fgMuted}}>QA thread files saved.</p></Show>
            <WorkspaceQA frame={props.frame} result={props.result} onAction={props.onAction} focus={active() === 'qa' ? qaFocus() : ''} /></div></Show>
        </div>
      </Show>
    </div>
    <Show when={sidebar()}>
      <div role="separator" aria-label={props.showReferences ? 'Resize references sidebar' : 'Resize workspace sidebar'} aria-orientation="vertical" tabIndex={0}
        aria-valuemin={MIN_SPLIT} aria-valuemax={MAX_SPLIT} aria-valuenow={Math.round(split())}
        aria-valuetext={`${Math.round(100 - split())}% sidebar width`}
        data-testid="workspace-splitter" onKeyDown={(event) => {
          if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
          event.preventDefault();
          setSplit(event.key === 'Home' ? MIN_SPLIT : event.key === 'End' ? MAX_SPLIT : clamp(split() + (event.key === 'ArrowLeft' ? -2 : 2)));
          persistSplit();
        }}>
        <Splitter container={container} thickness={5} min={MIN_SPLIT} max={MAX_SPLIT} onChange={setSplit} onCommit={persistSplit} />
      </div>
      <div style={{ display: 'grid', 'grid-template-rows': 'auto minmax(0, 1fr)', 'min-width': 0 }}>
        <div style={{ display: 'flex', overflow: 'auto', background: tokens.bgMenu }}>
          <Show when={workspace() && props.toggleReferences}>
            <Tab active={!props.showReferences} onClick={() => props.showReferences && props.toggleReferences?.()}>Workspace</Tab>
            <Tab active={!!props.showReferences} onClick={() => !props.showReferences && props.toggleReferences?.()}>References</Tab>
          </Show>
        </div>
        <Show when={props.showReferences} fallback={
          <WorkspaceSidebar frame={props.frame} result={props.result} selected={active() === 'conversation' ? ownMember() ?? '' : active()}
            onSelect={select} onAction={props.onAction} />
        }>{props.references}</Show>
      </div>
    </Show>
  </div>;
};

import { For, Show, createMemo, createSignal } from 'solid-js';
import type { Component } from 'solid-js';
import { Button, Checkbox, tokens, agentActivityLabel, agentActivityColor, agentActivityPulses } from '@wash/ui';
import type { agentproto } from '@wash/ui';

export const WorkspaceSidebar: Component<{
  frame: agentproto.WorkspaceState;
  result?: agentproto.WorkspaceResult;
  selected: string;
  onSelect: (id: string) => void;
  onAction: (name: string, args: agentproto.WorkspaceActionArgs) => void;
}> = (props) => {
  const w = () => props.frame.workspace!;
  const project = () => props.frame.project_status;
  const repoName = (path: string) => path.split('/').filter(Boolean).pop() ?? path;
  const shortBranch = (name: string) => name.replace(/^wash\/[0-9a-f]{32}\/([0-9a-f]{10})[0-9a-f]{22}$/, 'wash/…/$1');
  const live = (m: agentproto.Member) => props.frame.worktrees?.[m.id];
  const backing = (ref?: string) => ref === 'local' ? 'Local only'
    : ref?.startsWith('refs/remotes/') ? 'On ' + ref.split('/')[2] : 'Remote unknown';
  const verdict = (m: agentproto.Member) => [...(w().verdicts ?? [])].reverse().find(v => v.member_id === m.id && v.node === m.node);
  const decisions = createMemo(() => (w().messages ?? []).filter((m) => m.type === 'decision_request' && m.delivery === 'recorded'));
  // A decision asked on a QA thread also puts the thread awaiting-owner; the
  // question stands for both, so the thread is listed only without one.
  const ownerThreads = createMemo(() => (w().qa ?? []).filter(q => q.state === 'awaiting-owner' && !decisions().some(m => m.thread_id === q.id)));
  const questions = () => props.frame.questions ?? [];
  const needsAttention = () => (props.frame.approvals?.length ?? 0) + questions().length + ownerThreads().length + (props.frame.qa_document_status?.state === 'error' ? 1 : 0);
  const label = (id: string) => id === 'human' ? 'You' : (w().members ?? []).find((m) => m.id === id)?.name ?? id;
  const activity = (m: agentproto.Member) => m.state !== 'available' ? m.state : props.frame.activity?.[m.id] ?? (m.waiting ? 'waiting-message' : 'idle');
  // agentd's usage map already holds each member's checkpoint when its
  // session is not reporting live.
  const usage = (m: agentproto.Member) => props.frame.usage?.[m.id];
  const count = (n: number) => n.toLocaleString('en-US');
  // "CT1 · Console input-flood test": a plan node's id with its title; a
  // code alone is what made the sidebar cryptic.
  const pkg = (code: string) => { const t = (w().plan ?? []).find((n) => n.id === code)?.title; return t ? `${code} · ${t}` : code; };
  // Two levels: members on no node (orchestrator, architect) first, then
  // one group per plan node in first-seen order. Groups are keyed by code
  // STRINGS and rows are the members' own objects, so a frame update keeps
  // the rendered rows (a live activity dot) rather than rebuilding them.
  // Ended members are hidden unless asked for: a long run ends dozens, and
  // they buried the team that is still working. Their conversations stay
  // reachable here, and in History.
  const [showEnded, setShowEnded] = createSignal(false);
  const endedCount = () => (w().members ?? []).filter((m) => m.state === 'ended').length;
  const team = () => (w().members ?? []).filter((m) => showEnded() || m.state !== 'ended');
  const teamCodes = createMemo(() => {
    const order: string[] = [];
    for (const m of team()) {
      const code = m.node ?? '';
      if (!order.includes(code)) order.push(code);
    }
    return order.sort((a, b) => (a === '' ? -1 : b === '' ? 1 : 0));
  }, undefined, { equals: (a, b) => a.length === b.length && a.every((c, i) => c === b[i]) });
  const membersOf = (code: string) => team().filter((m) => (m.node ?? '') === code);
  // What a member has waiting, and the checkout its last result came from,
  // as Wash recorded them: queued asks were invisible (WASH-R29), and a
  // result's commit was only what the member typed.
  const queued = (m: agentproto.Member) => (w().messages ?? []).filter((msg) =>
    msg.recipient === m.id && msg.delivery === 'queued' && (msg.type === 'instruction' || msg.type === 'question'));
  const lastReport = (m: agentproto.Member) => [...(w().assignments ?? [])].reverse().find((a) => a.member_id === m.id && a.identity);
  const checkout = (id: agentproto.Identity) => id.unavailable ? `no git identity (${id.unavailable})`
    : `${id.branch} at ${(id.commit ?? '').slice(0, 10)}${id.dirty || id.untracked ? ' · dirty' : ''}`;
  const unreported = (m: agentproto.Member) => (w().assignments ?? []).find((a) => a.id === m.unreported);
  const heading = { font: tokens.type.titleSm, padding: `${tokens.spaceSm}px 0` };
  return (
    <aside data-testid="workspace-sidebar" aria-label="Agent workspace" style={{
      'min-width': 0, width: '100%', 'overflow-wrap': 'anywhere',
      overflow: 'auto', 'overscroll-behavior': 'contain', 'min-height': 0,
      'border-left': `1px solid ${tokens.borderMenu}`, background: tokens.bgInset,
      padding: `${tokens.spaceMd}px`, 'box-sizing': 'border-box',
    }}>
      <style>{`
        @keyframes wash-workspace-pulse { 0%, 100% { opacity: 1; } 50% { opacity: .35; } }
        .wash-workspace-activity[data-pulse="true"] { animation: wash-workspace-pulse 1.6s ease-in-out infinite; }
        @media (prefers-reduced-motion: reduce) { .wash-workspace-activity[data-pulse="true"] { animation: none; } }
      `}</style>
      <div style={heading}>{w().name} <Show when={w().state !== 'active'}>· {w().state}</Show></div>
      <Show when={w().code_repo}>{(code) => (
        <div data-testid="workspace-git" style={{ color: tokens.fgMuted, font: tokens.type.textSm, 'padding-bottom': `${tokens.spaceMd}px` }}>
          <Show when={project()}>{(save) => (
            <div title={save().path}>
              Project · {repoName(save().path)} · <Show when={save().state !== 'error'} fallback={
                <span role="alert" style={{ color: tokens.accentRed }}>Save failed · retrying<br />{save().error}</span>
              }>
                {save().state === 'saved' && save().updated_at
                  ? 'Last saved locally ' + new Date(save().updated_at!).toLocaleTimeString()
                  : 'Save pending'}
              </Show>
            </div>
          )}</Show>
          <div title={code()}>Target · {repoName(code())} / {w().target}</div>
        </div>
      )}</Show>
      <Show when={props.result?.error}><div role="alert">{props.result?.error}</div></Show>
      <Show when={needsAttention() > 0}>
        <section data-testid="workspace-attention" aria-label="Needs you">
          <div style={heading}>Needs you</div>
          <Show when={props.frame.qa_document_status?.state === 'error'}>
            <button data-wash-hit type="button" role="alert" data-testid="workspace-qa-save-error" onClick={() => props.onSelect('qa')} style={{color:tokens.accentRed, 'text-align':'left'}}>
              QA files could not be saved: {props.frame.qa_document_status?.error}
            </button>
          </Show>
          <For each={props.frame.approvals ?? []}>{ask => (
            <Button data-testid={`workspace-approval-${ask.id}`} onClick={() => props.onSelect(ask.member_id)}>
              {label(ask.member_id)} · Approval needed: {ask.tool} {ask.subject || ask.detail}
            </Button>
          )}</For>
          <For each={ownerThreads()}>{q => (
            <Button onClick={() => props.onSelect(`qa:${q.id}`)}>{pkg(q.node)} · Owner question: {q.title}</Button>
          )}</For>
          {/* Questions are answered in the asker's tab, where they are
              pinned above its composer; here they are a way there. */}
          <For each={questions()}>{(q) => (
            <Button data-testid={`workspace-question-for-${q.id}`} onClick={() => props.onSelect(q.member_id ?? '')}>
              {label(q.member_id ?? '')} · Question: {q.set.title || q.set.questions?.[0]?.question}
            </Button>
          )}</For>
        </section>
      </Show>
      <Button data-testid="workspace-plan-link" onClick={() => props.onSelect('plan')}>
        Plan · {(w().plan ?? []).filter((n) => n.state === 'done').length}/{(w().plan ?? []).length} done
      </Button>
      <Button data-testid="workspace-qa-link" onClick={() => props.onSelect('qa')}>
        Questions · {(w().qa ?? []).filter(q => q.state !== 'resolved').length} open
      </Button>
      <For each={(w().qa ?? []).filter(q => q.state !== 'resolved')}>{q => (
        <button data-wash-hit type="button" data-testid={`workspace-question-${q.id}`} onClick={() => props.onSelect(`qa:${q.id}`)} style={{ display: 'block', width: '100%', 'text-align': 'left', background: 'transparent', color: tokens.fg, border: 'none', padding: `${tokens.spaceSm}px` }}>
          {q.blocking ? '⏳ ' : ''}{q.title}
          <small style={{ display: 'block', color: tokens.fgMuted }}>{pkg(q.node)}</small>
          <small style={{ display: 'block', color: tokens.fgMuted }}>{q.state} · {label(q.assignee)}</small>
        </button>
      )}</For>
      <div style={{ ...heading, display: 'flex', 'align-items': 'center', gap: `${tokens.spaceMd}px` }}>
        <span>Team</span>
        <Show when={endedCount() > 0}>
          <span style={{ 'margin-left': 'auto', font: tokens.type.textSm }}>
            <Checkbox data-testid="workspace-show-ended" checked={showEnded()} onChange={setShowEnded} label={`Show ended (${endedCount()})`} />
          </span>
        </Show>
      </div>
      <For each={teamCodes()}>{(code) => (
        <section data-testid={`workspace-team-${code || 'coordination'}`} aria-label={code ? pkg(code) : 'Coordination'}
          style={{ 'margin-left': code ? `${tokens.spaceMd}px` : '0' }}>
          <Show when={code}>
            <div style={{ font: tokens.type.textMd, 'font-weight': 600, padding: `${tokens.spaceSm}px 0 0`, 'margin-left': `-${tokens.spaceMd}px` }}>{pkg(code)}
              <Show when={w().plan?.find(n => n.id === code)?.state}>{state => (
                <small style={{ color: tokens.fgMuted }}> · {state()}</small>
              )}</Show>
            </div>
          </Show>
          <For each={membersOf(code)}>{(m) => (
        <button data-wash-hit type="button" data-testid={`workspace-member-${m.id}`} onClick={() => props.onSelect(m.id)} style={{
          display: 'block', width: '100%', 'text-align': 'left', padding: `${tokens.spaceSm}px`,
          background: props.selected === m.id ? tokens.bgWindow : 'transparent', color: tokens.fg,
          border: `1px solid ${props.selected === m.id ? tokens.borderMenu : 'transparent'}`, cursor: 'pointer',
        }}>
          <div style={{ display: 'flex', 'align-items': 'center', gap: `${tokens.spaceSm}px` }}>
            <span aria-hidden="true" class="wash-workspace-activity" data-testid={`workspace-activity-${m.id}`} data-activity={activity(m)} data-pulse={agentActivityPulses(activity(m)) ? 'true' : 'false'} style={{
              display: 'inline-block', width: '8px', height: '8px', 'border-radius': '50%', 'flex-shrink': 0, background: agentActivityColor(activity(m)),
            }} />
            <span>{m.emoji} {m.name}</span>
          </div>
          <small data-testid={`workspace-activity-label-${m.id}`} style={{ color: agentActivityColor(activity(m)) }}>{agentActivityLabel(activity(m))}</small>
          <Show when={props.frame.activity_detail?.[m.id] && (activity(m) === 'tool' || activity(m) === 'background')}>
            <div title={props.frame.activity_detail?.[m.id]} style={{ overflow: 'hidden', 'text-overflow': 'ellipsis', 'white-space': 'nowrap' }}>{props.frame.activity_detail?.[m.id]}</div>
          </Show>
          <div data-testid={`workspace-usage-${m.id}`} style={{ color: tokens.fgMuted, 'font-variant-numeric': 'tabular-nums' }}>
            <Show when={usage(m)} fallback={<small>Context tokens not reported</small>}>{(u) => (
              <small title="Provider-reported context usage, not cumulative or billed tokens">
                Context: {count(u().used)}<Show when={u().size > 0}> / {count(u().size)}</Show> tokens
              </small>
            )}</Show>
          </div>
          <Show when={verdict(m)}>{v => (
            <div title={v().text} style={{ overflow: 'hidden', 'text-overflow': 'ellipsis', 'white-space': 'nowrap' }}>
              Last review: {v().text}
            </div>
          )}</Show>
          <Show when={m.status}><div>{m.status}</div></Show>
          <Show when={m.waiting}><small style={{ color: tokens.fgMuted }}>{m.waiting}</small></Show>
          <Show when={m.unreported}>
            <div data-testid={`workspace-unreported-${m.id}`} style={{ color: tokens.accentRed }}>
              <small>Unreported: ended its turn with {unreported(m)?.text ?? m.unreported} open</small>
            </div>
          </Show>
          <Show when={queued(m).length > 0}>
            <div data-testid={`workspace-queue-${m.id}`} title={queued(m).map((q) => q.body.split('\n')[0]).join('\n')} style={{ color: tokens.fgMuted }}>
              <small>Queued: {queued(m).length} · {queued(m)[0].body.split('\n')[0]}</small>
            </div>
          </Show>
          <Show when={m.checkout && m.state !== 'ended'}>
            <div data-testid={`workspace-worktree-${m.id}`} style={{ color: tokens.fgMuted, 'font-variant-numeric': 'tabular-nums' }}>
              <Show when={live(m)} fallback={<small>{m.state === 'failed' ? 'Launch failed' : 'Checking worktree…'}</small>}>{(git) => (
                <small title={git().error || [m.cwd, git().branch, git().commit].join('\n')}>
                  <Show when={!git().error} fallback={<span style={{ color: tokens.accentRed }}>Worktree unavailable</span>}>
                    {git().branch === 'detached' ? 'Detached' : shortBranch(git().branch ?? '')} · {git().commit?.slice(0, 10)}
                    <br />{git().ahead} ahead · {git().behind} behind {w().target}
                    <br /><span title={`Based on local remote-tracking refs, without fetching. ${git().backing?.startsWith('refs/') ? git().backing : ''}`}>
                      {backing(git().backing)}
                    </span>
                    <Show when={git().dirty || git().untracked} fallback=" · clean">
                      <span style={{ color: tokens.accentRed }}> · dirty</span>
                    </Show>
                  </Show>
                </small>
              )}</Show>
            </div>
          </Show>
          <Show when={lastReport(m)?.identity}>{(id) => (
            <div data-testid={`workspace-checkout-${m.id}`} title={id().commit} style={{ color: id().dirty || id().untracked || id().unavailable ? tokens.accentRed : tokens.fgMuted, 'font-variant-numeric': 'tabular-nums' }}>
              <small>Last result: {checkout(id())}</small>
            </div>
          )}</Show>
        </button>
          )}</For>
        </section>
      )}</For>
      <details>
        <summary data-wash-hit style={heading}>Messages</summary>
        <For each={(w().messages ?? []).slice(-80)}>{(msg) => (
          <div style={{ padding: `${tokens.spaceSm}px 0`, 'overflow-wrap': 'anywhere' }}>
            <small>{label(msg.sender)} → {label(msg.recipient)} · {msg.type} · {msg.delivery}</small>
            <div style={{ 'white-space': 'pre-wrap' }}>{msg.body}</div>
          </div>
        )}</For>
      </details>
    </aside>
  );
};

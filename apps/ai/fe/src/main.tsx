// Shared bundle for two surfaces: the singleton Agents manager renders the
// roster/history/launcher; an Agent controller renders one AgentSession.
// The custom element names the role; agentd remains authoritative for both
// stores.

import { For, Show, createEffect, createMemo, createSignal, onCleanup, onMount } from 'solid-js';
import { applyWorkspacePatch } from './workspace-patch';
import { pathProbes } from './path-probes';
import { ScheduleEditor, ScheduledPane, ScheduleActions, ScheduleStatus, RemoveSchedule } from './Schedules';
import { References } from './References';
import { WorkspaceLayout } from './WorkspaceLayout';
import { HistoryPanel, historyAction, historySignature } from './HistoryPanel.tsx';
import { defaultCatalog, defaultCwd } from './default-catalog.ts';
import { Launcher, startMessage, emptyForm, labelStyle, type LaunchForm } from './Launcher.tsx';
import { CodexContext, CodexContextMenu, contextLabel } from './CodexContext.tsx';
import { CatalogPane, type CatalogResult } from './CatalogPane.tsx';
import { Connections, type KeyResult } from './Connections.tsx';
import { Permissions, type PolicyResult } from './Permissions.tsx';
import { isStaleTranscript } from './transcript-guard.ts';
import { applyUsagePatch } from './usage-patch.ts';
import { isManagerElement } from './role.ts';
import { reconnectRequests } from './reconnect.ts';
import type { Component } from 'solid-js';
import {
  createFileClient, pathResolver, AgentRoster, AgentSession, Button, ConfirmDialog, FilePicker, Input, Menu, MenuBar, CascadeMenu, Submenu, MenuItem, MenuPicker, MenuSeparator,
  Overlay, PLACES_AGENT, PlacesBar, Select, Splitter, Tab,
  agentproto, applyAgentEvent, createAppBus, defineWashApp, kbdStyle, mergeAgentEvents, tokens, TranscriptHeld, washCopyText,
} from '@wash/ui';
import type { PlacesView } from '@wash/ui';
import type {
  AgentStatus, PathHit, PathLinks, QuestionAnswers,
} from '@wash/ui';

/** What this window's backend sends besides agentd's pushes, which it
 *  relays as they are (apps/ai/be/app.go). */
type WindowMessage =
  | { kind: 'autostart'; agent: string; cwd: string }
  | { kind: 'started'; key: string }
  | { kind: 'restore_failed' }
  | { kind: 'draft'; text: string }
  | { kind: 'path_probe_ok'; id: string; hits: PathHit[] }
  | { kind: 'confirm_close' }
  // This window's Places group (docs/PLACES.md).
  | { kind: 'places'; group: string; members: Record<string, string> };
type Incoming = agentproto.AgentdPush | WindowMessage;

/** What only this window's backend handles; everything else is an agentd
 *  request it relays. */
type WindowRequest =
  | { kind: 'restore'; key: string }
  | { kind: 'detach' }
  | { kind: 'terminate' }
  | { kind: 'save_transcript'; path: string; text: string }
  | { kind: 'open_terminal' | 'open_file_manager' | 'open_text_editor'; cwd: string }
  // This window's own editor (apps/ai/be/editor.go): the transcript's file
  // links, resolved against the session's folder, and where they open.
  | { kind: 'path_probe'; id: string; paths: string[] }
  | { kind: 'editor_show'; token?: string; reveal?: boolean }
  // The Places bar (docs/PLACES.md): bring the group's window of target
  // forward, or open one in the session's folder and bind it.
  | { kind: 'places_click'; target: string }
  | { kind: 'open_agents' };

/** The roster as this window holds it: empty until agentd's first push. */
type RosterView = Partial<agentproto.State>;

interface PersistedState {
  session_key?: string;
}

const App: Component<{ instance: string; host: HTMLElement; origin: string }> = (props) => {
  // The element says which surface this is: it survives a browser reload,
  // which remounts the FE without any startup message.
  const role = (): 'session' | 'manager' => (isManagerElement(props.host.tagName) ? 'manager' : 'session');
  const [events, setEvents] = createSignal<agentproto.Event[]>([]);
  const [workspaceFrame, setWorkspaceFrame] = createSignal<agentproto.WorkspaceState>({ kind: 'workspace_state', key: '', sequence: 0, workspace: null });
  const [workspaceResult, setWorkspaceResult] = createSignal<agentproto.WorkspaceResult>();
  // One replay request in flight at a time; the snapshot clears it.
  let resyncPending = false;
  // How much of the transcript we hold, so a reconnect asks only for the rest.
  const held = new TranscriptHeld();
  const [sessionKey, setSessionKey] = createSignal('');
  const [roster, setRoster] = createSignal<RosterView>({});
  const [error, setError] = createSignal('');
  const [protocolError, setProtocolError] = createSignal('');
  const [managerSplit, setManagerSplit] = createSignal(68);
  let managerBody!: HTMLDivElement;

  // Launcher form. catalogDefaulted latches N5a's one-shot preselect so
  // later roster pushes can't overwrite a deliberate "Choose…".
  let catalogDefaulted = false;
  const [form, setForm] = createSignal<LaunchForm>(emptyForm());
  const patchForm = (patch: Partial<LaunchForm>) => setForm((f) => ({ ...f, ...patch }));
  const [keyResults, setKeyResults] = createSignal<Record<string, KeyResult>>({});
  const setKeyResult = (id: string, r: KeyResult) => setKeyResults((all) => ({ ...all, [id]: r }));
  const [catalogResults, setCatalogResults] = createSignal<Record<string, CatalogResult>>({});
  const setCatalogResult = (id: string, r: CatalogResult) => setCatalogResults((all) => ({ ...all, [id]: r }));
  const [policyResult, setPolicyResult] = createSignal<PolicyResult>({});
  // The manager's left column: the launcher and history, the catalogs, or
  // the keys. Machine configuration is a different job from starting a
  // session, and lived at the bottom of the launcher until the launcher
  // was too tall for its pane.
  const [editing, setEditing] = createSignal<agentproto.Schedule>();
  const [scheduleError, setScheduleError] = createSignal('');
  const editSchedule = (task: agentproto.Schedule) => { setScheduleError(''); setEditing(task); };
  const scheduleAction = (action: string, schedule: agentproto.Schedule) =>
    sendAgentd({ kind: 'agent_schedule', action, schedule });
  const [managerTab, setManagerTab] = createSignal<'new' | 'setup' | 'permissions' | 'scheduled'>('new');
  const cwd = () => form().cwd;
  const [starting, setStarting] = createSignal(false);
  const [picking, setPicking] = createSignal(false);
  // Launched with --agent/--cwd: show what is starting rather than an
  // empty form that is about to be replaced.
  const [autostart, setAutostart] = createSignal<{ agent: string; cwd: string } | null>(null);
  // This window's Places group: which of Files, Editor and Terminal are
  // bound to it, and the tint the group carries.
  const [places, setPlaces] = createSignal<PlacesView>({ group: '', members: {} });
  // Closing the window does not end the session — agentd owns the adapter
  // — so the user chooses what happens to it.
  const [confirmClose, setConfirmClose] = createSignal(false);
  const [saving, setSaving] = createSignal(false);
  // The composer's Attach button. <AgentSession> asks for paths and waits
  // on a promise; the picker is this window's, because the picker needs a
  // BE with a file client and the shared component has neither.
  // "Also allow a folder…" from a roster row. The picker is this
  // window's; the row it widens is whichever row opened it, which is not
  // necessarily the session in the detail pane.
  // A draft handed to this window by another app (`agent_draft` — see
  // apps/ai/be/app.go). The counter is what makes sending the same
  // selection twice insert it twice.
  const [draftIn, setDraftIn] = createSignal<{ text: string; seq: number } | undefined>();
  let draftSeq = 0;

  const [rootFor, setRootFor] = createSignal<{ key: string; start: string } | null>(null);
  const openAddRoot = (key: string, start: string) => setRootFor({ key, start });

  const [attaching, setAttaching] = createSignal(false);
  let attachResolve: ((paths: string[]) => void) | null = null;
  const finishAttach = (paths: string[]) => {
    setAttaching(false);
    const r = attachResolve;
    attachResolve = null;
    r?.(paths);
  };
  // The default prompt (agentd owns the file; this is the editor for it).
  // `draft` is the textarea's contents while the dialog is open — a
  // browser reload loses an unsaved edit, which is the same deal every
  // other unsaved form in wash offers, while the SAVED text survives
  // because it is a file on the host rather than anything this tab holds.
  const [promptOpen, setPromptOpen] = createSignal(false);
  const [promptDraft, setPromptDraft] = createSignal('');
  // promptPending: the dialog has been asked for, and is waiting on
  // agentd's copy of the stored text.
  //
  // The dialog opens WHEN THE TEXT ARRIVES rather than opening empty and
  // filling in later. Filling in later is a race with the user: an
  // asynchronous reply that lands after they have started editing
  // silently replaces what they typed, and Save then stores the old text
  // back. The first cut tried to gate that on "has the user typed yet",
  // which is not knowable — clearing a field that is already empty
  // produces no input event at all, so the gate stayed open and the
  // reply undid the clear. Opening on arrival has no such window.
  //
  // Safe because agentd is a local process on the same machine; this is
  // an IPC round trip, not a network one.
  const [promptPending, setPromptPending] = createSignal(false);
  // History panel (HistoryPanel.tsx). The query round-trips through
  // agentd rather than filtering here: it searches the stored
  // CONVERSATIONS, which the FE has never seen.
  const [historyQuery, setHistoryQuery] = createSignal('');
  const [historySessions, setHistorySessions] = createSignal<agentproto.SessionMeta[]>([]);
  const [historyLoading, setHistoryLoading] = createSignal(false);
  // Top-level sessions unless asked: members are listed under their
  // orchestrator when this is on.
  const [historyAll, setHistoryAll] = createSignal(false);
  let historyTimer: ReturnType<typeof setTimeout> | undefined;
  const askHistory = (q: string) => {
    setHistoryLoading(true);
    sendAgentd({ kind: 'agent_history', query: q, ...(historyAll() ? { all: true } : {}) });
  };
  // Debounced: every keystroke would otherwise grep every transcript on
  // the machine.
  let lastHistorySig: string | undefined;
  const onHistoryQuery = (q: string) => {
    setHistoryQuery(q);
    if (historyTimer) clearTimeout(historyTimer);
    historyTimer = setTimeout(() => askHistory(q), 150);
  };
  onCleanup(() => { if (historyTimer) clearTimeout(historyTimer); });

  // Rename / delete / prune (agentd/session_admin.go). Each is a small
  // dialog over whichever list it was picked from — the roster, the
  // History panel or the Session menu — sending one key-or-id addressed
  // verb. The dialogs are here rather than in the lists because the
  // lists are shared renderers that own no state.
  const [renameFor, setRenameFor] = createSignal<{ key?: string; session_id?: string; title: string } | null>(null);
  const [renameDraft, setRenameDraft] = createSignal('');
  const openRename = (t: { key?: string; session_id?: string; title?: string }) => {
    setRenameDraft(t.title ?? '');
    setRenameFor({ key: t.key, session_id: t.session_id, title: t.title ?? '' });
  };
  const saveRename = () => {
    const t = renameFor();
    if (!t) return;
    setRenameFor(null);
    sendAgentd({ kind: 'agent_rename', key: t.key ?? '', session_id: t.session_id ?? '', title: renameDraft().trim() });
  };
  const [deleteFor, setDeleteFor] = createSignal<agentproto.SessionMeta | null>(null);
  const [pruning, setPruning] = createSignal(false);
  // Horizons for "Delete all older than…". 0 is every finished session —
  // the honest word for "clear history", offered here rather than as a
  // separate verb so there is one place history is thrown away.
  const pruneChoices: [string, string][] = [
    [String(24 * 3600e3), 'a day'],
    [String(7 * 24 * 3600e3), 'a week'],
    [String(30 * 24 * 3600e3), 'a month'],
    [String(90 * 24 * 3600e3), 'three months'],
    ['0', 'any age — every finished session'],
  ];
  const [pruneAge, setPruneAge] = createSignal(pruneChoices[2][0]);

  // Why a transcript frame can now be for the wrong session: see
  // transcript-guard.ts.
  const staleTranscript = (m: { key: string }) => isStaleTranscript(m.key, sessionKey());

  const handleBE = (m: Incoming) => {
    switch (m.kind) {
      case 'workspace_state':
        if (!staleTranscript(m)) setWorkspaceFrame(m);
        break;
      case 'workspace_patch':
        if (!staleTranscript(m)) {
          const next = applyWorkspacePatch(workspaceFrame(), m);
          if (next) setWorkspaceFrame(next);
          else sendAgentd({ kind: 'workspace_refresh', key: sessionKey() });
        }
        break;
      case 'workspace_result':
        if (!staleTranscript(m)) setWorkspaceResult(m);
        break;
      case 'places':
        setPlaces({ group: m.group ?? '', members: m.members ?? {} });
        break;
      case 'autostart':
        setAutostart({ agent: m.agent, cwd: m.cwd });
        patchForm({ cwd: m.cwd });
        setStarting(true);
        break;
      case 'schedule_result':
        setScheduleError(m.error ?? '');
        if (!m.error) setEditing(undefined);
        break;
      case 'started':
        if (sessionKey() && sessionKey() !== m.key) {
          setDraftIn(undefined);
          setEditing(undefined);
          setRoster({});
        }
        setSessionKey(m.key);
        setEvents([]);
        held.clear();
        setStarting(false);
        setError('');
        break;
      case 'agent_started':
        // A failed start, from any launcher; or the manager's start, whose
        // session opens in a window of its own. A window's own start binds
        // it through its backend ('started').
        if (m.error) {
          setAutostart(null);
          setStarting(false);
          setError(m.error);
        } else if (role() === 'manager') {
          patchForm({ launchOptions: {} });
          setStarting(false);
          setError('');
        }
        break;
      case 'restore_failed':
        setSessionKey('');
        setEvents([]);
        held.clear();
        break;
      case 'path_probe_ok':
        probes.reply(m.id, m.hits ?? []);
        break;
      case 'draft':
        // Another app sent a selection here (agent_draft). It lands in
        // the composer, not on the wire: what someone does with it — add
        // a question above it, trim it, think better of it — is the whole
        // reason it goes to the composer at all.
        draftSeq += 1;
        setDraftIn({ text: m.text, seq: draftSeq });
        break;
      case 'transcript_snapshot':
        if (staleTranscript(m)) break;
        resyncPending = false;
        setEvents((prev) => mergeAgentEvents(prev, m.events ?? []));
        held.snapshot(m);
        break;
      case 'transcript_event': {
        const e = m.event;
        if (staleTranscript(m)) break;
        // Whole rows replace by seq (agentd mutates a tool row in place);
        // a streamed reply's later chunks arrive as deltas and append. A
        // delta we cannot apply means our base is wrong — a reload landed
        // mid-reply, say — so ask for the snapshot again, once.
        const r = applyAgentEvent(events(), e);
        setEvents(r.events);
        if (!r.gap) held.see(e);
        if (r.gap && !resyncPending) {
          resyncPending = true;
          sendAgentd({ kind: 'transcript_subscribe', key: sessionKey(), replay: true });
        }
        break;
      }
      case 'confirm_close':
        if (roster().schedules?.length) sendLocal({ kind: 'detach' });
        else setConfirmClose(true);
        break;
      case 'history':
        // Ignore an answer to a query we have already moved past, or the
        // list flickers back to stale results as you type.
        if (m.query === historyQuery()) {
          setHistorySessions(m.sessions ?? []);
          setHistoryLoading(false);
        }
        break;

      case 'history_deleted':
      case 'history_pruned':
        // The store changed under the panel: re-ask with the current
        // query rather than editing the list locally, so what is shown is
        // what is on disk.
        if (role() === 'manager') askHistory(historyQuery());
        break;

      case 'default_prompt':
        // Only the reply this dialog asked for opens it. A later echo —
        // agentd answers a save with what it stored — arrives with
        // nothing pending and is ignored, rather than re-opening a
        // dialog the user just dismissed.
        if (promptPending()) {
          setPromptPending(false);
          setPromptDraft(m.text);
          setPromptOpen(true);
        }
        break;

      case 'state':
      case 'manager_state':
      case 'session_state': {
        // A protocol this window does not know is refused, visibly, rather
        // than rendered half-right (docs/AGENT_PROTOCOL.md, Version).
        const state = m.state;
        if (state.version !== agentproto.AGENT_PROTOCOL_VERSION) {
          setProtocolError(`The agent service speaks protocol version ${state.version}; this window knows version ${agentproto.AGENT_PROTOCOL_VERSION}. Update Wash on both ends and reopen this window.`);
          break;
        }
        setProtocolError('');
        setRoster(state);
        // History is always on screen in the manager, so it must follow
        // the sessions agentd remembers: one started, ended, renamed or
        // detached changes what a row says and which verb it offers.
        // Re-ask only when that set moved — roster pushes also carry
        // state flips that change nothing History shows.
        if (role() === 'manager') {
          const sig = historySignature(roster().recent ?? []);
          if (sig !== lastHistorySig) {
            const first = lastHistorySig === undefined;
            lastHistorySig = sig;
            if (!first) onHistoryQuery(historyQuery());
          }
        }
        // Fill the launcher in on the first roster that names the
        // catalogs (docs/AGENT_UX.md N5a/N5b): the catalog you used last,
        // in the folder you used it in. Once only, and only while the
        // untouched launcher is what's showing — a user who set the
        // select (or a window that's already a session) is never fought.
        if (!catalogDefaulted && !sessionKey() && !autostart() && form().catalog === '') {
          const launch = roster().launch ?? {};
          const d = defaultCatalog(roster().catalogs ?? [], roster().recent ?? [], launch.catalog ?? '');
          if (d) {
            catalogDefaulted = true;
            patchForm({ catalog: d });
            // Only the default's own model travels with it — a model from
            // history belongs to a catalog we may not have chosen here.
            if (d === launch.catalog && launch.model) patchForm({ model: launch.model });
            // Only if the user hasn't typed/picked one — the folder field
            // is editable from the moment the window opens.
            if (cwd() === '') patchForm({ cwd: defaultCwd(roster().recent ?? []) });
          }
        }
        break;
      }

      case 'key_saved':
        setKeyResult(m.name, m.error ? { ok: false, detail: m.error } : { ok: true, detail: 'Saved.' });
        break;
      case 'key_test':
        setKeyResult(m.name, { ok: m.ok, detail: m.detail });
        break;
      case 'codex_context_saved':
        if (staleTranscript(m)) break;
        setContextError(m.error ?? '');
        if (!m.error) dismissContext?.();
        break;
      case 'catalog_saved':
        setCatalogResult(m.id, m.error ? { ok: false, detail: m.error } : { ok: true, detail: 'Saved.' });
        break;
      case 'policy_saved':
        setPolicyResult(m.error ? { ok: false, detail: m.error } : { ok: true });
        break;

      case 'usage_patch':
        setRoster((prev) => applyUsagePatch(prev, m));
        break;
      case 'preview_patch': {
        const patches = new Map((m.rows ?? []).map((r) => [r.key, r.preview ?? '']));
        setRoster((prev) => ({
          ...prev,
          rows: (prev.rows ?? []).map((r) => patches.has(r.key) ? { ...r, preview: patches.get(r.key) } : r),
        }));
        break;
      }
    }
  };

  const { send } = createAppBus<Incoming>(props, {
    onMsg: handleBE,
    onState: (state) => {
      const saved = state as PersistedState | null;
      const key = typeof saved?.session_key === 'string' ? saved.session_key : '';
      if (!key) return;
      // wash:state lands before queued wash:msg events on every remount.
      // Restore the view immediately, then ask the still-running backend
      // for an authoritative transcript snapshot.
      setSessionKey(key);
      sendLocal({ kind: 'restore', key });
    },
    // The mount-time asks again, after a connection blip that remounted
    // nothing (reconnect.ts). History's answer can be lost the same way.
    onReconnect: () => {
      probes.cancel();
      resolver().forget();
      for (const msg of reconnectRequests(role(), sessionKey(), held.since())) {
        if (msg.kind === 'transcript_subscribe') resyncPending = true;
        sendAgentd(msg);
      }
      if (role() === 'manager') askHistory(historyQuery());
    },
  });

  // Two kinds of message leave this window: agentd's own requests, which
  // its backend relays verbatim, and the few that are the window's business
  // (closing, saving, opening an app in the session's folder).
  const sendAgentd = (msg: agentproto.AgentdRequest) => send(msg);
  const sendLocal = (msg: WindowRequest) => send(msg);

  // The transcript's file links. The backend decides which tokens are files
  // under the session's folder and, on a click, resolves the token again
  // and shows it in this window's editor — opened the first time, brought
  // forward after.
  const probes = pathProbes((id, paths) => sendLocal({ kind: 'path_probe', id, paths }));
  const files = createFileClient(props);
  onCleanup(files.dispose);
  const links: PathLinks = {
    files,
    probe: probes.probe,
    open: (hit) => sendLocal({ kind: 'editor_show', token: hit.token }),
  };
  const resolver = createMemo(() => {
    sessionKey();
    onCleanup(probes.cancel);
    return pathResolver(links);
  });
  const [jumpTo, setJumpTo] = createSignal<{ seq: number }>();
  const referencesKey = 'wash.agent.references.open';
  const [showRefs, setShowRefs] = createSignal((() => {
    try { return localStorage.getItem(referencesKey) === 'true'; } catch { return false; }
  })());
  const toggleRefs = () => {
    const next = !showRefs();
    setShowRefs(next);
    try { localStorage.setItem(referencesKey, String(next)); } catch { /* storage disabled */ }
  };
  const showEditor = () => sendLocal({ kind: 'editor_show' });
  // An answer remembers a rule when it names one.
  const answer = (id: string, decision: string, rule?: string, scope?: string) =>
    sendAgentd({ kind: 'agent_answer', id, decision, remember: !!rule, rule: rule ?? '', ...(scope ? { scope } : {}) });
  // A question set's answers, or its decline (question-panel.tsx).
  const answerQuestion = (id: string, action: 'accept' | 'decline', answers?: QuestionAnswers) =>
    sendAgentd({ kind: 'agent_question_answer', id, action, ...(answers ? { answers } : {}) });

  // History is a permanent manager pane now, so populate it as soon as
  // agentd assigns this window the manager role. Session controllers do
  // not ask for or retain the archive.
  let historyLoaded = false;
  createEffect(() => {
    if (role() === 'manager' && !historyLoaded) {
      historyLoaded = true;
      askHistory(historyQuery());
      // Every mount, not just the first: after a reload the BE has long
      // since sent its one manager_state, and this FE never saw it.
      sendAgentd({ kind: 'manager_subscribe' });
    }
  });

  // ---- sessions pane (docs/SIDEBAR.md M2) ----
  // Always there, and resizable — the same split every other two-pane wash
  // app uses (fm's preview, edit's file tree): a <Splitter> over a grid,
  // width in percent, dragged not toggled.
  //
  // It used to hide behind a button that opened it on rules — more than
  // one session, a question on another row, an empty window. Every one of
  // those rules was a guess about when the list was worth its width, and
  // the guesses were what made the app hard to predict: the way back to
  // your own agent depended on knowing a toggle existed. A list you can
  // drag to nothing is a better answer than a list that appears on
  // conditions.
  //
  // Width is local to this manager window. The default keeps the launcher
  // and history roomy while leaving enough space to scan running agents.
  const rows = () => roster().rows ?? [];
  // Elapsed per row, anchored on arrival: since_ms is measured at PUSH
  // time, so it can't be compared against a local clock directly. Same
  // trick the rail used, and the reason the roster takes startedAt/now
  // rather than reading a clock itself.
  const startedAt = new Map<string, number>();
  const [now, setNow] = createSignal(Date.now());
  createEffect(() => {
    const arrival = Date.now();
    const live = new Set<string>();
    for (const r of rows()) {
      live.add(r.key);
      startedAt.set(r.key, arrival - Math.max(0, r.since_ms || 0));
    }
    for (const key of [...startedAt.keys()]) if (!live.has(key)) startedAt.delete(key);
  });
  // A question on another row needed to OPEN the pane once. There is no
  // pane to open now — it is already showing, with the question in it.
  //
  // The clock only ticks while rows are on screen, so an idle window holds
  // no interval.
  createEffect(() => {
    if (rows().length === 0) return;
    setNow(Date.now());
    const t = setInterval(() => setNow(Date.now()), 1000);
    onCleanup(() => clearInterval(t));
  });

  const adapters = () => roster().adapters ?? [];
  const row = createMemo(() => (roster().rows ?? []).find((r) => r.key === sessionKey()));
  const asks = createMemo<agentproto.Ask[]>(() =>
    (roster().asks ?? []).filter((a) => a.row_key === sessionKey()),
  );
  const questions = createMemo<agentproto.PendingQuestion[]>(() =>
    (roster().questions ?? []).filter((q) => q.row_key === sessionKey()),
  );
  // Questions on a row this window is not showing. The session pane above
  // can only render its own — a window is one session's view — but the
  // roster pane renders every row's, and answering is key-addressed, so
  // this window can answer them perfectly well. The gap is purely that the
  // roster pane can be closed, and a closed pane says nothing about what
  // is waiting behind it.
  const offRowAsks = createMemo<agentproto.Ask[]>(() =>
    (roster().asks ?? []).filter((a) => a.row_key !== sessionKey()),
  );
  const offRowQuestions = createMemo<agentproto.PendingQuestion[]>(() =>
    (roster().questions ?? []).filter((q) => q.row_key !== sessionKey()),
  );
  const status = createMemo<AgentStatus>(() => {
    const r = row();
    return {
      agent: r?.agent ?? autostart()?.agent ?? '',
      dir: r?.dir,
      cwd: r?.cwd,
      branch: r?.branch,
      dirty: r?.dirty,
      state: r?.state,
      reason: r?.reason,
      used: r?.used,
      size: r?.size,
      title: r?.title,
      mode: r?.mode,
      modes: r?.modes,
      configs: r?.configs,
      commands: r?.commands,
      yolo: r?.yolo,
      showThinking: r?.show_thinking,
      queued: r?.queued,
      pending: r?.pending,
      canSteer: r?.can_steer,
      roots: r?.roots,
      background: r?.background,
    };
  });

  // The transcript as plain text: what Copy and Save both produce. Tool
  // rows keep their kind so a saved log reads like the session did, and
  // images are named rather than dumped as base64 — a transcript you can
  // read beats one you can round-trip.
  const transcriptText = () =>
    events()
      .map((e) => {
        if (e.kind === 'user') return '> ' + (e.text ?? '');
        if (e.kind === 'tool') return `[${e.tool_kind ?? 'tool'}] ${e.title ?? e.text ?? ''}`;
        if (e.kind === 'image') return `[image ${e.mime ?? 'image'}]`;
        if (e.kind === 'decision') return `[${e.status === 'allow' ? 'allowed' : 'not approved'}: ${e.reason}] ${e.title} ${e.detail ?? ''}`.trimEnd();
        return e.text ?? '';
      })
      .join('\n\n');

  const lastReply = () => {
    const msgs = events().filter((e) => e.kind === 'message');
    return msgs.length ? (msgs[msgs.length - 1].text ?? '') : '';
  };

  let dismissContext: (() => void) | undefined;
  const [contextError, setContextError] = createSignal('');
  const switchingDaybreak = () => row()?.daybreak_blue === 'switching';
  const configs = () => row()?.configs ?? [];
  // The menus advertise these, so they have to exist. A menu that shows a
  // shortcut it does not implement is worse than one that shows none.
  // Bound on this window's host, not on window: every app shares the one
  // document, and bound there Ctrl+S in the editor opened a Save
  // transcript picker in every Agent window at once.
  onMount(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!e.ctrlKey && !e.metaKey) return;
      const k = e.key.toLowerCase();
      if (k === 's' && !e.shiftKey && !e.altKey && events().length > 0) {
        e.preventDefault();
        setSaving(true);
      }
      if (k === 'c' && e.shiftKey && lastReply()) {
        e.preventDefault();
        void washCopyText(lastReply());
      }
    };
    props.host.addEventListener('keydown', onKey);
    if (!props.host.hasAttribute('tabindex')) props.host.setAttribute('tabindex', '0');
    onCleanup(() => props.host.removeEventListener('keydown', onKey));
  });

  const openPrompt = () => {
    setPromptPending(true);
    sendAgentd({ kind: 'agent_default_prompt' });
  };

  const launch = () => roster().launch ?? {};
  const start = () => {
    setStarting(true);
    setError('');
    sendAgentd(startMessage(form(), roster().catalogs ?? [], launch()));
  };

  const booting = (
    <div
      style={{
        padding: `${tokens.spaceXl}px`,
        display: 'flex',
        'flex-direction': 'column',
        gap: `${tokens.spaceMd}px`,
        color: tokens.fgMuted,
        font: tokens.type.textMd,
      }}
    >
      <div style={{ color: tokens.fg, font: tokens.type.titleSm }}>
        {/* No adapter named means the default catalog is being used and
            agentd is resolving it — "Starting …" would read as a bug. */}
        Starting {autostart()?.agent || 'agent'}…
      </div>
      <div style={{ font: tokens.type.monoMd }}>{autostart()?.cwd || 'Home'}</div>
    </div>
  );

  const launcher = (
    <>
      <Launcher
        catalogs={roster().catalogs ?? []}
        adapters={adapters()}
        adapterOptions={roster().adapter_options ?? []}
        launch={launch()}
        onLaunch={(prefs) => sendAgentd({ kind: 'agent_set_launch', launch: prefs })}
        form={form()}
        onForm={patchForm}
        onStart={start}
        onPickFolder={() => setPicking(true)}
        starting={starting()}
        error={error()}
      />

      <FilePicker
        open={picking()}
        mode="directory"
        host={props.host}
        hostInstanceID={props.instance}
        start={cwd()}
        onConfirm={(p) => {
          patchForm({ cwd: p });
          setPicking(false);
        }}
        onCancel={() => setPicking(false)}
        data-testid="ai-folder-picker"
      />

    </>
  );

  // Three outcomes, not two: dismissing the dialog must ABORT the close,
  // not pick one of the destructive options for you. That is why this is
  // an Overlay rather than a ConfirmDialog — the latter maps dismiss onto
  // its cancel action, which here would mean "terminate".
  const schedule = () => roster().schedules?.find(t => t.session_id === row()?.session_id);
  const [restarting, setRestarting] = createSignal<agentproto.Schedule>();
  const [removing, setRemoving] = createSignal<agentproto.Schedule>();
  const newSchedule = () => {
    const sid = row()?.session_id;
    if (sid) editSchedule({ id: '', session_id: sid, name: row()?.title ?? '', prompt: '', every: '15m', mode: 'continue', next: 0 });
  };
  const menubar = (
    <MenuBar
      testidPrefix="ai-menubar"
      // Files, Editor and Terminal, bound to this window (docs/PLACES.md).
      // The Editor icon IS this window's editor — the one the transcript's
      // file links open in (apps/ai/be/editor.go) — so there is one editor
      // per Agent window however it is reached.
      trailing={
        <PlacesBar
          self={PLACES_AGENT}
          view={places()}
          onOpen={(target) => sendLocal({ kind: 'places_click', target })}
          disabled={row()?.cwd ? undefined : 'The session has no folder yet'}
          describe={() => row()?.cwd}
          menuBar
        />
      }
      menus={[
        {
          id: 'file',
          label: 'File',
          render: (at, close) => (
            <CascadeMenu x={at.x} y={at.y} onDismiss={close} data-testid="ai-menu-file">
              <MenuItem label="Save transcript…" trailing={<kbd style={kbdStyle}>Ctrl+S</kbd>}
                disabled={events().length === 0}
                onClick={() => { close(); setSaving(true); }} data-testid="ai-menu-save" />
              <MenuItem label={showRefs() ? 'Hide references' : 'Show references'} disabled={!sessionKey()}
                onClick={() => { close(); toggleRefs(); }} data-testid="ai-menu-references" />
              <Show when={schedule()} fallback={
                <MenuItem label="Schedule…" data-testid="ai-menu-schedule" disabled={!row()?.session_id}
                  onClick={() => { close(); newSchedule(); }} />
              }>{task =>
                <Submenu label="Schedule" data-testid="ai-menu-schedule">
                  {pos => <Menu {...pos} onDismiss={close}>
                    <ScheduleActions restart={setRestarting} task={task()} act={scheduleAction} edit={editSchedule} close={close} remove={setRemoving} />
                  </Menu>}
                </Submenu>
              }</Show>
              <MenuSeparator />
              <MenuItem label="Detach" disabled={!sessionKey()}
                onClick={() => { close(); sendLocal({ kind: 'detach' }); }} data-testid="ai-menu-detach" />
              <MenuItem label="Terminate" disabled={!sessionKey()}
                onClick={() => { close(); sendLocal({ kind: 'terminate' }); }} data-testid="ai-menu-terminate" />

            </CascadeMenu>
          ),
        },
        {
          id: 'edit',
          label: 'Edit',
          render: (at, close) => (
            <Menu x={at.x} y={at.y} onDismiss={close} data-testid="ai-menu-edit">
              <MenuItem label="Copy last reply" trailing={<kbd style={kbdStyle}>Ctrl+Shift+C</kbd>}
                disabled={!lastReply()}
                onClick={() => { close(); void washCopyText(lastReply()); }} data-testid="ai-menu-copy-last" />
              <MenuItem label="Copy transcript" disabled={events().length === 0}
                onClick={() => { close(); void washCopyText(transcriptText()); }} data-testid="ai-menu-copy-all" />
            </Menu>
          ),
        },
        {
          id: 'session',
          label: 'Session',
          render: (at, close) => (
            <CascadeMenu x={at.x} y={at.y} onDismiss={close} data-testid="ai-menu-session">
              {/* Host-side auto-approval, next to the agent's own settings
                  because that is what it governs — but named for what it
                  does rather than dressed up. Turning it on stops wash
                  asking; the transcript records the switch and every
                  approval it then makes. */}
              <MenuItem
                label={status().yolo ? 'Stop auto-approving (yolo)' : 'Auto-approve everything (yolo)'}
                disabled={!sessionKey()}
                onClick={() => { close(); sendAgentd({ kind: 'agent_set_yolo', key: sessionKey(), on: !status().yolo }); }}
                data-testid="ai-menu-yolo"
              />
              {/* Whether the transcript opens the agent's thinking as it
                  streams. The catalog chose for this model at launch; this
                  is the session's own switch, and every window showing the
                  session follows it. */}
              <MenuItem
                label={status().showThinking ? 'Hide thinking' : 'Show thinking'}
                disabled={!sessionKey()}
                onClick={() => { close(); sendAgentd({ kind: 'agent_set_thinking', key: sessionKey(), on: !status().showThinking }); }}
                data-testid="ai-menu-thinking"
              />
              <MenuItem
                label="Rename session…"
                disabled={!sessionKey()}
                onClick={() => { close(); openRename({ key: sessionKey(), session_id: row()?.session_id, title: row()?.title }); }}
                data-testid="ai-menu-rename"
              />
              {/* Where the agent is working is exactly where a person
                  wants a shell. The same verbs as the Places bar
                  (docs/PLACES.md): this window's own terminal and file
                  manager, opened in the project folder the first time and
                  brought back after — never a new one per click, which is
                  what the icons beside this menu do too. (The Agents
                  manager's row verbs still open fresh windows: a row is any
                  session, not this window's group.) */}
              <MenuItem
                label="Show terminal"
                disabled={!row()?.cwd}
                onClick={() => { close(); sendLocal({ kind: 'places_click', target: 'com.wash.term' }); }}
                data-testid="ai-menu-open-terminal"
              />
              <MenuItem
                label="Show file manager"
                disabled={!row()?.cwd}
                onClick={() => { close(); sendLocal({ kind: 'places_click', target: 'com.wash.fm' }); }}
                data-testid="ai-menu-open-file-manager"
              />
              {/* Not a new editor each time: this window's own, rooted at
                  the project folder, where its file links open too. */}
              <MenuItem
                label="Show editor"
                disabled={!row()?.cwd}
                onClick={() => { close(); showEditor(); }}
                data-testid="ai-menu-show-editor"
              />
              <MenuSeparator />
              <Show when={configs().length === 0 && row()?.agent !== 'codex'}>
                <MenuItem label="No settings offered" disabled onClick={() => {}} />
              </Show>
              {/* One row per setting the agent exposes, saying what it is
                  set to; its values pop out beside the menu. Inline, a
                  model list through OpenRouter — hundreds long — made this
                  menu unusable. */}
              <For each={configs().map(c => c.id)}>
                {id => {
                  // Keep the open submenu and its filter across roster refreshes.
                  const cfg = () => configs().find(c => c.id === id);
                  const current = () => cfg()?.current;
                  return <Submenu
                    label={`${cfg()?.name}: ${cfg()?.values?.find(v => v.value === current())?.name ?? current() ?? '—'}`}
                    title={cfg()?.description} disabled={switchingDaybreak() || !cfg()?.values?.length} data-testid={`ai-menu-config-${id}`}>
                    {(at) => <MenuPicker {...at} title={cfg()?.name}
                      options={(cfg()?.values ?? []).map(v => ({ value: v.value, label: v.name, description: v.description }))}
                      current={current()} onDismiss={close} data-testid={`ai-config-${id}`}
                      onPick={value => sendAgentd({ kind: 'agent_set_config', key: sessionKey(), id, value })} />}
                  </Submenu>;
                }}
              </For>
              <Show when={row()?.agent === 'codex'}>
                <Show when={row()?.daybreak_blue}>
                  {state => (
                    <MenuItem
                      label={state() === 'switching' ? 'Switching Daybreak Blue…' :
                        state() === 'on' ? 'Turn off Daybreak Blue' : 'Turn on Daybreak Blue'}
                      title="Reopen this conversation with Codex. Blue keeps the current model until you turn it off."
                      disabled={state() === 'switching' || row()?.state === 'working' || row()?.state === 'needs-input' || !!row()?.background}
                      onClick={() => {
                        const on = state() === 'off';
                        close();
                        sendAgentd({ kind: 'agent_set_daybreak', key: sessionKey(), on });
                      }}
                      data-testid="ai-menu-daybreak"
                    />
                  )}
                </Show>
                <Submenu label={`Context length: ${contextLabel(launch().codex_context_length)}`}
                  title="Default for new and resumed Codex sessions" data-testid="ai-menu-codex-context">
                  {(at) => {
                    setContextError('');
                    dismissContext = close;
                    onCleanup(() => { dismissContext = undefined; });
                    return <CodexContextMenu {...at} tokens={launch().codex_context_length} sessionSize={row()?.size}
                      error={contextError()} onDismiss={close} onSave={tokens => {
                        setContextError('');
                        sendAgentd({ kind: 'agent_set_codex_context', key: sessionKey(), tokens });
                      }} />;
                  }}
                </Submenu>
              </Show>
            </CascadeMenu>
          ),
        },
      ]}
    />
  );

  const rosterPane = (
    <div
      data-testid="ai-roster-pane"
      style={{
        'min-width': 0,
        'min-height': 0,
        height: '100%',
        'box-sizing': 'border-box',
        background: tokens.bgInset,
        overflow: 'auto',
        // Wheel past the end of the list and the scroll stops here rather
        // than chaining out to the window frame, which would move this
        // pane and the transcript together — the two panes are separate
        // scrollers, so a gesture aimed at one stays in it.
        'overscroll-behavior': 'contain',
        padding: `${tokens.spaceSm}px`,
      }}
    >
        <AgentRoster
          rows={rows}
          // Off-row questions only. The detail pane on the right already
          // renders the question for the session it is showing, and with
          // the list always open the two were printing the same question
          // twice in one window. The list's job is what you can't see.
          asks={offRowAsks}
          questions={offRowQuestions}
          startedAt={(key) => startedAt.get(key) ?? Date.now()}
          now={now}
          activeKey={sessionKey}
          onActivate={(r) => sendAgentd({ kind: 'wash.focus', key: r.key })}
          onReattach={(r) => sendAgentd({ kind: 'agent_reattach', key: r.key })}
          onDetach={(r) => sendAgentd({ kind: 'agent_detach', key: r.key })}
          onCancel={(r) => sendAgentd({ kind: 'agent_cancel', key: r.key })}
          onStop={(r) => sendAgentd({ kind: 'agent_stop', key: r.key })}
          onRename={(r) => openRename({ key: r.key, session_id: r.session_id, title: r.title })}
          onAddRoot={(r) => openAddRoot(r.key, r.cwd ?? '')}
          onOpenTerminal={(r) => sendLocal({ kind: 'open_terminal', cwd: r.cwd ?? '' })}
          onOpenFileManager={(r) => sendLocal({ kind: 'open_file_manager', cwd: r.cwd ?? '' })}
          onOpenTextEditor={(r) => sendLocal({ kind: 'open_text_editor', cwd: r.cwd ?? '' })}
          onAnswer={(a, decision, remember, scope) => answer(a.id, decision, remember ? (a.suggested_rule ?? '') : '', scope)}
        />
    </div>
  );

  const historyPanel = (
    <HistoryPanel
      sessions={historySessions}
      query={historyQuery}
      loading={historyLoading}
      onQuery={onHistoryQuery}
      all={historyAll}
      onAll={(v) => { setHistoryAll(v); askHistory(historyQuery()); }}
      onRename={(s) => openRename({ key: s.row_key, session_id: s.session_id, title: s.title })}
      onDelete={(s) => setDeleteFor(s)}
      onPrune={() => setPruning(true)}
      onRestart={(s) => {
        // Fresh, the way it was started: its catalog and model, or, for a
        // session started without one, its adapter on its defaults.
        setStarting(true);
        setError('');
        sendAgentd(s.catalog
          ? startMessage({ ...emptyForm(), catalog: s.catalog, model: s.launch_model ?? '', cwd: s.cwd ?? '' }, roster().catalogs ?? [], launch())
          : { kind: 'agent_start', agent: s.agent ?? '', cwd: s.cwd ?? '', open: true, ...(launch().yolo ? { yolo: true } : {}), ...(launch().mode?.[s.agent ?? ''] ? { mode: launch().mode![s.agent ?? ''] } : {}) });
      }}
      onResume={(s) => {
        const act = historyAction(s);
        if (act === 'reattach') sendAgentd({ kind: 'agent_reattach', key: s.row_key ?? '' });
        else if (act === 'focus') sendAgentd({ kind: 'wash.focus', key: s.row_key ?? '' });
        else sendAgentd({ kind: 'agent_resume', session_id: s.session_id });
      }}
    />
  );

  // The initial-prompt editor. An Overlay like the close dialog, because
  // it is a decision you finish or abandon rather than a panel you leave
  // open — and because dismissing must mean "leave it as it was", which
  // is exactly what not sending set_default prompt does.
  const promptDialog = (
    <Show when={promptOpen()}>
      <Overlay onDismiss={() => setPromptOpen(false)} data-testid="ai-prompt-dialog">
        <div style={{ 'font-weight': 600, 'margin-bottom': `${tokens.spaceSm}px` }}>
          Default prompt
        </div>
        <div style={{ font: tokens.type.textMd, opacity: 0.75, 'max-width': '54ch', 'margin-bottom': `${tokens.spaceMd}px` }}>
          Sent to every new session on this machine, before anything you
          type. Standing instructions — which repo, which conventions,
          what to read first — so you stop retyping them. Existing
          sessions are untouched.
        </div>
        <textarea
          data-testid="ai-prompt-text"
          value={promptDraft()}
          onInput={(e) => setPromptDraft(e.currentTarget.value)}
          rows={10}
          // Prose for the agent, in a monospace box: spellchecked like the
          // composer. (Was off, with no reason recorded.)
          spellcheck={true}
          style={{
            width: '58ch',
            'max-width': '80vw',
            resize: 'vertical',
            font: tokens.type.monoMd,
            color: tokens.fg,
            background: tokens.bgInset,
            border: `1px solid ${tokens.borderMenu}`,
            'border-radius': tokens.radiusMd,
            padding: `${tokens.spaceMd}px`,
          }}
        />
        <div style={{ display: 'flex', gap: `${tokens.spaceMd}px`, 'justify-content': 'flex-end', 'margin-top': `${tokens.spaceLg}px` }}>
          <Button data-testid="ai-prompt-cancel" onClick={() => setPromptOpen(false)}>
            Cancel
          </Button>
          <Button
            variant="primary"
            data-testid="ai-prompt-save"
            onClick={() => {
              sendAgentd({ kind: 'agent_set_default_prompt', text: promptDraft() });
              setPromptOpen(false);
            }}
          >
            Save
          </Button>
        </div>
      </Overlay>
    </Show>
  );

  // One name box for every list. Enter saves, Escape (the Overlay's
  // dismiss) leaves the name as it was; an empty name clears yours and
  // lets the agent's own show again.
  const renameDialog = (
    <Show when={renameFor()}>
      <Overlay onDismiss={() => setRenameFor(null)} data-testid="ai-rename-dialog">
        <div style={{ 'font-weight': 600, 'margin-bottom': `${tokens.spaceSm}px` }}>Rename session</div>
        <div style={{ font: tokens.type.textMd, opacity: 0.75, 'max-width': '46ch', 'margin-bottom': `${tokens.spaceMd}px` }}>
          Shown wherever this session is listed. Leave it empty to go back to
          the agent's own name.
        </div>
        <Input
          data-testid="ai-rename-input"
          spellcheck={true}
          value={renameDraft()}
          ref={(el: HTMLInputElement) => queueMicrotask(() => { el.focus(); el.select(); })}
          onInput={(e: InputEvent) => setRenameDraft((e.currentTarget as HTMLInputElement).value)}
          onKeyDown={(e: KeyboardEvent) => { if (e.key === 'Enter') { e.preventDefault(); saveRename(); } }}
          style={{ width: '46ch', 'max-width': '80vw' }}
        />
        <div style={{ display: 'flex', gap: `${tokens.spaceMd}px`, 'justify-content': 'flex-end', 'margin-top': `${tokens.spaceLg}px` }}>
          <Button data-testid="ai-rename-cancel" onClick={() => setRenameFor(null)}>Cancel</Button>
          <Button variant="primary" data-testid="ai-rename-save" onClick={saveRename}>Save</Button>
        </div>
      </Overlay>
    </Show>
  );

  const deleteDialog = (
    <Show when={deleteFor()}>
      {(s) => (
        <ConfirmDialog
          title="Delete this conversation?"
          confirmLabel="Delete"
          danger
          data-testid="ai-delete-confirm"
          confirmTestid="ai-delete-confirm-yes"
          cancelTestid="ai-delete-confirm-no"
          onCancel={() => setDeleteFor(null)}
          onConfirm={() => {
            const id = s().session_id;
            setDeleteFor(null);
            sendAgentd({ kind: 'agent_delete', session_id: id });
          }}
        >
          <div style={{ font: tokens.type.textMd, opacity: 0.75, 'max-width': '46ch' }}>
            <b>{s().title || s().session_id}</b> — its transcript is removed from disk and it leaves
            History. The agent's own record of the session is not touched.
          </div>
        </ConfirmDialog>
      )}
    </Show>
  );

  const pruneDialog = (
    <Show when={pruning()}>
      <ConfirmDialog
        title="Delete older conversations?"
        confirmLabel="Delete"
        danger
        data-testid="ai-prune-dialog"
        confirmTestid="ai-prune-confirm"
        cancelTestid="ai-prune-cancel"
        onCancel={() => setPruning(false)}
        onConfirm={() => {
          setPruning(false);
          sendAgentd({ kind: 'agent_prune', max_age_ms: Number(pruneAge()) });
        }}
      >
        <div style={{ display: 'flex', 'flex-direction': 'column', gap: `${tokens.spaceMd}px`, 'max-width': '46ch' }}>
          <div style={{ font: tokens.type.textMd, opacity: 0.75 }}>
            Every finished session whose last activity is older than this is
            deleted from disk. Running sessions are kept.
          </div>
          <Select value={pruneAge()} onChange={setPruneAge} options={pruneChoices} data-testid="ai-prune-age" />
        </div>
      </ConfirmDialog>
    </Show>
  );

  // The session's pickers live at the window's root rather than inside the
  // launcher fragment: the launcher renders only in the Agents window, and
  // these are reached from a running session.
  const savePicker = (
    <FilePicker
      open={saving()}
      mode="save"
      host={props.host}
      hostInstanceID={props.instance}
      defaultName={(row()?.title || 'transcript').replace(/[^\w.-]+/g, '-').slice(0, 60) + '.md'}
      onConfirm={(p) => {
        setSaving(false);
        sendLocal({ kind: 'save_transcript', path: p, text: transcriptText() });
      }}
      onCancel={() => setSaving(false)}
      data-testid="ai-save-picker"
    />
  );

  const attachPicker = (
    <FilePicker
      open={attaching()}
      mode="open"
      host={props.host}
      hostInstanceID={props.instance}
      start={row()?.cwd || cwd()}
      onConfirm={(p) => finishAttach([p])}
      onCancel={() => finishAttach([])}
      data-testid="ai-attach-picker"
    />
  );

  const rootPicker = (
    <Show when={rootFor()}>
      {(r) => (
        <FilePicker
          open
          mode="directory"
          host={props.host}
          hostInstanceID={props.instance}
          start={r().start}
          onConfirm={(p) => {
            // Read the key BEFORE clearing: `r()` is <Show>'s accessor,
            // and it stops reporting the row the moment the condition
            // goes false — so reading it after the clear sent an empty
            // key and the widening silently did nothing.
            const key = r().key;
            setRootFor(null);
            sendAgentd({ kind: 'agent_add_root', key, path: p });
          }}
          onCancel={() => setRootFor(null)}
          data-testid="ai-root-picker"
        />
      )}
    </Show>
  );

  const closeDialog = (
    <Show when={confirmClose()}>
      <Overlay onDismiss={() => setConfirmClose(false)} data-testid="ai-close-confirm">
        <div style={{ 'font-weight': 600, 'margin-bottom': `${tokens.spaceSm}px` }}>
          Leave this session running?
        </div>
        <div style={{ font: tokens.type.textMd, opacity: 0.75, 'max-width': '46ch', 'margin-bottom': `${tokens.spaceLg}px` }}>
          The agent keeps working after this window closes. Detach to come back to it
          from the Agents sidebar, or terminate it and keep it in your history.
        </div>
        <div style={{ display: 'flex', gap: `${tokens.spaceMd}px`, 'justify-content': 'flex-end' }}>
          <Button data-testid="ai-close-cancel" onClick={() => setConfirmClose(false)}>
            Keep open
          </Button>
          <Button
            data-testid="ai-close-terminate"
            variant="danger"
            onClick={() => {
              setConfirmClose(false);
              sendLocal({ kind: 'terminate' });
            }}
          >
            Terminate
          </Button>
          <Button
            data-testid="ai-close-detach"
            variant="primary"
            onClick={() => {
              setConfirmClose(false);
              sendLocal({ kind: 'detach' });
            }}
          >
            Detach
          </Button>
        </div>
      </Overlay>
    </Show>
  );

  const catalogPane = (
    <CatalogPane
      catalogs={roster().catalogs ?? []}
      adapters={adapters()}
      connections={roster().connections ?? []}
      adapterOptions={roster().adapter_options ?? []}
      results={catalogResults()}
      launch={roster().launch ?? {}}
      onSave={(id, catalog) => { setCatalogResult(id, {}); sendAgentd({ kind: 'agent_set_catalog', id, catalog }); }}
      onDelete={(id) => { setCatalogResult(id, {}); sendAgentd({ kind: 'agent_delete_catalog', id }); }}
      // The whole block goes up: agent_set_launch replaces it, so sending
      // only the catalog would clear the remembered permissions with it.
      onDefault={(catalog, model) => sendAgentd({ kind: 'agent_set_launch', launch: { ...(roster().launch ?? {}), catalog, model } })}
    />
  );

  // Setup is the machine's agent configuration on one tab: the keys
  // connections need (OpenRouter's) first — pasting a key is the first thing
  // a new box needs — then the default prompt, then the catalogs and the
  // default catalog.
  const setupPane = (
    <>
      <div style={{ padding: `${tokens.spaceMd}px ${tokens.spaceMd}px 0`, display: 'flex', 'flex-direction': 'column', gap: `${tokens.spaceLg}px` }}>
        <Connections
          keys={roster().keys ?? []}
          results={keyResults()}
          onSave={(name, value) => { setKeyResult(name, {}); sendAgentd({ kind: 'agent_set_key', name, value }); }}
          onTest={(name, value) => { setKeyResult(name, { busy: true }); sendAgentd({ kind: 'agent_test_key', name, value }); }}
        />
        <CodexContext
          tokens={roster().launch?.codex_context_length}
          onSave={(codex_context_length) => sendAgentd({ kind: 'agent_set_launch', launch: { ...(roster().launch ?? {}), codex_context_length } })}
        />
        {/* A prompt that silently prefixes every new session is the kind
            of magic that gets blamed on the agent, so its state is a
            sentence, not just a button. */}
        <section data-testid="ai-default-prompt" style={{ display: 'flex', 'flex-direction': 'column', gap: `${tokens.spaceXs}px` }}>
          <span style={labelStyle}>default prompt</span>
          <span style={{ display: 'flex', 'align-items': 'center', gap: `${tokens.spaceSm}px`, font: tokens.type.textSm }}>
            <span data-testid="ai-prompt-status" style={{ color: tokens.fgMuted }}>
              {roster().has_default_prompt ? 'A default prompt will be sent first.' : 'No default prompt.'}
            </span>
            <Button variant="ghost" size="sm" data-testid="ai-prompt-open" onClick={openPrompt}>
              {roster().has_default_prompt ? 'Edit…' : 'Set…'}
            </Button>
          </span>
        </section>
      </div>
      {catalogPane}
    </>
  );

  // The manager is a stable workspace rather than a sequence of modes:
  // start a session in the upper-left, find an older one below it, and
  // keep the live roster visible on the right throughout. The Setup tab swaps
  // the left column for the machine's configuration.
  //
  // The launcher takes exactly the height its content needs and History
  // the rest. It used to be a fixed 36% row with a 220px floor, which at
  // the default window size showed the catalog, model and folder and hid the
  // Start button below the fold, with no scrollbar to say so, while
  // History sat half empty underneath.
  const managerView = (
    <>
      {promptDialog}
      {renameDialog}
      {deleteDialog}
      {pruneDialog}
      {rootPicker}
      <style>{`
        .wash-agents-body { grid-template-columns: minmax(320px, min(var(--manager-split), 100% - 225px)) 5px minmax(220px, 1fr); }
        @container wash-agents (max-width: 544px) {
          .wash-agents-body { grid-template-columns: minmax(0, 1fr); grid-template-rows: minmax(0, 1fr) 30%; }
          .wash-agents-body > [data-testid="agents-manager-splitter"] { display: none; }
        }
      `}</style>
      <div style={{ height: '100%', display: 'flex', 'flex-direction': 'column', 'container-type': 'inline-size', 'container-name': 'wash-agents' }}>
        <div
          style={{
            padding: `${tokens.spaceSm}px ${tokens.spaceMd}px`,
            border: `0 solid ${tokens.borderMenu}`,
            'border-bottom-width': '1px',
            font: tokens.type.titleSm,
          }}
        >
          Agents
        </div>
        <div
          class="wash-agents-body"
          ref={managerBody}
          style={{
            flex: 1,
            'min-height': 0,
            display: 'grid',
            '--manager-split': `${managerSplit()}%`,
            overflow: 'hidden',
          }}
        >
          <div
            style={{
              'min-width': 0,
              'min-height': 0,
              display: 'flex',
              'flex-direction': 'column',
            }}
          >
            <div role="tablist" data-testid="agents-tabs" style={{ 'overflow-x': 'auto', display: 'flex', 'align-items': 'flex-end', padding: `${tokens.spaceSm}px ${tokens.spaceMd}px 0`, 'border-bottom': `1px solid ${tokens.borderMenu}`, 'flex-shrink': 0 }}>
              <Tab role="tab" active={managerTab() === 'new'} aria-selected={managerTab() === 'new'} data-testid="agents-tab-new" onClick={() => setManagerTab('new')}>New session</Tab>
              <Tab role="tab" active={managerTab() === 'scheduled'} aria-selected={managerTab() === 'scheduled'} onClick={() => setManagerTab('scheduled')}>Scheduled {roster().schedules?.some(t=>t.unread) ? '●' : ''}</Tab>
              <Tab role="tab" active={managerTab() === 'setup'} aria-selected={managerTab() === 'setup'} data-testid="agents-tab-setup" onClick={() => setManagerTab('setup')}>Setup</Tab>
              <Tab role="tab" active={managerTab() === 'permissions'} aria-selected={managerTab() === 'permissions'} data-testid="agents-tab-permissions" onClick={() => setManagerTab('permissions')}>Permissions</Tab>
            </div>
            <Show when={managerTab() === 'scheduled'}>
              <ScheduledPane restart={setRestarting} tasks={roster().schedules ?? []} edit={editSchedule} act={scheduleAction}
                open={task => sendAgentd({ kind: 'agent_resume', session_id: task.session_id })}/>
            </Show>
            <Show when={managerTab() === 'setup'}>
              <section data-testid="agents-setup-pane" style={{ flex: 1, 'min-height': 0, overflow: 'auto' }}>
                {setupPane}
              </section>
            </Show>
            <Show when={managerTab() === 'permissions'}>
              <section data-testid="agents-permissions-pane" style={{ flex: 1, 'min-height': 0, overflow: 'auto' }}>
                <Permissions
                  policy={roster().policy}
                  result={policyResult()}
                  onSave={(policy) => { setPolicyResult({}); sendAgentd({ kind: 'agent_set_policy', policy }); }}
                />
              </section>
            </Show>
            <Show when={managerTab() === 'new'}>
              {/* The New session pane is one scroller holding the launcher
                  and History: shorter than the launcher alone, it scrolls
                  as a whole rather than clipping the Start button, and the
                  scroll stays here rather than reaching the window frame. */}
              <div data-testid="agents-new-pane" style={{ flex: 1, 'min-height': 0, display: 'flex', 'flex-direction': 'column', overflow: 'auto', 'overscroll-behavior': 'contain' }}>
                <section data-testid="agents-launcher" style={{ 'flex-shrink': 0 }}>
                  {launcher}
                </section>
                <section
                  data-testid="agents-history-pane"
                  style={{ flex: 1, 'min-height': '220px', overflow: 'hidden', border: `0 solid ${tokens.borderMenu}`, 'border-top-width': '1px' }}
                >
                  {historyPanel}
                </section>
              </div>
            </Show>
          </div>
          <Splitter
            container={managerBody}
            min={45}
            max={80}
            thickness={5}
            onChange={setManagerSplit}
            data-testid="agents-manager-splitter"
          />
          <section
            data-testid="agents-running-pane"
            style={{ 'min-width': 0, 'min-height': 0, display: 'flex', 'flex-direction': 'column', background: tokens.bgInset }}
          >
            <div style={{ padding: `${tokens.spaceMd}px`, font: tokens.type.titleSm, color: tokens.fg }}>
              Running
            </div>
            <div style={{ flex: 1, 'min-height': 0, overflow: 'hidden' }}>{rosterPane}</div>
          </section>
        </div>
      </div>
    </>
  );

  const sessionView = (
    <>
    {closeDialog}
    {renameDialog}
    {attachPicker}
    {savePicker}
    <div style={{ height: '100%', display: 'flex', 'flex-direction': 'column' }}>
      {menubar}
      <div
        data-testid="ai-body"
        style={{
          flex: 1,
          'min-height': 0,
          display: 'flex',
          // One row, clamped to the body — the same `grid-template-rows`
          // + `overflow: hidden` pair wash-edit's and wash-fm's split
          // bodies use. The row is otherwise implicit and auto-sized, so
          // its height is a question about content rather than about the
          // window; minmax(0, 1fr) makes it the body's height flat out,
          // which is the precondition for each pane scrolling its own
          // way. Without it, a row that outgrew the window would hand
          // the scrollbar to the window frame (whose app slot is
          // `overflow: auto`) — one scrollbar moving both panes.
          'grid-template-rows': 'minmax(0, 1fr)',
          overflow: 'hidden',
        }}
      >
        <WorkspaceLayout jumpTo={jumpTo} showReferences={!!sessionKey() && showRefs()} toggleReferences={toggleRefs}
          references={
            <References events={events()} resolver={resolver()} cwd={row()?.cwd}
              onClose={toggleRefs} onJump={seq => setJumpTo({ seq })}
              onInsert={text => setDraftIn({ text, seq: ++draftSeq })}
              onReveal={token => sendLocal({ kind: 'editor_show', token, reveal: true })} />
          } onAnswer={answer} onQuestionAnswer={answerQuestion} frame={workspaceFrame()} result={workspaceResult()} currentSessionID={row()?.session_id}
          onAction={(name, args) => sendAgentd({ kind: 'workspace_action', key: sessionKey(), name, arguments: args })}>
          <Show
            when={sessionKey()} keyed
            fallback={
              <div style={{ padding: `${tokens.spaceXl}px`, color: tokens.fgMuted }}>
                <Show
                  when={autostart()}
                  fallback={
                    <>
                      <div style={{ 'margin-bottom': `${tokens.spaceMd}px` }}>This window is not attached to a session.</div>
                      <Button onClick={() => sendLocal({ kind: 'open_agents' })}>Open Agents</Button>
                    </>
                  }
                >
                  {booting}
                </Show>
              </div>
            }
          >
            <AgentSession
              events={events}
              asks={asks}
              questions={questions}
              onQuestionAnswer={answerQuestion}
              status={status}
              statusExtra={<Show when={switchingDaybreak()} fallback={
                <Show when={schedule()}>{task => <ScheduleStatus edit={editSchedule} task={task()} />}</Show>
              }>
                <span role="status" style={{ color: tokens.fgInfo }}>Switching Daybreak Blue…</span>
              </Show>}
              onSend={switchingDaybreak() ? undefined : (text, blocks) => sendAgentd({ kind: 'agent_prompt', key: sessionKey(), text, blocks })}
              onRemoveRoot={(path) => sendAgentd({ kind: 'agent_remove_root', key: sessionKey(), path })}
              insertDraft={draftIn}
              onPickFiles={() =>
                new Promise<string[]>((resolve) => {
                  // A picker already open would strand the earlier waiter.
                  finishAttach([]);
                  attachResolve = resolve;
                  setAttaching(true);
                })
              }
              onAnswer={answer}
              onCancel={() => sendAgentd({ kind: 'agent_cancel', key: sessionKey() })}
              onPendingCancel={(id) => sendAgentd({ kind: 'agent_pending_cancel', key: sessionKey(), id })}
              onPendingSteer={(id) => sendAgentd({ kind: 'agent_pending_steer', key: sessionKey(), id })}
              onSetMode={(mode) => sendAgentd({ kind: 'agent_set_mode', key: sessionKey(), mode })}
              onSetConfig={(id, value) => sendAgentd({ kind: 'agent_set_config', key: sessionKey(), id, value })}
              resolver={resolver()} jumpTo={jumpTo}
            />
          </Show>
        </WorkspaceLayout>
      </div>
    </div>
    </>
  );

  return (
    <Show
      when={!protocolError()}
      fallback={<div data-testid="ai-protocol-error" style={{ padding: `${tokens.spaceXl}px`, color: tokens.fgDanger, font: tokens.type.textMd }}>{protocolError()}</div>}
    >
      <Show when={restarting()} keyed>{task =>
        <ConfirmDialog title="Restart fresh?" confirmLabel="Restart fresh"
          onCancel={() => setRestarting(undefined)}
          onConfirm={() => { setRestarting(undefined); scheduleAction('restart', task); }}>
          Run “{task.name}” now in a new conversation without the previous chat.
          The schedule will move to the new conversation and keep its timing and settings.
          {task.paused ? ' It will stay paused.' : ''}
        </ConfirmDialog>
      }</Show>
      <Show when={removing()} keyed>{task =>
        <RemoveSchedule task={task} cancel={() => setRemoving(undefined)}
          remove={() => { setRemoving(undefined); scheduleAction('remove', task); }} />
      }</Show>
      <Show when={editing()} keyed>
        {task => <ScheduleEditor task={task} act={scheduleAction} error={scheduleError()}
          close={() => { setEditing(undefined); setScheduleError(''); }} />}
      </Show>
      <Show when={!editing() && scheduleError()}>
        <Overlay onDismiss={() => setScheduleError('')}>
          {scheduleError()} <Button onClick={() => setScheduleError('')}>Close</Button>
        </Overlay>
      </Show>
      <Show when={role() === 'manager'} fallback={sessionView}>{managerView}</Show>
    </Show>
  );
};

defineWashApp('wash-app-ai', App);
defineWashApp('wash-app-agents', App);

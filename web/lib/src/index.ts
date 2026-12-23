/// <reference path="./window-wash.d.ts" />

export { tokens, accentColor } from './tokens';
export type { Tokens } from './tokens';
export { packs, availablePacks, defaultPackId, getPack, applyScheme, washAppearance, onAppearanceChange } from './packs';
export type { Pack } from './packs';
export { LogRow } from './log-row';
export { severityColor } from './severity';
export { fmtBytes, fmtRate, fmtUptime, fmtClockTime } from './format';
export { saveDownload, saveDownloadURL } from './save-download';
export { createAppBus } from './app-bus';
export type { AppBus, AppBusMessage, AppBusMsgBound, AppBusOptions } from './app-bus';
export { Button } from './button';
export type { ButtonProps, ButtonVariant, ButtonSize } from './button';
export { Menu, MenuItem, MenuSeparator, ShortcutHint } from './menu';
export { Tab, TAB_HEIGHT } from './tab';
export type { TabProps } from './tab';
export { MenuBar, kbdStyle } from './menubar';
export {
  PlacesBar,
  groupTint,
  groupTintIndex,
  PLACES_AGENT,
  PLACES_FILES,
  PLACES_EDITOR,
  PLACES_TERMINAL,
  type PlacesView,
} from './places-bar';
export type { MenuBarProps, MenuBarMenu } from './menubar';
export type { MenuProps, MenuItemProps } from './menu';
export { Overlay, ConfirmDialog } from './overlay';
export type { OverlayProps, ConfirmDialogProps } from './overlay';
export { StatusBar } from './status-bar';
export type { StatusBarProps } from './status-bar';
export { Chip } from './chip';
export type { ChipProps, ChipTone } from './chip';
export { FilePicker } from './file-picker';
export type { FilePickerProps, FilterSpec } from './file-picker';
export { Splitter } from './splitter';
export type { SplitterProps, SplitterOrientation } from './splitter';
export { VirtualGrid } from './virtual-grid';
export type { VirtualGridProps } from './virtual-grid';
export { FileTree, isDirLike } from './file-tree';
export type { FileTreeProps, FileTreeRow, FileTreeColumn, FileTreeEntry } from './file-tree';
export {
  Terminal,
  TERM_FONTS,
  TERM_DEFAULT_FONT_ID,
  TERM_DEFAULT_FONT_SIZE,
  TERM_MIN_FONT_SIZE,
  TERM_MAX_FONT_SIZE,
  fontById,
  TERM_THEMES,
  themeById,
  parseOsc7,
  TERM_SCROLLBACK_LINES,
} from './terminal';
export type { TerminalProps, TerminalAPI, TermFont, TermModes, TermTheme, TermSearchOptions, TermCursorStyle, TermLinks } from './terminal';
export type { TermNotification } from './term-notify';
export {
  washCopyText, washPasteText, systemCopyText, systemCopyTextChecked,
  resolvePaste, systemSeen, markSystemSeen,
  washSetSelection, washSelectionText, pasteSelectionAt, PASTE_SELECTION_EVENT,
} from './clipboard';
export type { PasteSelectionEvent } from './clipboard';
export { shortcutHint, CLIPBOARD_BINDINGS, TERMINAL_BINDINGS } from './clipboard-bindings';
export type { ClipboardAction, ClipboardBinding } from './clipboard-bindings';
export { analyzePaste, joinWrapped } from './paste-analyze';
export type { PasteAnalysis, PasteIssue, PasteOptions } from './paste-analyze';
export { Markdown, parseBlocks, parseInline } from './markdown';
export { highlightSpans, syntaxLang } from './syntax';
export { ROLE_COLOR as syntaxColors } from './markdown';
export type { MarkdownProps, Align } from './markdown';
export { WebLink, pathResolver, LinkText, isWebURL, linkTokens, looksLikePath, pathTokens, trimURL, urlTokens } from './path-links';
export { MenuPicker, filterOptions } from './menu-picker';
export type { MenuPickerProps, PickerOption } from './menu-picker';
export type { PathHit, PathLinks, PathResolver } from './path-links';
export { AgentSession } from './agent-session';
export { QuestionPanel } from './question-panel';
export type { QuestionAnswers, QuestionPanelProps } from './question-panel';
export type { AgentSessionProps, AgentStatus, PromptBlock, InsertedDraft } from './agent-session';
export { applyAgentEvent, mergeAgentEvents, TranscriptHeld, utf8Len } from './agent-events';
export type { ApplyResult } from './agent-events';
// The roster (docs/SIDEBAR.md M2): com.wash.ai's list pane, and the
// desktop rail's questions. Its types are agentproto's (below).
export { AgentAsks, AgentRoster, stateLabel, fmtElapsed, fmtAgo } from './agent-roster';
// The one agent-state vocabulary (docs/AGENT_MESSENGER.md M5): four
// surfaces render it, so it lives here rather than in any one of them.
export {
  AGENT_STATES,
  agentStateColor,
  agentStateLabel,
  agentActivityLabel,
  agentActivityColor,
  agentActivityPulses,
  isWorking,
  needsHuman,
  type AgentState,
} from './agent-status';
// The bulk queue (docs/SIDEBAR.md M3): com.wash.fm's Jobs strip, and the
// desktop rail until M3c retires that use.
export { BulkJobs } from './bulk-jobs';
export type { BulkJobsProps, BulkJob } from './bulk-jobs';
export { BulkConflictOverlay } from './bulk-conflict';
export type { BulkConflictOverlayProps, BulkConflict } from './bulk-conflict';
// wash-priv's queue + password modal. Shared since docs/SIDEBAR.md M4:
// the rail renders them for THIS host, and com.wash.priv's own modal
// renders them for whichever host raised the escalation.
export { PrivWidget } from './priv-queue';
export type { PrivWidgetProps, PrivReq, PrivStatus, PrivKind } from './priv-queue';
export { PrivUnlockOverlay } from './priv-unlock';
export type { PrivUnlockOverlayProps, PrivUnlockState } from './priv-unlock';
export { b64encode, b64decode, encryptPassword } from './priv-crypto';
export type { AgentRosterProps } from './agent-roster';
// The agentd protocol, generated from internal/agentproto (docs/AGENT_PROTOCOL.md).
// A namespace, like the Go package: agentproto.Row, agentproto.State, …
export * as agentproto from './agent-protocol.gen';
export { defineWashApp } from './define-app';
export { ensureScrollbarStyles, WASH_SCROLL_CLASS, WASH_SCROLL_GUTTER_CLASS, WASH_SCROLL_HIDDEN_CLASS } from './scrollbars';
export { ensureHitStyles, HIT_ATTR } from './hit';
export type { WashAppProps, DefineWashAppOptions } from './define-app';
export { defineSettingsPanel, PANEL_PORT_PROP } from './define-settings-panel';
export type {
  SettingsPanelPort,
  SettingsPanelProps,
  DefineSettingsPanelOptions,
} from './define-settings-panel';
export { Section, Row, SmallBtn, Select, Input, SearchField, Checkbox, ServiceBadge } from './panel-kit';
export { TransportControls, VolumeSlider, NowPlaying, SeekBar, MediaList } from './media';
export type { TransportControlsProps, VolumeSliderProps, NowPlayingProps, SeekBarProps, MediaListProps } from './media';
export { createAudioSource } from './audio-source';
export type { AudioSource, AudioSnapshot, AudioSourceOptions } from './audio-source';
export { createFileClient } from './file-client';
export type { FileClient, FileClientOptions, FileUrlOptions } from './file-client';
export { washAssetUrl } from './assets';
export { IngressFrame } from './ingress-frame';
export type { IngressFrameProps } from './ingress-frame';
export { createIngressHeal, ingressBase } from './ingress-heal';
export type { IngressHeal, IngressHealOptions } from './ingress-heal';
export { installIngressClipboardBridge } from './ingress-clipboard';
export { installIngressFocusBridge } from './ingress-focus';
export {
  SCREENSAVERS,
  RANDOM_SAVER,
  SCREENSAVER_DEFAULTS,
  getSaver,
  saverThumbnailPath,
  loadSaver,
  normalizeScreensaver,
  resolveSaver,
  optionValues,
  showScreensaver,
  startScreensaverHost,
  noteUserActivity,
} from './screensaver';
export type { SaverOption, SaverModule, SaverHandle, SaverDesc, ScreensaverConfig, ScreensaverHost, ScreensaverView } from './screensaver';
export { CascadeMenu, Submenu } from './submenu';

export { PaneTabs } from './pane-tabs';
export { TextDialog } from './text-dialog';

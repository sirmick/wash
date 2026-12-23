# Open bugs

- **Approval prompts can omit the file or tool.** The edit and MCP cases in
  the [ACP fixtures](internal/acp/testdata/wire/codex-openrouter-workspace-write-2.12.1/)
  include an edit whose path is only in `locations` and tool requests without
  a title or input. [toolRequest and askDetail](apps/agentd/be/acp.go) rely
  on the title and input for these cases. Replay both through the prompt
  builder and check the displayed path and tool identity against the
  preceding update with the same call ID.
- **One compositor crash during Xwayland restart.** A display torture run
  produced a SIGSEGV with an unsymbolized release backtrace. Twenty repeats
  did not reproduce it. The cause is unknown. Repeat the
  [restart scenario](e2e/torture/crash.tort.ts) on the current compositor
  with matching debug symbols and retain a symbolized stack if it recurs.

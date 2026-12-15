package agentd

import (
	"os"
	"time"

	"github.com/sirmick/wash/internal/acp"
	"github.com/sirmick/wash/internal/swarm"
	"github.com/sirmick/wash/internal/workspacemcp"
)

// Discovery is read-only and available before setup. Report limits honestly:
// adapter mode names and role instructions do not establish a sandbox
// guarantee. A member gets its guide and what it can act on; an
// orchestrator, or a session with no workspace yet, gets the reference for
// setting one up.
func (ws *workspaceService) about(h *hosted) workspacemcp.Discovery {
	caller := map[string]any{"provider": h.agent, "session_id": h.sessionID, "role": "unattached"}
	// Which catalog this host serves the caller from: a workspace file's
	// model ids are catalog-specific, and the mismatch showed only at launch.
	if h.catalog != "" {
		caller["catalog"] = h.catalog
	}
	if w := ws.store.View(h.sessionID); w != nil {
		caller["workspace_id"] = w.ID
		for _, m := range w.Members {
			if m.Session == h.sessionID {
				caller["member_id"], caller["key"], caller["can_spawn"] = m.ID, memberRef(m), m.CanSpawn
				caller["role"] = "member"
				if m.ID == w.Lead {
					caller["role"] = "orchestrator"
				}
				break
			}
		}
	}
	member := caller["role"] == "member"
	result := workspacemcp.About(member)
	result.Caller = caller
	h.mu.Lock()
	mode, yolo := h.mode, h.yolo
	options := append([]acp.ConfigOption(nil), h.configs...)
	settings := map[string]string{}
	for _, c := range h.configs {
		settings[c.ID] = c.CurrentValue
	}
	h.mu.Unlock()
	permissions := map[string]any{
		"adapter_mode": mode, "adapter_settings": settings,
		"host_auto_approval": yolo,
		"active_capability":  h.capability,
	}
	// Workspace-scoped approvals, reported because an agent reasoning about
	// what it may do should not have to infer it from which prompts it
	// stopped seeing. Rules only — they say what was granted; they are not
	// a claim about what the host would otherwise have asked.
	if id, name, wpol := workspaceApprovalPolicy(h.sessionID); id != "" {
		rules := make([]map[string]string, 0, len(wpol.Rules))
		for _, r := range wpol.Rules {
			rules = append(rules, map[string]string{"match": r.Match, "decision": r.Decision})
		}
		permissions["workspace_approvals"] = map[string]any{
			"workspace": name,
			"rules":     rules,
			"scope":     "every member of this workspace, in any directory; consulted only where the host policy does not decide; ends with the workspace",
		}
	}
	result.Permissions = permissions
	if member {
		return result
	}

	caller["config_options"] = options
	permissions["host_policy_enabled"] = hostedPolicy().Enabled
	permissions["approval_order"] = "host policy rules, then session auto-approval, then human approval (or cancellation if unavailable/disabled)"
	permissions["filesystem_enforcement"] = "unknown: provider-specific; not verified by Wash workspace discovery"
	// Per provider: the adapter and versions the profile is verified on,
	// the version this host last ran, and so the enforcement a reviewer
	// launched now would record. A reviewer launches on every provider;
	// this says how much of its read-only restriction the adapter carries.
	claude := reviewerHost("claude")
	claude["provider"], claude["tools"], claude["adapter_enforcement"] = "claude", []string{"Read", "Glob", "Grep", "scoped Wash coordination"}, "provider tool allowlist plus host write/terminal denial; not an OS sandbox"
	opencode := reviewerHost("opencode")
	opencode["provider"], opencode["tools"], opencode["adapter_enforcement"] = "opencode", []string{"read", "glob", "grep", "todowrite", "scoped Wash coordination"}, "write, edit, patch, bash, task, webfetch and skill tools removed and denied by launch configuration; not an OS sandbox"
	permissions["reviewer_capability_profiles"] = map[string]any{
		"claude": claude, "opencode": opencode,
		"codex":  map[string]any{"enforcement": enforcementHost, "launches": true, "note": "read-only mode uses a writable sandbox; the adapter's own tools are not restricted"},
		"gemini": map[string]any{"enforcement": enforcementHost, "launches": true},
		"levels": map[string]string{
			enforcementAdapter:    "the adapter's verified tool allowlist, plus Wash's host guards",
			enforcementUnverified: "the same allowlist on an adapter version Wash has not verified",
			enforcementHost:       "Wash's host guards only: file writes and terminals refused through its ACP layer, edit/execute permissions denied, coordination tools scoped; the adapter's own tools unrestricted, so read-only rests on instruction",
		},
		"recorded": `on the member as applied.enforcement, in the configure receipt's advisories, and as [enforcement <level>] on its Reviewed-by trailer when less than "adapter"`,
		"strict":   `enforcement:"adapter" on the member refuses to launch (at configure and preview, where this host has run the provider) unless the adapter enforces it at a verified version`,
	}
	permissions["launch_setting_support"] = map[string]any{
		"launch_options":               launchOptionCatalog(),
		"reviewer":                     providerCapability["reviewer"],
		"subagents":                    providerCapability["subagents"],
		"scope":                        `which providers' adapters enforce capability:"reviewer" and subagents:"deny" themselves. Both are advisory: on another provider the member launches, Wash applies its host guards, the receipt's advisories say so, and applied on the member records what held (subagents "denied" or "instructed")`,
		"instructing_a_member_instead": "a member told not to spawn agents is not the same as one that cannot: can_spawn:false removes its Wash spawning authority only",
	}
	permissions["approval_profiles"] = map[string]any{
		"values":   []string{"ask", "auto"},
		"default":  "unset follows the launcher: the member is auto-approved while the session that launched it is, and follows the orchestrator's later toggles; reviewers never inherit",
		"ask":      "always ask the human, whatever the orchestrator does",
		"auto":     "host auto-approval from launch; host policy denies still win; every approval is narrated in the member's transcript",
		"granting": "only a session that is itself auto-approved can configure an auto member (children stay within the launcher's authority)",
		"lifetime": "kept on the member across a wash restart and restored on resume; ends with the workspace",
		"reviewer": "capability reviewer cannot be combined with auto",
	}
	// Which workspaces are open, and whether their orchestrators run here:
	// a stale one holding a QA directory is ended with workspace_end
	// workspace_id. And which agentd this is, when two are serving.
	for _, w := range ws.store.Snapshot().Workspaces {
		if w.State == "ended" {
			continue
		}
		result.OpenWorkspaces = append(result.OpenWorkspaces, openWorkspaceRow(w, h.sessionID))
	}
	bin, _ := os.Executable()
	result.Agentd = map[string]any{"binary": bin, "pid": os.Getpid(), "started_at": agentdStarted.UTC().Format(time.RFC3339)}
	return result
}

// agentdStarted is when this agentd started, for about.
var agentdStarted = time.Now()

// openWorkspaceRow is one open workspace as about lists it, with what the
// caller can do about it. Two things that read as contradictions are
// spelled out (Redoubt, WASH-R43 and the 16:09Z restart): a workspace is
// led only by its orchestrator's session, so another session's routes are
// to resume that session or to end the workspace and configure anew; and a
// restart pauses every workspace while its orchestrator's session comes
// back on its own, so "paused" with the orchestrator running means a
// resume is owed, not that anything is wrong.
func openWorkspaceRow(w swarm.Workspace, caller string) map[string]any {
	lead := workspaceLeadSession(w)
	running := hostedBySession(lead) != nil
	row := map[string]any{"id": w.ID, "name": w.Name, "state": w.State, "project_root": w.Root, "orchestrator_running": running}
	if w.Phase != "" {
		row["phase"] = w.Phase
	}
	switch {
	case lead == caller:
		row["lead"] = "this session"
	case running:
		row["lead"] = "another session, running"
		row["routes"] = "only its orchestrator's session leads it: continue in that session, or workspace_end {workspace_id} here and configure a new workspace (its members and their context end with it)"
	default:
		row["lead"] = "another session, not running"
		row["routes"] = "only its orchestrator's session leads it: resume that session (the Agent window lists it), or workspace_end {workspace_id} here and configure a new workspace (its members and their context end with it)"
	}
	if w.State == "paused" && running {
		row["resume_needed"] = true
		row["hint"] = "paused by a restart or a stopped turn while the orchestrator's session is up; nothing is wrong. It continues when the orchestrator resumes: member_control {action:resume} on the orchestrator from its own session, or the Agent window's Resume"
	}
	return row
}

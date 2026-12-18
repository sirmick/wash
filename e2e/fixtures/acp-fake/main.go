// acp-fake — a deterministic ACP agent for the e2e suite.
//
// The real thing needs an API key, a network, money and patience, and it
// answers differently every time — none of which belongs in a test. This
// speaks the same wire instead, from a recorded script.
//
// The frames it replays were CAPTURED from real adapters (claude-agent-acp
// 0.64.2 and codex-acp 1.1.9) with the conformance test's tracer, not
// invented — so a shape that drifts upstream fails the conformance check
// first, and this fixture is updated from a fresh capture rather than
// from someone's memory of the spec.
//
// Installed on PATH under the name of the adapter it stands in for
// (`codex-acp`), so nothing in production has to know it exists.
//
// Behaviour is driven by the prompt text, which keeps the e2e readable:
//
//	"ask"        → requests permission, then reports what was answered
//	"echoblocks" → reports the content blocks the prompt carried
//	"launchinfo" → reports its own argv, $WASH_FAKE_MARK and which keys it got
//
// Run as `opencode`, it offers OpenCode's options instead (opencode.go).
//
//	"crash"  → says why on stderr and exits mid-turn (the adapter died)
//	anything → a short markdown reply with a tool call
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var sessionID = "fake-session-1"

// A 1x1 transparent PNG. Small enough to inline, real enough that the
// browser decodes it — a broken <img> would still "be visible" to a
// naive assertion, so the test checks naturalWidth instead.
const onePixelPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

func main() {
	if os.Getenv("WASH_FAKE_WORKSPACE") == "1" || os.Getenv("WASH_FAKE_DAYBREAK") != "" {
		sessionID = fmt.Sprintf("fake-session-%d", os.Getpid())
	}
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 0, 64<<10), 8<<20)
	out := bufio.NewWriter(os.Stdout)

	for in.Scan() {
		var m map[string]any
		if err := json.Unmarshal(in.Bytes(), &m); err != nil {
			continue
		}
		method, _ := m["method"].(string)
		id, hasID := m["id"]

		// A response to something WE asked (the permission request). The
		// turn is blocked on it, exactly as a real agent's turn is.
		if hasID && method == "" {
			// Distinguish "worked, no body" from "refused". A successful
			// fs/write_text_file replies with a null result, so a nil
			// value alone cannot tell the two apart — an error is tagged
			// instead, and a bodyless success becomes an empty map.
			v := m["result"]
			if e, bad := m["error"]; bad {
				v = map[string]any{"__error": e}
			} else if v == nil {
				v = map[string]any{}
			}
			deliver(fmt.Sprint(id), v)
			continue
		}

		switch method {
		case "initialize":
			reply(out, id, map[string]any{
				"protocolVersion": 1,
				"agentCapabilities": map[string]any{
					"loadSession":        true,
					"promptCapabilities": map[string]any{"image": true, "embeddedContext": true},
				},
				"agentInfo":   map[string]any{"name": "acp-fake", "title": "Fake Agent", "version": "1.0.0"},
				"authMethods": []any{},
			})

		case "session/new":
			if os.Getenv("WASH_FAKE_DAYBREAK") != "" && !acceptDaybreak(out, id) {
				continue
			}
			captureWorkspace(m)
			reply(out, id, map[string]any{
				"sessionId": sessionID,
				"modes": map[string]any{
					"currentModeId": "agent",
					"availableModes": []any{
						map[string]any{"id": "read-only", "name": "Read-only", "description": "Requires approval."},
						map[string]any{"id": "agent", "name": "Agent", "description": "Read and edit, run commands."},
						map[string]any{"id": "agent-full-access", "name": "Agent (full access)", "description": "No approval required."},
					},
				},
				"configOptions": initialConfigOptions(),
			})

		case "session/set_config_option":
			params, _ := m["params"].(map[string]any)
			cfgID, _ := params["configId"].(string)
			val, _ := params["value"].(string)
			if isOpencode() {
				result, err := opencodeSetConfig(cfgID, val)
				if err != nil {
					replyErr(out, id, -32602, err.Error())
				} else {
					reply(out, id, result)
				}
				continue
			}
			if os.Getenv("WASH_FAKE_WORKSPACE") == "1" {
				result, err := workspaceSetConfig(cfgID, val)
				if err != nil {
					replyErr(out, id, -32602, err.Error())
				} else {
					reply(out, id, result)
				}
				continue
			}
			// The agent's answer is authoritative and returns the WHOLE
			// list, which is why the client replaces rather than patches.
			reply(out, id, configState(cfgID, val))

		case "session/set_mode":
			params, _ := m["params"].(map[string]any)
			mode, _ := params["modeId"].(string)
			reply(out, id, nil)
			// A real agent confirms with current_mode_update, so the UI
			// follows the wire rather than its own optimism.
			notify(out, update(map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": mode}))

		case "session/close":
			if os.Getenv("WASH_FAKE_DAYBREAK") != "" {
				_ = os.WriteFile(os.Getenv("WASH_FAKE_DAYBREAK_FILE"), []byte("closed"), 0600)
			}
			reply(out, id, map[string]any{})

		case "session/load":
			captureWorkspace(m)
			// A load MUST replay the conversation before it answers.
			// Reproducing that ordering is the point of covering it here.
			if os.Getenv("WASH_FAKE_DAYBREAK") != "" {
				state, _ := os.ReadFile(os.Getenv("WASH_FAKE_DAYBREAK_FILE"))
				if string(state) != "closed" {
					write(out, map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32602, "message": "Thread in use", "data": map[string]any{"reason": "thread_active_writer"}}})
					continue
				}
				if !acceptDaybreak(out, id) {
					continue
				}
				notify(out, chunk("Should not duplicate replay"))
				reply(out, id, configState("model", "fast"))
				continue
			}
			notify(out, chunk("Earlier in this session we discussed **resuming**."))
			reply(out, id, nil)

		case "session/prompt":
			if selfRunning.Load() {
				fmt.Fprintln(os.Stderr, "acp-fake: prompt swallowed: it arrived during the agent's own turn")
				continue
			}
			go runTurn(out, m)

		case "session/cancel":
			cancelled.Store(true)

		default:
			if hasID {
				replyErr(out, id, -32601, "method not found: "+method)
			}
		}
	}
}

var (
	cancelled atomic.Bool
	// selfRunning is a turn the agent started itself (selfTurn), and
	// selfTurnNext asks for one after the current turn.
	selfRunning  atomic.Bool
	selfTurnNext atomic.Bool
	reqSeq       atomic.Int64
	// scriptN indexes into the ACP_FAKE_SCRIPT replies (see runTurn).
	scriptN atomic.Int64
)

// scriptedReply returns the next canned reply from the JSON string array in
// $ACP_FAKE_SCRIPT, if the env is set — the seam the screenshot capture uses
// to pose a natural-looking conversation without touching what the e2e
// suite asserts on. Returns "", false in normal (test) runs.
func scriptedReply() (string, bool) {
	path := os.Getenv("ACP_FAKE_SCRIPT")
	if path == "" {
		return "", false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	var replies []string
	if json.Unmarshal(raw, &replies) != nil || len(replies) == 0 {
		return "", false
	}
	n := int(scriptN.Add(1)) - 1
	if n >= len(replies) {
		n = len(replies) - 1
	}
	return replies[n], true
}

func runTurn(out *bufio.Writer, m map[string]any) {
	cancelled.Store(false)
	text := promptText(m)
	raw := promptTextRaw(m)
	id := m["id"]
	if os.Getenv("WASH_FAKE_WORKSPACE") == "1" && raw == "workspace_activity" {
		notify(out, update(map[string]any{"sessionUpdate": "usage_update", "used": 14689, "size": 258400}))
		notify(out, update(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "Checking the implementation."}}))
		time.Sleep(2 * time.Second)
		notify(out, update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "activity-test", "title": "Running test suite", "kind": "execute", "status": "in_progress"}))
		time.Sleep(2 * time.Second)
		notify(out, update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": "activity-test", "status": "completed"}))
		notify(out, chunk("Activity fixture complete"))
		time.Sleep(2 * time.Second)
		reply(out, id, map[string]any{"stopReason": "end_turn"})
		return
	}
	// Background work a member leaves running: reported as an async task
	// that outlives the turn and finishes a few seconds later.
	background := os.Getenv("WASH_FAKE_WORKSPACE") == "1" && strings.Contains(raw, "BACKGROUND_WORK")
	if background {
		notify(out, update(map[string]any{"sessionUpdate": "async_task_spawned", "asyncTaskId": "bg-1", "name": "Background task", "description": "sleep 6 && echo ok", "taskType": "local_bash", "canStop": true}))
		defer func() {
			go func() {
				time.Sleep(6 * time.Second)
				notify(out, update(map[string]any{"sessionUpdate": "async_task_state_update", "asyncTaskId": "bg-1", "state": "completed"}))
			}()
		}()
	}
	if text, ok := workspaceScript(raw); ok {
		// HANG_TURN: a turn that never ends and ignores a cancel, as the
		// Redoubt member's did once claude-agent-acp swallowed its prompt.
		if text == hangTurn {
			notify(out, chunk("Working on it."))
			return
		}
		// SELF_TURN: after this turn the agent wakes itself (a background
		// task finished) and runs a turn of its own.
		if selfTurnNext.Swap(false) {
			defer func() { go selfTurn(out) }()
		}
		notify(out, update(map[string]any{"sessionUpdate": "usage_update", "used": 2048, "size": 32000}))
		// Preserve JSON option names verbatim through the Markdown transcript.
		if strings.HasPrefix(text, "WORKSPACE_") {
			text = "```\n" + text + "\n```"
		}
		notify(out, chunk(text))
		reply(out, id, map[string]any{"stopReason": "end_turn"})
		return
	}

	notify(out, update(map[string]any{
		"sessionUpdate": "usage_update", "used": 14689, "size": 258400,
	}))

	if strings.Contains(text, "crash") {
		// The adapter dies mid-turn: the prompt is never answered, the
		// pipe closes, and the last thing on stderr is the only clue. This
		// is what an expired token or a bubblewrap refusal looks like from
		// wash's side, and it is what the exit watcher exists for.
		fmt.Fprintln(os.Stderr, "acp-fake: fatal: simulated crash (token expired)")
		os.Exit(3)
	}

	if strings.Contains(text, "launchinfo") {
		// Report how THIS process was started: the extra argv wash added
		// and one marker variable. agents.json can override the command,
		// append args and add environment; none of that is observable
		// from the UI, so the adapter says what it actually got.
		notify(out, chunk(fmt.Sprintf("LAUNCH<<args=%s mark=%s>>",
			strings.Join(os.Args[1:], ","), os.Getenv("WASH_FAKE_MARK"))))
		notify(out, chunk(" "+keyReport()))
		reply(out, id, map[string]any{"stopReason": "end_turn"})
		return
	}

	if strings.Contains(text, "mentionjournal") {
		notify(out, chunk("See [listening journal](analysis/README.md#first-live-psk31)."))
		reply(out, id, map[string]any{"stopReason": "end_turn"})
		return
	}

	if strings.Contains(text, "mentionartifacts") {
		notify(out, chunk("See [report](../my report.md#L2), `../build.bin` and `../src/`."))
		reply(out, id, map[string]any{"stopReason": "end_turn"})
		return
	}
	if strings.Contains(text, "mentionfiles") {
		// Prose that names files the way an agent does: a path with a line
		// in backticks, a bare relative path, and one outside any project.
		// The transcript links the ones within the filesystem root.
		notify(out, chunk("See `notes.md:2` and src/app.go, not /etc/hosts."))
		reply(out, id, map[string]any{"stopReason": "end_turn"})
		return
	}

	if strings.Contains(text, "echoblocks") {
		// Report the SHAPE of the prompt that arrived — one entry per
		// content block, type first. A composer that says it attached
		// something proves nothing; this is how a spec sees that the
		// image or the resource_link actually reached the wire.
		notify(out, chunk("BLOCKS<<"+blockSummary(m)+">>"))
		reply(out, id, map[string]any{"stopReason": "end_turn"})
		return
	}

	if strings.Contains(text, "elicit") {
		// A structured question, the way claude-agent-acp forwards Claude
		// Code's AskUserQuestion: a form with one field per question and a
		// custom-answer field beside each. The turn waits for the human.
		rid := reqSeq.Add(1) + 5000
		opt := func(label, desc string) map[string]any {
			return map[string]any{"const": label, "title": label, "description": desc}
		}
		request(out, rid, "elicitation/create", map[string]any{
			"sessionId": sessionID, "mode": "form", "message": "Please answer the following questions.",
			"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{
				"question_0":        map[string]any{"type": "string", "title": "Clock", "description": "Which clock source?", "oneOf": []any{opt("Monotonic", "Never goes back"), opt("Wall", "Follows the date")}},
				"question_0_custom": map[string]any{"type": "string", "title": "Other", "description": "Type your own answer, or add a note (optional)."},
				"question_1":        map[string]any{"type": "array", "title": "Targets", "description": "Which targets?", "items": map[string]any{"anyOf": []any{opt("rv32", ""), opt("x86", "")}}},
				"question_1_custom": map[string]any{"type": "string", "title": "Other", "description": "Type your own answer (optional)."},
			}},
		})
		res, _ := await(fmt.Sprint(rid)).(map[string]any)
		b, _ := json.Marshal(res["content"])
		notify(out, chunk(fmt.Sprintf("ELICIT<<%v %s>>", res["action"], b)))
		reply(out, id, map[string]any{"stopReason": "end_turn"})
		return
	}

	if strings.Contains(text, "background") {
		notify(out, update(map[string]any{"sessionUpdate": "async_task_spawned", "asyncTaskId": "bg-solo", "name": "Background task", "description": "make bench", "taskType": "local_bash"}))
		notify(out, chunk("Started in the background."))
		reply(out, id, map[string]any{"stopReason": "end_turn"})
		go func() {
			time.Sleep(4 * time.Second)
			notify(out, update(map[string]any{"sessionUpdate": "async_task_state_update", "asyncTaskId": "bg-solo", "state": "completed"}))
		}()
		return
	}

	if strings.Contains(text, "ask") {
		// A permission request, with the option kinds a real adapter
		// sends — this is what the sidebar and the inline row render.
		rid := reqSeq.Add(1) + 1000
		request(out, rid, "session/request_permission", map[string]any{
			"sessionId": sessionID,
			"toolCall": map[string]any{
				"toolCallId": "call-1",
				"title":      "echo hello > /tmp/wash-e2e-fake",
				"kind":       "execute",
				"rawInput":   map[string]any{"command": "echo hello > /tmp/wash-e2e-fake"},
			},
			"options": []any{
				map[string]any{"optionId": "reject", "name": "Deny", "kind": "reject_once"},
				map[string]any{"optionId": "allow", "name": "Allow Once", "kind": "allow_once"},
				map[string]any{"optionId": "allow_always", "name": "Always Allow", "kind": "allow_always"},
			},
		})
		// Block until answered, like a real turn does. Reporting the
		// outcome back into the transcript is what lets an e2e assert
		// that clicking Allow actually reached the agent, rather than
		// just that a button disappeared.
		res := await(fmt.Sprint(rid))
		notify(out, chunk("Permission outcome: "+outcomeOf(res)+"."))
		reply(out, id, map[string]any{"stopReason": "end_turn"})
		return
	}

	if strings.HasPrefix(text, "runcmd ") {
		// Exercise the terminal capability: hand the command to wash
		// rather than forking it here, then report what came back. This
		// is the whole point of the capability — the process is wash's,
		// and we only hold a reference to it.
		cmdline := strings.TrimSpace(strings.TrimPrefix(raw, "runcmd "))
		rid := reqSeq.Add(1) + 4000
		request(out, rid, "terminal/create", map[string]any{
			"sessionId": sessionID,
			"command":   "sh",
			"args":      []any{"-c", cmdline},
		})
		res, _ := await(fmt.Sprint(rid)).(map[string]any)
		tid, _ := res["terminalId"].(string)
		if tid == "" {
			notify(out, chunk("RAN<<REFUSED>>"))
			reply(out, id, map[string]any{"stopReason": "end_turn"})
			return
		}
		// Block until it exits, exactly as a real adapter does — the
		// handle came back immediately, the result did not.
		wid := reqSeq.Add(1) + 5000
		request(out, wid, "terminal/wait_for_exit", map[string]any{
			"sessionId": sessionID, "terminalId": tid,
		})
		exit, _ := await(fmt.Sprint(wid)).(map[string]any)
		// Then read the output, AFTER exit — the case that only works if
		// the terminal outlives its process.
		oid := reqSeq.Add(1) + 6000
		request(out, oid, "terminal/output", map[string]any{
			"sessionId": sessionID, "terminalId": tid,
		})
		outp, _ := await(fmt.Sprint(oid)).(map[string]any)
		body, _ := outp["output"].(string)
		code := "?"
		if exit != nil {
			if c, ok := exit["exitCode"].(float64); ok {
				code = fmt.Sprintf("%d", int(c))
			} else if sg, ok := exit["signal"].(string); ok && sg != "" {
				code = "signal:" + sg
			}
		}
		// Report a SUMMARY, not the whole output. wash already shows the
		// output in the terminal box; repeating it as prose buried that box
		// under a wall of text and auto-scrolled past it, which read as
		// "the terminal is not there".
		trimmed := strings.TrimSpace(body)
		if len(trimmed) > 120 {
			trimmed = trimmed[:120] + "…"
		}
		notify(out, chunk("RAN<<id="+tid+" exit="+code+" out="+trimmed+">>"))
		// Release it: the agent is done, and the record should go.
		relid := reqSeq.Add(1) + 7000
		request(out, relid, "terminal/release", map[string]any{
			"sessionId": sessionID, "terminalId": tid,
		})
		await(fmt.Sprint(relid))
		reply(out, id, map[string]any{"stopReason": "end_turn"})
		return
	}

	if strings.HasPrefix(text, "readfile ") {
		// Exercise the client's fs capability: ask wash for the file
		// rather than opening it ourselves, and report what came back.
		// A refusal (outside the session cwd) arrives as an error, which
		// deliver turns into a nil result — reported as REFUSED so a spec
		// can assert the sandbox held.
		path := strings.TrimSpace(strings.TrimPrefix(raw, "readfile "))
		rid := reqSeq.Add(1) + 2000
		request(out, rid, "fs/read_text_file", map[string]any{
			"sessionId": sessionID,
			"path":      path,
		})
		body := "REFUSED"
		if r, ok := await(fmt.Sprint(rid)).(map[string]any); ok {
			if c, ok := r["content"].(string); ok {
				body = c
			} else if e, bad := r["__error"]; bad {
				// Carry the reason: a spec asserting the sandbox held is
				// more useful when it can see WHY, and a bare REFUSED hid
				// a bug in the client half during development.
				body = fmt.Sprintf("REFUSED:%v", e)
			}
		}
		notify(out, chunk("READ<<"+body+">>"))
		reply(out, id, map[string]any{"stopReason": "end_turn"})
		return
	}

	if strings.HasPrefix(text, "writefile ") {
		// "writefile <path> <content>" — the write half of the same
		// capability. An error likewise becomes REFUSED.
		rest := strings.TrimSpace(strings.TrimPrefix(raw, "writefile "))
		path, content, _ := strings.Cut(rest, " ")
		rid := reqSeq.Add(1) + 3000
		request(out, rid, "fs/write_text_file", map[string]any{
			"sessionId": sessionID,
			"path":      path,
			"content":   content + "\n",
		})
		body := "REFUSED"
		if r, ok := await(fmt.Sprint(rid)).(map[string]any); ok {
			if _, bad := r["__error"]; !bad {
				body = "OK"
			}
		}
		notify(out, chunk("WROTE<<"+body+">>"))
		reply(out, id, map[string]any{"stopReason": "end_turn"})
		return
	}

	// Scripted mode (screenshot capture only): stream the next canned
	// reply instead of the fixed test text. Keywords above still work, so
	// a script can mix prose turns with runcmd/readfile turns.
	if scripted, ok := scriptedReply(); ok {
		for _, line := range strings.SplitAfter(scripted, "\n") {
			if cancelled.Load() {
				break
			}
			if line != "" {
				notify(out, chunk(line))
			}
		}
		stop := "end_turn"
		if cancelled.Load() {
			stop = "cancelled"
		}
		reply(out, id, map[string]any{"stopReason": stop})
		return
	}

	// Streamed in pieces, deliberately: chunk boundaries mid-word are
	// where ordering bugs and lost whitespace hide.
	for _, part := range []string{"## Heading\n\nHello ", "from the ", "fake agent.\n\n- one\n- two\n"} {
		if cancelled.Load() {
			reply(out, id, map[string]any{"stopReason": "cancelled"})
			return
		}
		notify(out, chunk(part))
	}
	// A table and an image, so the renderer's two richest paths are
	// covered by something other than looking at them.
	notify(out, chunk("\n| Adapter | Kind |\n| --- | ---: |\n| codex | npm |\n| claude | npm |\n"))
	notify(out, update(map[string]any{
		"sessionUpdate": "agent_message_chunk",
		"content": []any{map[string]any{
			"type": "image", "mimeType": "image/png", "data": onePixelPNG,
		}},
	}))
	notify(out, update(map[string]any{
		"sessionUpdate": "tool_call", "toolCallId": "t-1", "kind": "read",
		"title": "README.md", "status": "completed",
		"content": []any{map[string]any{"type": "text", "text": "ok"}},
	}))
	notify(out, update(map[string]any{"sessionUpdate": "session_info_update", "title": "Fake conversation"}))
	notify(out, update(map[string]any{
		"sessionUpdate": "available_commands_update",
		"availableCommands": []any{
			map[string]any{"name": "review", "description": "Review the diff"},
			map[string]any{"name": "reset", "description": "Start over"},
			map[string]any{"name": "compact", "description": "Compact the context"},
		},
	}))
	reply(out, id, map[string]any{"stopReason": "end_turn"})
}

// pending correlates our outbound requests with their answers.
var (
	pendingMu sync.Mutex
	pending   = map[string]chan any{}
)

func await(id string) any {
	pendingMu.Lock()
	ch := pending[id]
	pendingMu.Unlock()
	if ch == nil {
		return nil
	}
	defer func() { pendingMu.Lock(); delete(pending, id); pendingMu.Unlock() }()
	select {
	case v := <-ch:
		return v
	case <-time.After(60 * time.Second):
		return nil
	}
}

func deliver(id string, result any) {
	pendingMu.Lock()
	ch := pending[id]
	pendingMu.Unlock()
	if ch != nil {
		select {
		case ch <- result:
		default:
		}
	}
}

// outcomeOf renders what the client chose, so it lands in the transcript
// where a test can see it.
func outcomeOf(res any) string {
	m, _ := res.(map[string]any)
	o, _ := m["outcome"].(map[string]any)
	kind, _ := o["outcome"].(string)
	if kind == "selected" {
		if id, ok := o["optionId"].(string); ok {
			return id
		}
	}
	if kind == "" {
		return "none"
	}
	return kind
}

// configState keeps the set_config reply the same shape the real adapter
// returns: the full option list, with the new value applied.
func configState(configID, value string) map[string]any {
	return map[string]any{
		"configOptions": []any{
			map[string]any{
				"id": configID, "name": "Model", "category": "model", "type": "select", "currentValue": value,
				"options": []any{
					map[string]any{"value": "fast", "name": "Fast"},
					map[string]any{"value": "smart", "name": "Smart"},
				},
			},
		},
	}
}

// promptText is lowercased because every keyword check below is a
// case-insensitive contains/prefix. Anything that takes an ARGUMENT out of
// the prompt — a path — must use promptTextRaw instead: lowercasing a path
// silently asks for a different file, which the fs sandbox then refuses,
// and the refusal looks like a bug in the sandbox rather than in here.
// blockSummary describes each prompt content block: its type, and enough
// of its payload to identify it without reproducing it. Payload LENGTHS
// rather than payloads, so a 200 KB screenshot does not land in a log.
func blockSummary(m map[string]any) string {
	params, _ := m["params"].(map[string]any)
	blocks, _ := params["prompt"].([]any)
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		bm, ok := b.(map[string]any)
		if !ok {
			continue
		}
		t, _ := bm["type"].(string)
		switch t {
		case "image":
			data, _ := bm["data"].(string)
			mime, _ := bm["mimeType"].(string)
			parts = append(parts, fmt.Sprintf("image:%s:%d", mime, len(data)))
		case "resource_link":
			uri, _ := bm["uri"].(string)
			name, _ := bm["name"].(string)
			parts = append(parts, fmt.Sprintf("resource_link:%s:%s", uri, name))
		default:
			txt, _ := bm["text"].(string)
			parts = append(parts, fmt.Sprintf("%s:%d", t, len(txt)))
		}
	}
	return strings.Join(parts, " ")
}

func promptText(m map[string]any) string {
	return strings.ToLower(promptTextRaw(m))
}

func promptTextRaw(m map[string]any) string {
	params, _ := m["params"].(map[string]any)
	blocks, _ := params["prompt"].([]any)
	var sb strings.Builder
	for _, b := range blocks {
		if bm, ok := b.(map[string]any); ok {
			if s, ok := bm["text"].(string); ok {
				sb.WriteString(s)
			}
		}
	}
	return sb.String()
}

func chunk(text string) map[string]any {
	return update(map[string]any{
		"sessionUpdate": "agent_message_chunk",
		"content":       map[string]any{"type": "text", "text": text},
	})
}

func update(u map[string]any) map[string]any {
	return map[string]any{"sessionId": sessionID, "update": u}
}

// One writer, one line per frame: the transport's whole framing rule.
var wmu = make(chan struct{}, 1)

func write(out *bufio.Writer, v any) {
	wmu <- struct{}{}
	defer func() { <-wmu }()
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	fmt.Fprintf(out, "%s\n", b)
	_ = out.Flush()
}

func reply(out *bufio.Writer, id any, result any) {
	write(out, map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func replyErr(out *bufio.Writer, id any, code int, msg string) {
	write(out, map[string]any{"jsonrpc": "2.0", "id": id,
		"error": map[string]any{"code": code, "message": msg}})
}

// selfTurn is a turn the agent starts itself: running, a few seconds of
// narration, idle. A prompt that arrives meanwhile is swallowed, never
// answered, as claude-agent-acp 0.81.2 does.
func selfTurn(out *bufio.Writer) {
	state := func(s string) {
		write(out, map[string]any{"jsonrpc": "2.0", "method": "_claude/sdkMessage", "params": map[string]any{"sessionId": sessionID, "message": map[string]any{"type": "system", "subtype": "session_state_changed", "state": s}}})
	}
	time.Sleep(time.Second)
	selfRunning.Store(true)
	state("running")
	for i := range 15 {
		notify(out, chunk(fmt.Sprintf("Woken by my own background task (%d). ", i)))
		time.Sleep(time.Second)
	}
	selfRunning.Store(false)
	state("idle")
}

func notify(out *bufio.Writer, params any) {
	write(out, map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": params})
}

// request registers the reply slot BEFORE the bytes leave, so a response
// that comes back faster than this goroutine gets rescheduled still finds
// a waiter. Send-then-register (await after request) lost that race on a
// loaded runner: deliver() saw no channel, dropped the reply, and the turn
// hung its full 60s — the "stuck at working…" CI flake.
func request(out *bufio.Writer, id int64, method string, params any) {
	ch := make(chan any, 1)
	pendingMu.Lock()
	pending[fmt.Sprint(id)] = ch
	pendingMu.Unlock()
	write(out, map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
}

// Only the requested program is observable by the test, never the full config.
func acceptDaybreak(out *bufio.Writer, id any) bool {
	var cfg struct {
		Daybreak bool   `json:"daybreak"`
		Model    string `json:"model"`
	}
	_ = json.Unmarshal([]byte(os.Getenv("CODEX_CONFIG")), &cfg)
	if cfg.Daybreak && (cfg.Model != "fast" || os.Getenv("WASH_FAKE_DAYBREAK") == "reject") {
		replyErr(out, id, -32602, "Daybreak request rejected")
		return false
	}
	_ = os.WriteFile(os.Getenv("WASH_FAKE_DAYBREAK_FILE"), []byte(fmt.Sprint(cfg.Daybreak)), 0600)
	return true
}

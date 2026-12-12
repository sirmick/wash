#!/usr/bin/env bash
# Capture a real adapter's ACP wire (internal/acp/capture_real_test.go),
# launched the way agentd launches it. Spends a few cents per run.
#
#   tools/acp-capture/capture.sh <preset> [scenario,scenario…]
#
# Presets:
#   codex-openrouter     Codex on the OpenRouter key, DeepSeek V4.1 Flash, via a
#                        throwaway CODEX_HOME (your ~/.codex is not touched)
#   codex-chatgpt        Codex on your own login (run `codex login` first)
#   opencode-openrouter  OpenCode on the OpenRouter key, DeepSeek V4.1 Flash
#   gemini               Gemini CLI on GEMINI_API_KEY (or the "gemini" key in
#                        keys.json, or its own login)
#   claude-openrouter    Claude Code on the OpenRouter key (claude@openrouter)
#
# WASH_ACP_MODEL overrides the OpenRouter model of codex-openrouter and
# opencode-openrouter (e.g. openai/gpt-6.3-astra); the capture label then
# names it (codex-openrouter-gpt-6.3-astra).
#
# Keys come from ~/.config/wash/keys.json, as wash's connections inject them,
# and never reach the captures (the test redacts them).
set -euo pipefail
preset=${1:?usage: capture.sh <preset> [scenarios]}
export WASH_ACP_CAPTURE_SCENARIOS=${2:-}
cd "$(dirname "$0")/../.."
keys=${XDG_CONFIG_HOME:-$HOME/.config}/wash/keys.json
key() { python3 -c 'import json,sys;print(json.load(open(sys.argv[1])).get(sys.argv[2],""))' "$keys" "$1" 2>/dev/null || true; }
need_key() { [ -n "$1" ] || { echo "capture.sh: no $2 key in $keys" >&2; exit 1; }; }
bin_or_npx() { if command -v "$1" >/dev/null; then echo "$1 ${*:3}"; else echo "npx --yes $2 ${*:3}"; fi; }
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
model=${WASH_ACP_MODEL:-deepseek/deepseek-v4.1-flash}

case $preset in
codex-openrouter | codex-chatgpt)
	export WASH_ACP_ADAPTER=$(bin_or_npx codex-acp @agentclientprotocol/codex-acp)
	# As agentd's builtinEnv: the installed Codex, not npx's bundled copy.
	if command -v codex >/dev/null; then export CODEX_PATH=$(command -v codex); fi
	if [ "$preset" = codex-openrouter ]; then
		OPENROUTER_API_KEY=$(key openrouter) && need_key "$OPENROUTER_API_KEY" openrouter
		export OPENROUTER_API_KEY CODEX_HOME=$scratch/codex
		mkdir -p "$CODEX_HOME"
		cat >"$CODEX_HOME/config.toml" <<-EOF
			model = "$model"
			model_provider = "openrouter"
			[model_providers.openrouter]
			name = "OpenRouter"
			base_url = "https://openrouter.ai/api/v1"
			env_key = "OPENROUTER_API_KEY"
			wire_api = "responses"
		EOF
	fi
	;;
opencode-openrouter)
	OPENROUTER_API_KEY=$(key openrouter) && need_key "$OPENROUTER_API_KEY" openrouter
	export OPENROUTER_API_KEY
	export WASH_ACP_ADAPTER=$(bin_or_npx opencode opencode-ai acp)
	# As agentd's opencodePermissions: ask before edits and commands.
	export OPENCODE_CONFIG_CONTENT='{"permission":{"edit":"ask","bash":"ask"}}'
	# Its sessions in the scratch folder, not your own OpenCode history.
	export XDG_DATA_HOME=$scratch/data XDG_STATE_HOME=$scratch/state
	export WASH_ACP_SET="model=openrouter/$model"
	;;
gemini)
	export GEMINI_API_KEY=${GEMINI_API_KEY:-$(key gemini)}
	[ -n "$GEMINI_API_KEY" ] || unset GEMINI_API_KEY
	export WASH_ACP_ADAPTER=$(bin_or_npx gemini @google/gemini-cli --acp)
	;;
claude-openrouter)
	ANTHROPIC_AUTH_TOKEN=$(key openrouter) && need_key "$ANTHROPIC_AUTH_TOKEN" openrouter
	export ANTHROPIC_AUTH_TOKEN ANTHROPIC_BASE_URL=https://openrouter.ai/api ANTHROPIC_API_KEY=
	export WASH_ACP_ADAPTER=$(bin_or_npx claude-agent-acp @agentclientprotocol/claude-agent-acp)
	;;
*)
	echo "capture.sh: unknown preset $preset" >&2
	exit 2
	;;
esac

label=$preset
if [ -n "${WASH_ACP_MODEL:-}" ]; then label=$preset-${WASH_ACP_MODEL##*/}; fi
export WASH_ACP_CAPTURE_LABEL=${WASH_ACP_CAPTURE_LABEL:-$label}
GOMAXPROCS=${GOMAXPROCS:-4} go test ./internal/acp/ -run '^TestCaptureAgainstRealAdapter$' -v -count=1 -timeout 30m

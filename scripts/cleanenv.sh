# Sourced by gate.sh and gotest.sh (bash). Unsets what an agent session or
# the person's own a2p2 puts in the environment, so the tests give the same
# answer for everybody. The test knobs (A2P2_REQUIRE_*, A2P2_MODEL_*) stay.
for _v in $(compgen -e); do
  case $_v in
    CLAUDE* | CODEX* | AI_AGENT | GEMINI_CLI | OPENCODE* | CURSOR_AGENT | ANTIGRAVITY_* | \
      HERMES_* | PI_CODING_AGENT_DIR | A2P2_HOME | A2P2_NAME) unset "$_v" ;;
  esac
done
unset _v

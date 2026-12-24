"""Runs the Hermes plugin with a stand-in for Hermes. Usage: drive.py FILE
See drive.mjs for the steps."""
import importlib.util, json, sys, time

spec = importlib.util.spec_from_file_location("a2p2_plugin", sys.argv[1])
plugin = importlib.util.module_from_spec(spec)
sys.dont_write_bytecode = True
spec.loader.exec_module(plugin)
on, said, refuse = {}, [], False


class Hermes:
    def register_hook(self, name, call): on[name] = call
    def inject_message(self, text):
        if not refuse:
            said.append({"text": text, "turn": True, "to": "s1"})
        return not refuse


def step(name, call):
    said.clear()
    call()
    time.sleep(.7)
    print(json.dumps({"step": name, "said": said}), flush=True)


def turn(**how):
    began()
    on["on_session_end"](session_id="s1", platform=how.pop("platform", "cli"), completed=True, **how)


def began(): on["pre_llm_call"](session_id="s1", messages=[])


def busy():
    turn()
    began()


plugin.register(Hermes())
step("one-shot", lambda: turn(platform="cron"))
step("start", turn)
step("turn ended", turn)
step("stopped", lambda: turn(interrupted=True))
step("busy", busy)
step("typed", turn)
refuse = True
step("refused", turn)
refuse = False
step("closed", began)

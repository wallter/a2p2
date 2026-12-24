"""Runs the Hermes plugin with a stand-in for Hermes. Usage: drive.py FILE"""
import importlib.util, json, sys, time

spec = importlib.util.spec_from_file_location("a2p2_plugin", sys.argv[1])
plugin = importlib.util.module_from_spec(spec)
sys.dont_write_bytecode = True
spec.loader.exec_module(plugin)
on, said = {}, []


class Hermes:
    def register_hook(self, name, call): on[name] = call
    def inject_message(self, text): said.append({"text": text, "turn": True})


def step(name, call):
    said.clear()
    call()
    time.sleep(.7)
    print(json.dumps({"step": name, "said": said}), flush=True)


end = lambda **how: on["on_session_end"](session_id="s1", platform=how.pop("platform", "cli"), completed=True, **how)
plugin.register(Hermes())
step("one-shot", lambda: end(platform="cron"))
step("start", end)
step("turn ended", end)
step("stopped", lambda: end(interrupted=True))
def busy():
    end()
    on["pre_llm_call"]()
step("busy", busy)
step("typed", end)

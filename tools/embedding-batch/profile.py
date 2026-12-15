"""Generate a temporary instrumented app from the unchanged service."""
from pathlib import Path
import sys
src = Path('../../embedding-service/app.py').read_text()
def inject(old,new):
    global src
    assert src.count(old)==1,old
    src=src.replace(old,new)
inject('    app.state.model = model','''    wrap(model, "preprocess", "tokenize")
    for i, name in enumerate(("transformer", "pool", "norm")):
        wrap(model[i], "forward", name)
    app.state.model = model''')
inject('    prepared_texts = []','    mark("handler")\n    prepared_texts = []')
inject('    with MODEL_LOCK:', '    mark("wait")\n    with MODEL_LOCK:\n        mark("acquired")')
inject('    elapsed_ms = (','    mark("encoded")\n    elapsed_ms = (')
inject('    return EmbedResponse(', '    result = EmbedResponse(')
src += '''
    mark("response")
    return result

import contextvars, functools, json, re
trace = contextvars.ContextVar("trace", default=None)
def mark(name):
    row = trace.get()
    if row is not None:
        row[name] = time.perf_counter_ns()

def wrap(module, method, name):
    orig = getattr(module, method)
    @functools.wraps(orig)
    def timed(*args, **kwargs):
        mark(name+"0")
        out = orig(*args, **kwargs)
        mark(name+"1")
        if name=="tokenize" and trace.get() is not None:
            trace.get()["batch"] = out["input_ids"].shape[0]
            trace.get()["tokens"] = out["input_ids"].shape[-1]
        return out
    setattr(module, method, timed)

base=app
sink=open("/bench/stages.jsonl","a",buffering=1)
async def app(scope,receive,send):
    key=dict(scope.get("headers",[])).get(b"x-embed-bench",b"")
    if scope["type"]!="http" or scope["path"]!="/embed" or not re.fullmatch(rb"[A-Z0-9_-]{1,48}", key):
        return await base(scope,receive,send)
    row={"id":key.decode()}
    token=trace.set(row)
    async def sending(msg):
        if msg["type"]=="http.response.start":
            mark("headers")
        await send(msg)
    try:
        mark("start")
        await base(scope,receive,sending)
    finally:
        mark("end")
        trace.reset(token)
        sink.write(json.dumps(row)+"\\n")
'''
Path(sys.argv[1]).write_text(src)


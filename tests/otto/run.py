#!/usr/bin/env python3
"""Runs the Otto scenarios through `claude -p`, on a Claude subscription: no
API key, no API bill. The model gets what the chat would send it — system and
user prompt (cmd/otto-prompt), and through a small proxy the tier's tools, pinned to
the scenario's endpoint and with its result cap.

  PORT=8061 go run ./cmd/visoto/ &
  tests/otto/run.py --port 8061 --model haiku --tier basic --out /tmp/haiku.json

Costs are computed from the token counts at API list prices, as if the chat had
called the API (cache writes 1.25x, reads as below). Answers are not graded
here: compare them with each scenario's "ref"."""
import argparse, concurrent.futures as cf, http.server, json, os, re, subprocess, tempfile, threading, time, urllib.error, urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
MODEL = {"haiku": "claude-haiku-5-5", "sonnet": "claude-sonnet-5-6"}  # the bare aliases may mean an older one
# USD per million tokens: input, output, and the price of a cache read as a share of input.
PRICE = {"haiku": (0.10, 0.50, 0.10), "sonnet": (2.0, 10.0, 0.05)}
# Mirrors internal/chat/tier.go.
TIER = {"basic": {"steps": 8, "input": 60_000, "cap": 6 << 10, "effort": "low"}, "full": {"steps": 16, "input": 250_000, "cap": 16 << 10, "effort": "medium"}}

ap = argparse.ArgumentParser()
ap.add_argument("--port", default="8061")
ap.add_argument("--model", choices=PRICE, default="haiku")
ap.add_argument("--tier", choices=TIER, default="basic")
ap.add_argument("--only", default="", help="comma-separated ids, e.g. S01,S07")
ap.add_argument("--scenarios", default=HERE + "/scenarios.json")
ap.add_argument("--out", required=True)
ap.add_argument("-j", type=int, default=3)
A = ap.parse_args()
T = TIER[A.tier]
ENV = {k: v for k, v in os.environ.items() if not k.startswith(("CLAUDE", "ANTHROPIC", "AI_AGENT"))}


FINAL = re.search(r'finalTurnPrompt = "(.*?)" \+\s*"(.*?)"', open(ROOT + "/internal/chat/adapter.go").read(), re.S)
FINAL = FINAL[1] + FINAL[2]


def proxy(tools, endpoint, spent):
    """An MCP proxy that shows only `tools`, pins `endpoint` and caps results.
    Once spent() it refuses, as the chat's last turn has no tools."""
    class H(http.server.BaseHTTPRequestHandler):
        def log_message(self, *a): pass

        def do_GET(self):
            self.send_response(405); self.end_headers()

        def do_POST(self):
            req = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            if req.get("method") == "tools/call":
                if spent():
                    return self.reply(200, json.dumps({"jsonrpc": "2.0", "id": req["id"], "result": {"isError": True, "content": [{"type": "text", "text": FINAL}]}}).encode())
                req["params"].setdefault("arguments", {})["endpoint"] = endpoint
            up = urllib.request.Request(f"http://localhost:{A.port}/mcp?format=compact", json.dumps(req).encode(),
                                        {"Content-Type": "application/json", "Accept": "application/json, text/event-stream"})
            try:
                with urllib.request.urlopen(up, timeout=90) as r:
                    status, raw = r.status, r.read()
            except urllib.error.HTTPError as e:  # e.g. a method the server does not know
                status, raw = e.code, e.read()
            if status == 200 and raw and "result" in (msg := json.loads(raw)):
                res = msg["result"]
                res.pop("instructions", None)  # the chat has its own prompt
                if "tools" in res:
                    res["tools"] = [t for t in res["tools"] if t["name"] in tools]
                    for t in res["tools"]:
                        t["inputSchema"].get("properties", {}).pop("endpoint", None)
                for c in res.get("content", []):
                    b = c["text"].encode()
                    if len(b) > T["cap"]:
                        c["text"] = b[:T["cap"]].decode(errors="ignore") + f"\n[truncated: the tool returned {len(b)} bytes, only the first {T['cap']} are shown — narrow the query]"
                raw = json.dumps(msg).encode()
            self.reply(status, raw)

        def reply(self, status, raw):
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)
    s = http.server.ThreadingHTTPServer(("127.0.0.1", 0), H)
    threading.Thread(target=s.serve_forever, daemon=True).start()
    return s


def tokens(u):
    return sum(u.get(k, 0) for k in ("input_tokens", "cache_creation_input_tokens", "cache_read_input_tokens"))


def run(s):
    p = json.loads(subprocess.run([PROMPT, "-endpoint", s["ep"], "-page", s["page"], "-iri", s.get("iri", ""), "-title", s.get("label", ""), s["q"]],
                                  capture_output=True, text=True, cwd=ROOT, check=True, env=ENV).stdout.splitlines()[-1])
    turns = {}
    # The turn asking for a tool is counted already; the next one would be the last.
    spent = lambda: len(turns) >= T["steps"] or sum(tokens(u) for u in list(turns.values())[:-1]) >= T["input"]
    srv = proxy(p[A.tier], s["ep"], spent)
    mcp = {"mcpServers": {"v": {"type": "http", "url": f"http://127.0.0.1:{srv.server_port}/mcp"}}}
    cmd = ["claude", "-p", "--model", MODEL[A.model], "--effort", T["effort"], "--system-prompt", p["system"], "--tools", "", "--strict-mcp-config",
           "--setting-sources", "", "--disable-slash-commands", "--no-session-persistence", "--output-format", "stream-json", "--verbose",
           "--max-turns", str(T["steps"] + 2), "--mcp-config", json.dumps(mcp), "--allowedTools", "mcp__v"]
    t0 = time.time()
    r = subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True, env=ENV, cwd=tempfile.gettempdir())
    timer = threading.Timer(600, r.kill); timer.start()
    r.stdin.write(p["user"]); r.stdin.close()
    tools, models, answer, err, out = {}, set(), "", "", 0
    for line in r.stdout:
        try: e = json.loads(line)
        except ValueError: continue
        if e.get("type") == "assistant":
            m = e["message"]; turns[m["id"]] = m["usage"]; models.add(m["model"])
            tools |= {b["id"]: {"tool": b["name"].removeprefix("mcp__v__"), "args": b["input"]} for b in m["content"] if b["type"] == "tool_use"}
        elif e.get("type") == "user":
            res = [b for b in e["message"]["content"] if isinstance(b, dict) and b.get("type") == "tool_result"]
            for b in res:
                tools[b["tool_use_id"]]["result"] = b["content"] if isinstance(b["content"], str) else "".join(c.get("text", "") for c in b["content"])
        elif e.get("type") == "result":
            answer, out = e.get("result") or "", e["usage"]["output_tokens"]
            if e["subtype"] != "success": err = e["subtype"]
    if r.wait(): err = err or f"claude exited with {r.returncode}"
    timer.cancel(); srv.shutdown()
    fresh = sum(u.get("input_tokens", 0) for u in turns.values())
    wrote = sum(u.get("cache_creation_input_tokens", 0) for u in turns.values())
    read = sum(u.get("cache_read_input_tokens", 0) for u in turns.values())
    pin, pout, share = PRICE[A.model]
    return {"id": s["id"], "question": s["q"], "ref": s.get("ref", ""), "answer": answer, "error": err, "models": sorted(models), "tier": A.tier,
            "steps": len(turns), "tools": list(tools.values()), "input": fresh + wrote + read, "cached": read, "output": out, "seconds": round(time.time() - t0),
            "usd": round(((fresh + wrote * 1.25 + read * share) * pin + out * pout) / 1e6, 6),
            "usd_uncached": round(((fresh + wrote + read) * pin + out * pout) / 1e6, 6)}


PROMPT = os.path.join(tempfile.mkdtemp(), "prompt")
subprocess.run(["go", "build", "-o", PROMPT, "./cmd/otto-prompt"], cwd=ROOT, check=True)
todo = [s for s in json.load(open(A.scenarios)) if not A.only or s["id"].split("-")[0] in A.only.split(",")]
with cf.ThreadPoolExecutor(A.j) as ex:
    results = list(ex.map(run, todo))
if A.only and os.path.exists(A.out):  # a partial run updates an earlier file
    done = {r["id"] for r in results}
    results = sorted([r for r in json.load(open(A.out)) if r["id"] not in done] + results, key=lambda r: r["id"])
json.dump(results, open(A.out, "w"), ensure_ascii=False, indent=1)
for r in results:
    print(f"{r['id']:18} steps {r['steps']:2}  in {r['input']:6} (cached {r['cached']:6})  out {r['output']:5}  ${r['usd']:.4f}  {r['seconds']:3}s  {r['error']} {[t['tool'] for t in r['tools']]}\n    {r['answer'][:500]!r}")
print(f"total: in {sum(r['input'] for r in results)}, out {sum(r['output'] for r in results)}, ${sum(r['usd'] for r in results):.4f} (uncached ${sum(r['usd_uncached'] for r in results):.4f})")

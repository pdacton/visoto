#!/usr/bin/env python3
"""Check the chat models in visoto.config against their providers. Report only.

For every [[ai.models]] entry it reports:
  NEWER     the provider lists a higher version of the same model family
  GONE      the provider no longer lists the model, or answers 404 for it
  REDIRECT  another model answers for it (a retired id may stay listed)

Each check costs one free list call per provider plus one tiny request per
model. Keys come from the environment or .env: the ${VAR} in the provider's
`key`, else <PROVIDER>_API_KEY (e.g. ANTHROPIC_API_KEY). A provider without a
key is reported as SKIPPED.

A model with a new name (not a new version) is not detected; use --list and
read the provider's release notes.

Usage:
  ./scripts/check-models.py [--list] [visoto.config]

Exit code: 0 nothing found, 1 findings, 2 some models could not be checked.
"""
import json
import os
import re
import sys
import tomllib
import urllib.error
import urllib.request

DEFAULT_BASE = {
    "anthropic": "https://api.anthropic.com/v1",
    "gemini": "https://generativelanguage.googleapis.com/v1beta",
    "openai-responses": "https://api.openai.com/v1",
}


def load_dotenv(path):
    """KEY=VALUE lines; the real environment wins, as in internal/config."""
    if not os.path.exists(path):
        return
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.strip().removeprefix("export ")
            if line.startswith("#") or "=" not in line:
                continue
            key, val = (s.strip() for s in line.split("=", 1))
            if len(val) >= 2 and val[0] == val[-1] and val[0] in "\"'":
                val = val[1:-1]
            os.environ.setdefault(key, val)


def expand(value):
    """Resolve ${VAR}; "" when a variable is unset."""
    names = re.findall(r"\$\{(\w+)\}", value)
    if any(not os.environ.get(n) for n in names):
        return ""
    return re.sub(r"\$\{(\w+)\}", lambda m: os.environ[m[1]], value)


def parse(model):
    """Split an id into (family, version): claude-sonnet-5-6 and
    gemini-3.5-flash-lite give (claude-sonnet, (5, 6)) and
    (gemini-flash-lite, (3, 5)). Previews and dated snapshots count as the
    model they belong to."""
    family, version = [], []
    for token in model.lower().split("-"):
        if token in ("preview", "latest") or re.fullmatch(r"20\d\d|\d{6,}", token):
            break
        if re.fullmatch(r"v?\d+(\.\d+)*", token):
            version += [int(n) for n in token.lstrip("v").split(".")]
        else:
            family.append(token)
    return "-".join(family), tuple(version)


def is_redirect(asked, served):
    """A dated snapshot of the same model is not a redirect."""
    served = served.removeprefix("models/")
    return bool(served) and served != asked and not re.match(re.escape(asked) + r"-\d{4}", served)


class Provider:
    def __init__(self, name, conf):
        self.name = name
        self.adapter = conf["adapter"]
        self.key = expand(conf.get("key", "")) or os.environ.get(name.upper().replace("-", "_") + "_API_KEY", "")
        base = conf.get("base_url", "")
        self.base = (expand(base) if base else DEFAULT_BASE.get(self.adapter, "")).rstrip("/")

    def call(self, path, body=None):
        headers = {"Content-Type": "application/json"}
        if self.adapter == "anthropic":
            headers |= {"X-Api-Key": self.key, "Anthropic-Version": "2023-06-01"}
        elif self.adapter == "gemini":
            headers["X-Goog-Api-Key"] = self.key
        else:
            headers["Authorization"] = "Bearer " + self.key
        data = json.dumps(body).encode() if body else None
        req = urllib.request.Request(self.base + path, data=data, headers=headers)
        with urllib.request.urlopen(req, timeout=30) as resp:
            return json.load(resp)

    def list(self):
        if self.adapter == "gemini":
            return [m["name"].removeprefix("models/") for m in self.call("/models?pageSize=1000")["models"]]
        path = "/models?limit=1000" if self.adapter == "anthropic" else "/models"
        return [m["id"] for m in self.call(path)["data"]]

    def served(self, model):
        """The model name the provider reports for a tiny request."""
        ask = [{"role": "user", "content": "Reply OK"}]
        if self.adapter == "gemini":
            body = {"contents": [{"role": "user", "parts": [{"text": "Reply OK"}]}],
                    "generationConfig": {"maxOutputTokens": 16}}
            return self.call(f"/models/{model}:generateContent", body).get("modelVersion", "")
        if self.adapter == "openai-responses":
            return self.call("/responses", {"model": model, "input": "Reply OK", "max_output_tokens": 16}).get("model", "")
        path = "/messages" if self.adapter == "anthropic" else "/chat/completions"
        return self.call(path, {"model": model, "max_tokens": 16, "messages": ask}).get("model", "")


def reason(err):
    """A short cause without the URL, which may hold an account id."""
    if isinstance(err, urllib.error.HTTPError):
        return f"HTTP {err.code}"
    return type(err).__name__


def check(provider, model, listed):
    """Yield (status, detail) for one configured model."""
    family, version = parse(model)
    newer = [m for m in listed if parse(m)[0] == family and parse(m)[1] > version]
    if newer:
        best = max(parse(m)[1] for m in newer)
        yield "NEWER", min((m for m in newer if parse(m)[1] == best), key=len)
    if model not in listed:
        yield "GONE", "not in the provider's model list"
    try:
        served = provider.served(model)
        if is_redirect(model, served):
            yield "REDIRECT", f"answered by {served}"
    except urllib.error.HTTPError as err:
        yield ("GONE", "HTTP 404") if err.code == 404 else ("UNCHECKED", f"test request: {reason(err)}")
    except (OSError, ValueError) as err:
        yield "UNCHECKED", f"test request: {reason(err)}"


def main():
    args = sys.argv[1:]
    if "-h" in args or "--help" in args:
        print(__doc__.strip())
        return 0
    show_list = "--list" in args
    paths = [a for a in args if a != "--list"]
    load_dotenv(".env")
    with open(paths[0] if paths else "visoto.config", "rb") as f:
        ai = tomllib.load(f).get("ai", {})
    if not ai.get("models"):
        print("no [[ai.models]] in the config")
        return 2

    seen = set()
    for name, conf in ai["providers"].items():
        models = [m["api_model"] for m in ai["models"] if m["provider"] == name]
        if not models:
            continue
        provider = Provider(name, conf)
        print(f"\n{name}")
        if not provider.key or not provider.base:
            seen.add("SKIPPED")
            print(f"  SKIPPED    no key or base_url: {', '.join(models)}")
            continue
        try:
            listed = provider.list()
        except (OSError, ValueError, KeyError) as err:
            seen.add("UNCHECKED")
            print(f"  UNCHECKED  model list: {reason(err)}: {', '.join(models)}")
            continue
        for model in models:
            found = list(check(provider, model, listed)) or [("OK", "")]
            for status, detail in found:
                seen.add(status)
                print(f"  {status:<10} {model}{'  → ' + detail if detail else ''}")
        if show_list:
            print("  listed: " + ", ".join(sorted(listed)))
    if seen & {"NEWER", "GONE", "REDIRECT"}:
        return 1
    return 2 if seen & {"SKIPPED", "UNCHECKED"} else 0


if __name__ == "__main__":
    sys.exit(main())

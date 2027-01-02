# Otto evaluation

`scenarios.json` holds questions a visitor might ask, each with a reference
answer checked by a separate SPARQL query. `run.py` puts them to a model through
`claude -p`, so a Claude subscription pays and no API key is involved. The
model gets the prompt, tools and limits of the real chat.

```sh
PORT=8061 go run ./cmd/visoto/ &
tests/otto/run.py --port 8061 --model haiku  --tier basic --out /tmp/haiku.json
tests/otto/run.py --port 8061 --model sonnet --tier full  --out /tmp/sonnet.json
```

`--only S01,S07` reruns single questions and `--scenarios FILE` takes another set.
The output lists steps, tokens and the cost at API list prices; the file also
holds every tool call with its result.

Answers are not graded automatically: compare them with `ref`. The data
changes (counts, "today", the latest year), so check a reference again before
calling an answer wrong. The runner copies the tier limits from
`internal/chat/tier.go`; change both together.

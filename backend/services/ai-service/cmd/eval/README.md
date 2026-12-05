# AI retrieval evaluation

This opt-in command evaluates the configured real embedding provider against the embedded
`cloudbox-zh-v1` dataset (30 documents and 30 Chinese queries). It reports Recall@5 and
MRR@5, exits with status 2 when the quality threshold is not met, and never prints the API
key.

Run from `backend/` after exporting the AI variables from a local, ignored environment file:

```bash
GOMAXPROCS=1 go run -p=1 ./services/ai-service/cmd/eval
```

Defaults:

- dimensions: 1024
- provider batch size: 20
- minimum Recall@5: 0.90
- minimum MRR@5: 0.75
- timeout: 3 minutes

Use flags such as `-min-recall`, `-min-mrr`, `-k`, or `-timeout` to change an acceptance run.

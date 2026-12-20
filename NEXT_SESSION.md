# NEXT_SESSION

**Phase:** 3 — Strategy and Scanner (backend done: indicators, strategy, scanner, signals, API). Phases 1–2 complete; branch `claude/project-thread-u7m99b` pushed, no PR (Jason: push the working branch freely; ask before PRs/merges to main, real-money trading, or deleting data).
**Next exact task:** 3.6 — dashboard Scanner card (GET /api/v1/scanner + /signals) and OpenAPI entries for strategies/signals/scanner; then mark Phase 3 done, push.
**Then:** Phase 4 — Ollama AI provider interface, structured JSON validation, ai_analyses + model_configurations tables, AI review of ENTER_LONG signals (advisory only).
**Waiting on Jason:** run `make market-check` on his Mac (keys only there). Never ask for keys in chat.
**Standing goals:** monochrome shadcn/ui UI (D-019). Long-term real-money autonomy (D-018) is NOT to be built; keep market client read-only, design a `Broker` interface in Phase 5.
**Watch out for:**
- Alpaca bars default to feed=sip; we always send feed=iex. IEX gaps are warnings.
- sqlc: `make sqlc` (needs `go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1`). Generated code is committed.
- shadcn: `cd frontend && pnpm dlx shadcn@latest add <component>`; after adding, keep colours grayscale (replace any `text-white` on destructive with `text-destructive-foreground`).
- Run the server from the repo root (`make run-backend`). Docker uses the `microtrader-data` volume.

Resume: read CLAUDE.md and this file, run `git status` / `git log`, then do the next exact task.

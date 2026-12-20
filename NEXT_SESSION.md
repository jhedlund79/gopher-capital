# NEXT_SESSION

**Phase:** 4 — Local AI (starting). Phases 1–3 complete. Phases 1–2 complete; branch `claude/project-thread-u7m99b` pushed, no PR (Jason: push the working branch freely; ask before PRs/merges to main, real-money trading, or deleting data).
**Next exact task:** 4.1 — `backend/internal/ai`: Provider interface + Ollama client (POST /api/chat, stream=false, `format` = JSON schema) + strict Recommendation validation (fail safe). Fake-Ollama tests.
**Then:** 4.2 migration 000004 (ai_analyses, model_configurations) → 4.3 prompt builder (versioned) from Evaluation/indicators, never credentials → 4.4 AI reviewer: for each new ENTER_LONG signal, store analysis, mark signal ai_reviewed (advisory only) → 4.5 API /ai/analyses, /ai/models, /ai/status + dashboard AI card → push.
**Waiting on Jason:** run `make market-check` on his Mac (keys only there). Never ask for keys in chat.
**Standing goals:** monochrome shadcn/ui UI (D-019). Long-term real-money autonomy (D-018) is NOT to be built; keep market client read-only, design a `Broker` interface in Phase 5.
**Watch out for:**
- Alpaca bars default to feed=sip; we always send feed=iex. IEX gaps are warnings.
- sqlc: `make sqlc` (needs `go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1`). Generated code is committed.
- shadcn: `cd frontend && pnpm dlx shadcn@latest add <component>`; after adding, keep colours grayscale (replace any `text-white` on destructive with `text-destructive-foreground`).
- Run the server from the repo root (`make run-backend`). Docker uses the `microtrader-data` volume.

Resume: read CLAUDE.md and this file, run `git status` / `git log`, then do the next exact task.

# NEXT_SESSION

**Phase:** 1 — Foundation
**State:** backend done and tested (config, logging, SQLite + migrations, /api/v1/health, token guard).
**Next exact task:** 1.5 — scaffold `frontend/` (Vite + React + TS + Tailwind, pnpm) showing health via dev proxy, plus one Vitest test.
**Then:** 1.6 Compose/Makefile/README → 1.7 verify.
**Open questions for Jason:** confirm defaults D-001…D-005 in DECISIONS.md.
**Watch out for:** run the server from the repo root (`backend/bin/server`) so `.env` and `./data/` resolve there. Local Go may be older; `GOTOOLCHAIN=auto` fetches 1.27.

Resume: read CLAUDE.md and this file, run `git status` / `git log`, then do the next exact task.

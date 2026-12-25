# Unattended operation runbook

How Gopher Capital tells you something is wrong while you are away, and what to do.

## One-time setup

1. `make mac-setup` shows what is not ready; `make mac-setup APPLY=1` turns off system sleep and Power Nap and turns on restart-after-power-failure (asks for your password).
2. `make install-agents` starts the server at login under `caffeinate` (keeps the Mac awake while it runs) and restarts it if it exits.
3. Heartbeat (dead-man's switch): create a free check at healthchecks.io (period 1 minute, grace 5 minutes, alerts to your phone), then put its ping URL in `.env` as `HEARTBEAT_URL` and `<ping URL>/fail` as `HEARTBEAT_FAIL_URL`. Restart the server. The dashboard Settings page shows the last ping.
4. Phone alerts: install the ntfy app, subscribe to a hard-to-guess topic, set `ALERTS_NTFY_TOPIC` or enter it in Settings → Alerts. Trades, halts, the daily summary (after 5 PM New York time) and the monthly report then reach the phone. ntfy.sh deletes the summary's picture after 3 hours; to keep it, set `IMESSAGE_TO` to your own iMessage number or email, restart, press "Send test alert" while at the Mac and allow the app to control Messages. macOS may ask again after an upgrade. Sent cards stay in `~/Pictures/Gopher Capital`.
5. Phone kill switch: subscribe to a second hard-to-guess topic, set `REMOTE_KILL_TOPIC` and `REMOTE_KILL_SECRET` (12+ characters, no spaces). Test it once in simulation: publish `kill <secret>` to the topic, see the kill switch engage on the dashboard, then release it on the dashboard.
6. Optional but recommended: a small UPS for the Mac and the router.

## What each alert means

| Alert | Meaning | What to do |
|---|---|---|
| Heartbeat check is DOWN (from healthchecks.io) | The app has not pinged for 5+ minutes: crash, Mac asleep, power or internet loss | If you have open positions and the market is open, close them in the Alpaca app (below). Then check the Mac. |
| Heartbeat reports FAIL | App alive but unhealthy (kill switch, loss halt, reconciliation halt, stale data, low disk, clock off) | Open the dashboard; the Settings > System > Unattended operation card lists the problems. |
| Kill switch engaged | Entries blocked (you, the CLI, the phone or an account limit) | Read the reason. Release it on the dashboard only once you understand it. Releasing re-arms the weekly and drawdown limits from today's equity. |
| Account limit: weekly loss / drawdown | Equity fell past the limit; positions were closed | Review the trades before releasing. |
| Account limit: orders today exceeds | Possible runaway loop; entries stopped, exits keep working | Check the Activity log; report it before releasing. |
| The Mac was asleep | Nothing ran for that time; stops were not checked | Fix the power settings (`make mac-setup`). |
| Reconciliation mismatch | The local book and the broker disagree | Compare positions in the Alpaca dashboard; clear the halt in Risk & controls → Safeguards once they match. |

## If the Mac is unreachable and positions are open

The app cannot help while it is down. Use Alpaca directly:

1. Open the Alpaca app or app.alpaca.markets (paper or live account, whichever is in use).
2. Positions > Close all positions (or close each one). Orders > Cancel all.
3. When the Mac is back, the app reconciles at startup. If its book does not match, it pauses the session and shows the mismatch; clear it in Risk & controls → Safeguards once it matches.

## Phone commands (REMOTE_KILL_TOPIC)

- `kill <secret>` or `stop <secret>`: block new entries. Positions keep their stops, targets and end-of-day exits.
- `flatten <secret>`: block new entries, cancel working orders and close every position at market.
- There is no remote release or resume, on purpose. Release on the dashboard or with `make kill-switch-release`.
- Commands sent while the app was down are ignored when it comes back (only new messages count).

## Upgrading the code

1. `git pull` (or check out the new branch), then `make upgrade`. It refuses while the market is open and positions are open (`FORCE=1` overrides), runs the backend tests, builds into `bin/server.new`, backs up the database through the server, keeps the old binary as `bin/server.prev`, and restarts the launchd agent.
2. At startup the server copies the database to `BACKUP_DIR/premigrate-v<from>-to-v<to>-<time>.db` before applying any schema migration (the last 5 are kept). It refuses to start on a database written by a newer build, or one left half-migrated, and names the copy to restore.
3. If the new version misbehaves: `make rollback` puts back `bin/server.prev`. If the upgrade changed the schema, the old binary refuses the newer database; restore the pre-migration copy with `make restore-db FILE=data/backups/premigrate-...db` (asks to confirm; keeps the current database aside).
4. If the server crash-loops after an upgrade, launchd retries every 30 seconds and the heartbeat goes silent, so the outside check alerts you.

### Moving from the old name (once)

The app was called MicroTrader AI until 2026-12-22. The first `make upgrade` with the new code also moves the installation:
the database, backups, offsite folder, logs, the names in `.env` and the launchd agents. Nothing is deleted except the two
old agent files, and the previous `.env` is kept in `data/`.

1. If the repo folder is renamed as well: `launchctl bootout gui/$(id -u)/com.microtrader.server`, the same for
   `com.microtrader.ollama`, rename the folder, and continue in the new one.
2. `make upgrade`. If it stops part-way, fix what it names and run it again.
3. Check `make agents-status`, then run `make backup-drill`. macOS may show a "background item added" notice, and may ask
   again whether the server can use iCloud Drive.
4. Live keys already in the Keychain stay under their old entry and keep working.
5. Docker only: the volume is now called `gopher-capital-data`. Copy the old one before starting the containers:
   `docker volume ls` shows both full names, then
   `docker run --rm -v OLD:/from -v NEW:/to alpine sh -c 'cp -a /from/. /to/ && [ ! -f /to/microtrader.db ] || for s in "" -wal -shm; do [ ! -f /to/microtrader.db$s ] || mv /to/microtrader.db$s /to/gopher-capital.db$s; done'`.

## Backups off this Mac

- Every nightly backup (after the close, in `BACKUP_DIR`) is also copied to `BACKUP_OFFSITE_DIR` when set, for example
  `~/Library/Mobile Documents/com~apple~CloudDocs/GopherCapital` (iCloud Drive) or an external drive. The newest
  `BACKUP_OFFSITE_KEEP` (30) copies are kept. The database holds no API keys (those stay in `.env`).
- Each copy gets a restore drill: SQLite integrity check, schema version, and order/fill counts, opened read-only.
  A failed copy or drill sends an alert, and Settings → System → Unattended operation shows the `backups` check.
- `make backup-drill` runs a backup, the offsite copy and the drill now.
- To restore: `make restore-db FILE=<path to the copy>` (it checks integrity, asks to confirm, and keeps the current database aside).

## Logs and health

- Logs are in `~/Library/Logs/GopherCapital`. The launchd agent sets `LOG_ROTATE_DIR` there; once an hour the server gzips any
  `*.log` over `LOG_MAX_MB` (50) to `name.1.gz` (keeping `LOG_KEEP`, 5) and truncates it in place. Re-run `make install-agents`
  once so the agent picks up the setting.
- Settings → System → Unattended operation also shows API errors and latency (last 512 requests) and whether Ollama answers. A 5xx rate
  over 5% or a p95 over 2 s fails the `api` check; with `AI_MODE=gate` an unreachable Ollama blocks new entries, never exits.

## Order updates

With the paper broker on, fills arrive over Alpaca's `trade_updates` stream and are booked within about a second
(`BROKER_TRADE_STREAM=true`, the default). If the stream drops, the app reconnects on its own and still finds fills with its
once-a-minute check; Settings → System → Unattended operation shows "Order updates stream".

## Locking down reads

Reads are open to programs on this Mac by default. To require the token for them too, set `API_READ_AUTH=true` (and,
for real protection, `DASHBOARD_AUTO_TOKEN=false`, then type the token once per browser tab). `/api/v1/health` stays open
for the heartbeat and scripts; `make` scripts send the token from `.env`.

## Real money (D-057)

The live broker is built and locked. Nothing below happens unless you do it. Do it only after the paper soak and the first 30-day run look right.

1. **Open a dedicated live Alpaca account** (cash account, `ACCOUNT_TYPE=cash`) with no other positions or orders: reconciliation halts on anything the app did not place. Subscribe to the SIP data plan and set `ALPACA_DATA_FEED=sip`.
2. **Store the live keys in the Keychain:** `make live-keys` (key id starts with `AK`; the secret is typed at the `security` prompt, never on the command line or in `.env`). When macOS first asks whether the server may read the item, choose *Always Allow*. `ALPACA_API_KEY`/`ALPACA_SECRET_KEY` in `.env` stay your **paper** keys (market data).
3. **Switch to live in dry run:** in `.env` set `TRADING_MODE=live`, `LIVE_TRADING_ENABLED=true`, `PAPER_BROKER_ENABLED=false`, keep `LIVE_DRY_RUN=true`. Restart. The badge shows **LIVE DRY RUN**. The app reads the live account (reconciliation, buying power, settled cash) and logs every order it would send on the Real money page and in the audit log (`live_dry_run_order`). Nothing is sent. Start a new session whose capital equals the strategy's limit ($1,000 to start with).
4. **Go live:** when the dry-run orders look right, set `LIVE_DRY_RUN=false`, restart, check `make live-status` (every blocker gone), then `make arm-live` and type the phrase it shows, e.g. `ARM LIVE TRADING WITH $1000.00 AND $1000.00 FOR MY OWN BUYS`. One readiness item is the profit check (Performance page): the latest run of 30+ days with trades (finished, stopped by hand, or a continuous one still going) must have made money after all costs and beaten holding SPY. A dry run has no trades, so it is skipped; a live run counts, also a losing one. Arming needs every readiness item met and no kill switch, reconciliation halt or loss-limit halt.
5. **Stop:** `make disarm-live` (or the button on the Real money page) blocks new entries at once. The kill switch, a loss limit or a reconciliation halt disarms automatically and alerts. Exits, stops and cancels always keep working, so a position is never trapped.
6. **Real-money limits:** set on the Real money page. One limit for the strategy and one for the stocks you buy yourself, $1,000 each to start with, so up to $2,000 together. Consider starting lower. Raising a limit disarms, and you arm again with the new amounts in the phrase; lowering applies at once. Money at risk (cost basis of live positions + open buys + the new order) never exceeds its limit. `LIVE_MAX_CAPITAL` in `.env` is no longer used. The strategy's other limits are fixed amounts that do not follow it (Settings → risk limits: $500 invested at once, $250 in one stock, $5 risk a trade, $10 loss a day by default).
7. **Buy a stock yourself:** Positions & orders page → *Buy now* (D-072), once live trading is armed; in dry run the order is only logged. It is apart from the strategy: its own limit, and none of the strategy's money, slots, trades or results. The app never sells it on its own: no stop order waits at Alpaca and **no loss limit sells it**, so only you cut a loss. It goes when you press *Sell*, or with an emergency stop or the kill switch closing everything. One order is at most $500 (Settings → safeguards → largest order). What you still share, because it is one Alpaca account: the cash there (keep enough for both limits; sale proceeds settle a day later), the kill switch and arming (a weekly or drop-from-peak loss of the strategy engages the kill switch, and you cannot buy until you release it), and the 20-orders-a-day breaker. The strategy does not trade a stock you hold, and you cannot buy one it holds.
8. **Back to paper:** set `TRADING_MODE=paper`, `LIVE_TRADING_ENABLED=false`, restart. The arming state is cleared at startup.

While live, every autopilot change waits for your approval, and the AI stays advisory only.

## Monthly investing (D-077, D-082)

Buys funds or mixes with a set amount every month and keeps them. There can be several plans, each with its own mix, amount and day. They share one Alpaca account, lock and total limit. It does not depend on `TRADING_MODE`, so the trading run can stay on paper. It needs no paid data feed.

**Test it with virtual money first**

1. In the Alpaca dashboard, click the paper account number, choose *Open New Paper Account*, and generate API keys for the new account. Do not use the trading run's account: that run stops when it finds stocks it did not buy. The app compares the two account numbers and refuses the same one.
2. In `.env` set `AUTOINVEST_PAPER_KEY_ID`, `AUTOINVEST_PAPER_SECRET_KEY` and `AUTOINVEST_MODE=paper`. Restart.
3. On the *Monthly investing* page choose the fund or mix, the monthly amount, the day and the total limit (for all plans and months together, not per month), and save. *Add plan* adds another one next to it. The page then states what is saved; *Buy now* lists every fund and amount before it buys. It buys on that day or the next trading day, from 30 minutes after the open. *Buy now* makes that plan's purchase of this calendar month right away while the market is open, in place of the scheduled one. If the Mac is off from that day until the month ends, that month is skipped, so a day early in the month is safer.

**Real money, only when you want it**

4. Open a separate live Alpaca account for it, switch off dividend reinvestment there, and transfer the money. Run `make autoinvest-keys`.
5. In `.env` set `AUTOINVEST_MODE=live` and keep `AUTOINVEST_DRY_RUN=true`. Restart. Purchases are logged on the page and not sent.
6. Set `AUTOINVEST_DRY_RUN=false`, restart, check the list under *Account and lock*, press *Arm with real money* and type the phrase, e.g. `ARM MONTHLY INVESTING WITH $100.00 A MONTH UP TO $1000.00`.

**Afterwards**

- `make autoinvest-disarm`, the button on the page or the kill switch stops purchases. None of them sells what the plan holds; *Sell* on the page does, one holding of one plan at a time, and pauses that plan. A plan that holds nothing can be removed.
- A new plan, a higher amount or limit, or another mix disarms. Lower amounts keep it armed.
- *Stopped: the account does not hold what the app bought* appears after a stock split, dividend reinvestment, a trade you made at Alpaca, or a new paper account. Check the account at Alpaca, then press *Use the account as it is*.
- After a restored backup, *Use the account as it is* counts this month as bought for every plan if the account has paid more than the app knew, so nothing is bought twice. A reinvested dividend or shares you bought by hand do the same.
- After `make rollback` to a version from before several plans, nothing is bought there. When you upgrade again, the plans are back. If anything was ever bought they are paused: check them and switch them on.
- An order whose answer got lost is looked up at Alpaca by its id and never sent again.
- Dividends stay in the account as cash and are used for later purchases. They are not in the result shown, nor in the SPY comparison.

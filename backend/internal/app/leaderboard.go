package app

import (
	"context"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/ai"
	"github.com/jhedlund79/microtrader-ai/backend/internal/leaderboard"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

const leaderboardMaxVerdicts = 20_000

// Leaderboard scores the primary and shadow models over the last days.
func (a *App) Leaderboard(ctx context.Context, days int) (leaderboard.Board, error) {
	now := time.Now()
	since := now.AddDate(0, 0, -days)
	sh := a.db.Shadow()
	vs, err := sh.LeaderboardVerdicts(ctx, since, leaderboardMaxVerdicts)
	if err != nil {
		return leaderboard.Board{}, err
	}
	seen := map[string]bool{}
	var uids []string
	for _, v := range vs {
		if !seen[v.SignalUID] {
			seen[v.SignalUID] = true
			uids = append(uids, v.SignalUID)
		}
	}
	trades, err := sh.LeaderboardTrades(ctx, since)
	if err != nil {
		return leaderboard.Board{}, err
	}
	infos, err := sh.LeaderboardSignals(ctx, uids)
	if err != nil {
		return leaderboard.Board{}, err
	}
	outcomes := make(map[string]leaderboard.Outcome, len(uids))
	bars := map[string][]market.Bar{}
	for _, uid := range uids {
		if o, ok := trades[uid]; ok {
			outcomes[uid] = o
			continue
		}
		si, ok := infos[uid]
		if !ok || si.Taken {
			outcomes[uid] = leaderboard.Pending
			continue
		}
		horizon := 24 * time.Hour
		if !si.Timeframe.Intraday() {
			horizon = 7 * 24 * time.Hour
		}
		key := si.Symbol + "|" + string(si.Timeframe) + "|" + market.ExchangeDate(si.BarStart)
		bs, ok := bars[key]
		if !ok {
			day := si.BarStart.Truncate(24 * time.Hour)
			if bs, err = a.market.StoredBars(ctx, si.Symbol, si.Timeframe, day, day.Add(horizon+24*time.Hour)); err != nil {
				return leaderboard.Board{}, err
			}
			bars[key] = bs
		}
		outcomes[uid] = leaderboard.Replay(si, bs, now)
	}
	rt := a.analyzer.GetRuntime()
	primary := rt.Model
	if rt.Mode == ai.ModeOff {
		primary = ""
	}
	return leaderboard.Score(leaderboard.Input{
		Now: now, Since: since, MinConfidence: rt.MinConfidence, PrimaryModel: primary,
		ShadowModels: a.analyzer.ShadowModels(), Verdicts: vs, Outcomes: outcomes,
	}), nil
}

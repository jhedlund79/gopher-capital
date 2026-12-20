package tuner

import (
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"math/rand/v2"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/candidates"
)

// SearchName is the source name of the bounded parameter search.
const SearchName = "tuner:search"

// DefaultStep is the default per-cycle move: a quarter of each parameter's
// allowed range.
const DefaultStep = 0.25

// Search is a bounded grid + random search around the current parameters.
// The first candidates are single-parameter grid moves (each tunable
// parameter one step up and down); the rest move two or three random
// parameters by a random amount inside the step. Every candidate passes
// Check before it is returned. It is deterministic for a given seed.
type Search struct {
	// Step is the per-cycle move as a fraction of each range (default 0.25).
	Step func() float64
	// Now seeds the random part (default time.Now; one seed per day).
	Now func() time.Time
}

// Name implements candidates.Source.
func (s *Search) Name() string { return SearchName }

func (s *Search) step() float64 {
	if s.Step != nil {
		if v := s.Step(); v > 0 && v <= 1 {
			return v
		}
	}
	return DefaultStep
}

// Propose implements candidates.Source.
func (s *Search) Propose(ctx context.Context, h candidates.History, max int) ([]candidates.Candidate, error) {
	if max <= 0 {
		return nil, nil
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	t := now().UTC()
	seed := fnv.New64a()
	fmt.Fprint(seed, t.Format(time.DateOnly), h.From, h.To)
	rng := rand.New(rand.NewPCG(seed.Sum64(), 0x5eed))
	step := s.step()

	var ids []string
	for _, id := range sortedKeys(h.Strategies) {
		if Tunable(id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	seen := map[string]bool{}
	var out []candidates.Candidate
	add := func(id string, cur, next map[string]any, why string) bool {
		if len(out) >= max || ctx.Err() != nil {
			return false
		}
		k := Key(id, Merge(cur, next))
		if seen[k] || Check(id, cur, next, step) != nil {
			return true
		}
		seen[k] = true
		out = append(out, candidates.Candidate{
			ID: fmt.Sprintf("ts_%d_%d", t.Unix(), len(out)+1), Kind: candidates.KindParams, StrategyID: id,
			Params: Merge(cur, next), Source: SearchName, Rationale: why, CreatedAt: t,
		})
		return true
	}

	// Grid: one parameter, one step up or down, strategies interleaved.
	type move struct {
		id, key string
		dir     float64
	}
	var grid []move
	for _, id := range ids {
		for _, k := range sortedKeys(bounds[id]) {
			grid = append(grid, move{id, k, 1}, move{id, k, -1})
		}
	}
	rng.Shuffle(len(grid), func(i, j int) { grid[i], grid[j] = grid[j], grid[i] })
	gridBudget := (max + 1) / 2
	for _, m := range grid {
		if len(out) >= gridBudget {
			break
		}
		cur := h.Strategies[m.id]
		c, ok := Number(cur[m.key])
		if !ok {
			continue
		}
		b := bounds[m.id][m.key]
		v := clampRound(c+m.dir*b.MaxMove(step), b)
		if !add(m.id, cur, map[string]any{m.key: v}, fmt.Sprintf("grid: %s %s one step (%v → %v)", m.key, dirWord(m.dir), c, v)) {
			break
		}
	}

	// Random: two or three parameters, random moves inside the step.
	for tries := 0; len(out) < max && tries < max*20; tries++ {
		id := ids[rng.IntN(len(ids))]
		cur := h.Strategies[id]
		keys := sortedKeys(bounds[id])
		rng.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
		n := 2 + rng.IntN(2)
		next := map[string]any{}
		for _, k := range keys[:min(n, len(keys))] {
			c, ok := Number(cur[k])
			if !ok {
				continue
			}
			b := bounds[id][k]
			if !b.Contains(c) { // leave hand-set out-of-range values alone
				continue
			}
			next[k] = clampRound(c+(rng.Float64()*2-1)*b.MaxMove(step), b)
		}
		if len(next) == 0 {
			continue
		}
		if !add(id, cur, next, fmt.Sprintf("random: %d parameters moved inside the per-cycle step", len(next))) {
			break
		}
	}
	return out, ctx.Err()
}

func dirWord(d float64) string {
	if d > 0 {
		return "up"
	}
	return "down"
}

// clampRound clamps v to the bound and rounds it (integers to whole
// numbers, others to 4 significant digits so values stay readable).
func clampRound(v float64, b Bound) float64 {
	v = math.Max(b.Min, math.Min(b.Max, v))
	if b.Int {
		return math.Round(v)
	}
	if v == 0 {
		return 0
	}
	mag := math.Pow(10, 3-math.Floor(math.Log10(math.Abs(v))))
	return math.Max(b.Min, math.Min(b.Max, math.Round(v*mag)/mag))
}

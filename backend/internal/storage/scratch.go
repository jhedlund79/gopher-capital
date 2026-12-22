package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// Scratch is a throwaway, fully migrated SQLite database in a temporary
// directory. Backtests use it so they never touch the real simulation book.
type Scratch struct {
	db  *DB
	dir string
}

// OpenScratch creates an empty scratch database. Close removes it.
func OpenScratch(ctx context.Context) (*Scratch, error) {
	dir, err := os.MkdirTemp("", "gopher-capital-backtest-*")
	if err != nil {
		return nil, fmt.Errorf("scratch dir: %w", err)
	}
	db, err := Open(ctx, filepath.Join(dir, "scratch.db"))
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return &Scratch{db: db, dir: dir}, nil
}

// Simulation returns the scratch simulation book.
func (s *Scratch) Simulation() simulation.Store { return s.db.Simulation() }

// SaveSignal stores a signal in the scratch book (registering the symbol,
// which the signals table references).
func (s *Scratch) SaveSignal(ctx context.Context, sig strategy.Signal) (bool, error) {
	if err := s.db.Market().EnsureSymbol(ctx, sig.Symbol); err != nil {
		return false, err
	}
	return s.db.Strategies().SaveSignal(ctx, sig)
}

// EnsureStrategy registers the strategy (signals reference it).
func (s *Scratch) EnsureStrategy(ctx context.Context, st strategy.Strategy, defaults map[string]json.RawMessage) error {
	return s.db.Strategies().EnsureStrategy(ctx, st, defaults)
}

// Close closes and deletes the scratch database.
func (s *Scratch) Close() error {
	err := s.db.Close()
	if rmErr := os.RemoveAll(s.dir); err == nil {
		err = rmErr
	}
	return err
}

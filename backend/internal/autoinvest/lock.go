package autoinvest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// Lock is the arming state. Only the owner's typed phrase arms.
type Lock struct {
	Armed   bool       `json:"armed"`
	ArmedAt *time.Time `json:"armed_at,omitempty"`
	// Amount, Limit and Mix are what the owner armed.
	Amount     money.Cents `json:"amount_cents"`
	Limit      money.Cents `json:"limit_cents"`
	Mix        string      `json:"mix,omitempty"`
	DisarmedAt *time.Time  `json:"disarmed_at,omitempty"`
	Reason     string      `json:"disarm_reason,omitempty"`
	Source     string      `json:"disarm_source,omitempty"` // api | cli | startup
	// Nonce matches the marker file, so a restored or copied database is
	// never armed.
	Nonce string `json:"nonce,omitempty"`
}

func (l Lock) covers(p Plan) bool {
	return p.Amount <= l.Amount && p.Limit <= l.Limit && p.mix() == l.Mix
}

// Phrase is what the owner types to arm.
func Phrase(p Plan) string {
	return fmt.Sprintf("ARM MONTHLY INVESTING WITH %s A MONTH UP TO %s", p.Amount, p.Limit)
}

func (s *Service) markerMatches() bool {
	if s.o.MarkerPath == "" || s.lock.Nonce == "" {
		return false
	}
	b, err := os.ReadFile(s.o.MarkerPath)
	return err == nil && strings.TrimSpace(string(b)) == s.lock.Nonce
}

// disarm needs mu held (or no other user yet).
func (s *Service) disarm(ctx context.Context, reason, source string) error {
	if !s.lock.Armed {
		return nil
	}
	now := s.o.Now().UTC()
	l := s.lock
	l.Armed, l.DisarmedAt, l.Reason, l.Source, l.Nonce = false, &now, reason, source, ""
	if s.o.MarkerPath != "" {
		_ = os.Remove(s.o.MarkerPath) // even if saving fails, a restart finds no match
	}
	s.lock = l // in force at once, saved or not
	if err := s.put(context.WithoutCancel(ctx), keyLock, l); err != nil {
		return err
	}
	s.o.Audit(ctx, "autoinvest_disarmed", map[string]any{"reason": reason, "source": source})
	go s.o.Alert(context.WithoutCancel(ctx), "Monthly investing disarmed", reason+". Nothing more is bought with real money; what you hold stays.")
	return nil
}

// Disarm stops real purchases at once and cancels open ones.
func (s *Service) Disarm(ctx context.Context, source string) error {
	s.mu.Lock()
	was := s.lock.Armed
	err := s.disarm(ctx, "disarmed by Jason", source)
	s.mu.Unlock()
	if err != nil || !was {
		return err
	}
	s.op.Lock()
	defer s.op.Unlock()
	s.stopPurchase(ctx, "stopped: disarmed")
	return s.save(ctx)
}

// Arm allows real purchases, up to the amounts in the phrase. seen holds the
// mix the owner was shown, which the phrase does not name.
func (s *Service) Arm(ctx context.Context, phrase string, seen Plan) error {
	switch {
	case s.o.Mode != ModeLive:
		return refuse("real money is not switched on: set AUTOINVEST_MODE=live in .env and restart")
	case s.o.DryRun:
		return refuse("AUTOINVEST_DRY_RUN=true: nothing can be sent, so there is nothing to arm. Set it to false in .env and restart first")
	case s.o.MarkerPath == "":
		return errors.New("no arming marker path configured")
	}
	s.op.Lock()
	defer s.op.Unlock()
	if err := s.refresh(ctx); err != nil {
		return refuse("cannot arm: %v", err)
	}
	s.publish()
	s.mu.Lock()
	x := s.snap
	s.mu.Unlock()
	if missing := unmet(s.requirements(ctx, x)); len(missing) > 0 {
		return refuse("cannot arm, still missing: %s", strings.Join(missing, "; "))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.plan == nil || strings.Join(strings.Fields(phrase), " ") != Phrase(*s.plan) {
		return refuse("the confirmation phrase does not match")
	}
	if s.plan.mix() != seen.mix() {
		return refuse("not armed: the saved mix is not the one you were shown. Check it and try again")
	}
	var nb [16]byte
	if _, err := rand.Read(nb[:]); err != nil {
		return err
	}
	now := s.o.Now().UTC()
	l := Lock{Armed: true, ArmedAt: &now, Amount: s.plan.Amount, Limit: s.plan.Limit, Mix: s.plan.mix(), Nonce: hex.EncodeToString(nb[:])}
	s.book.From = s.today()
	if err := s.put(ctx, keyBook+s.o.Mode, s.book); err != nil {
		return err
	}
	if err := os.WriteFile(s.o.MarkerPath, []byte(l.Nonce+"\n"), 0o600); err != nil {
		return fmt.Errorf("writing the arming marker: %w", err)
	}
	if err := s.put(ctx, keyLock, l); err != nil {
		_ = os.Remove(s.o.MarkerPath)
		return err
	}
	s.lock = l
	s.snap.Book.From = s.book.From
	s.o.Audit(ctx, "autoinvest_armed", map[string]any{"amount_cents": int64(l.Amount), "limit_cents": int64(l.Limit), "mix": l.Mix})
	go s.o.Alert(context.WithoutCancel(ctx), "Monthly investing ARMED", fmt.Sprintf("Real money: %s a month, up to %s in total. Disarm on the Monthly investing page.", l.Amount, l.Limit))
	return nil
}

// blocked says why nothing may be bought right now, or "". It is asked again
// just before every order; what cannot be read counts as blocked.
func (s *Service) blocked(ctx context.Context, halted bool) string {
	s.mu.Lock()
	plan, lock := s.plan, s.lock
	s.mu.Unlock()
	switch {
	case s.o.Mode == ModeOff:
		return "monthly investing is not connected to an account"
	case s.o.API == nil:
		return "the Alpaca account is not connected"
	case plan == nil:
		return "there is no plan yet"
	case !plan.On:
		return "the plan is paused"
	case halted:
		return "the account does not hold what the app bought"
	}
	if s.o.Kill == nil {
		return "the kill switch cannot be read"
	}
	if why, err := s.o.Kill(ctx); err != nil {
		return "the kill switch cannot be read"
	} else if why != "" {
		return "the kill switch is on (" + why + ")"
	}
	if s.o.Mode == ModeLive && !s.o.DryRun {
		if !lock.Armed {
			return "real money is not armed"
		}
		if !lock.covers(*plan) {
			return "the plan is not the one that was armed"
		}
	}
	return ""
}

// requirements lists what arming needs.
func (s *Service) requirements(ctx context.Context, x snapshot) []Item {
	s.mu.Lock()
	plan, test := s.plan, s.test
	s.mu.Unlock()
	var out []Item
	add := func(ok bool, title, detail string) { out = append(out, Item{Title: title, Met: ok, Detail: detail}) }
	add(!s.o.DryRun, "Dry run switched off", map[bool]string{true: "AUTOINVEST_DRY_RUN=true: orders are logged, not sent.", false: "Orders can be sent once armed."}[s.o.DryRun])
	switch {
	case x.Error != "":
		add(false, "Its own live Alpaca account", x.Error)
	case !x.Connected:
		add(false, "Its own live Alpaca account", "Not checked yet.")
	default:
		add(true, "Its own live Alpaca account", "Connected, "+x.Cash.String()+" to invest.")
	}
	add(plan != nil && plan.On, "A plan that is switched on", map[bool]string{true: "Saved.", false: "Save a plan and switch it on."}[plan != nil && plan.On])
	ok, detail := s.paperTested(ctx)
	add(ok, "A month bought on Alpaca paper first", detail)
	if tested := plan != nil && test != nil && test.Mix == plan.mix(); tested {
		add(true, "The mix looked up on past prices", fmt.Sprintf("%s to %s: %+.1f%% a year, worst drop %.0f%%. SPY: %+.1f%%, worst drop %.0f%%.",
			test.From, test.To, test.PerYear*100, test.Drop*100, test.BenchPerYear*100, test.BenchDrop*100))
	} else {
		add(false, "The mix looked up on past prices", "Runs by itself within a few minutes after the plan is saved.")
	}
	clean := x.Connected && len(x.Problems) == 0 && len(x.Book.Halted) == 0
	add(clean, "The account holds exactly what the app bought", map[bool]string{true: "Checked.", false: strings.Join(append(x.Book.Halted, x.Problems...), " ")}[clean])
	if s.o.Shared == nil {
		add(false, "Safeguards", "Not running.")
	} else if shared, err := s.o.Shared(ctx); err != nil {
		add(false, "Safeguards", "Could not be read: "+err.Error())
	} else {
		out = append(out, shared...)
	}
	return out
}

func unmet(items []Item) (out []string) {
	for _, it := range items {
		if !it.Met {
			out = append(out, it.Title)
		}
	}
	return out
}

// paperTested reads the paper book: one month bought in full, and no
// difference with the paper account left open.
func (s *Service) paperTested(ctx context.Context) (bool, string) {
	kv, err := s.o.Store.Settings(ctx)
	if err != nil {
		return false, "Could not be read."
	}
	var b Book
	if raw := kv[keyBook+ModePaper]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &b); err != nil {
			return false, "Could not be read."
		}
	}
	if len(b.Halted) > 0 {
		return false, "The paper account did not hold what the app bought: " + strings.Join(b.Halted, " ")
	}
	for i := len(b.Purchases) - 1; i >= 0; i-- {
		if p := b.Purchases[i]; p.Done && p.Note == "" && p.Spent > 0 {
			return true, fmt.Sprintf("%s bought for %s.", p.Spent, p.Period)
		}
	}
	return false, "Set AUTOINVEST_MODE=paper with a separate paper account, save the plan and press Buy now."
}

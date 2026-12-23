package safeguards

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// KeyCashBaseline stores the broker-cash baseline for cash reconciliation.
const KeyCashBaseline = "safeguards.cash_baseline"

// fillWindow is how far back fills are compared with the broker.
const fillWindow = 3 * 24 * time.Hour

// The broker is asked for orders from before the window, because a protective
// stop waits there for hours (one trading day at most) before it fills. Local
// orders are read from a little earlier still, so every broker order in the
// list can be matched to the order that placed it.
const (
	remoteLead = 24 * time.Hour
	localLead  = remoteLead + time.Hour
)

// settleGrace skips orders that changed this recently (a fill may be
// booked on one side and not yet the other).
const settleGrace = 2 * time.Minute

// CashBaseline pairs the broker's cash with the local ledger's cash at one
// moment; afterwards both must move by the same amount (D-045).
type CashBaseline struct {
	AccountID  string      `json:"account_id"`
	RemoteCash money.Cents `json:"remote_cash_cents"`
	LocalCash  money.Cents `json:"local_cash_cents"`
	At         time.Time   `json:"at"`
}

// OrderHistory is the optional broker capability to list past orders.
type OrderHistory interface {
	OrdersSince(ctx context.Context, after time.Time) ([]alpacapaper.Order, error)
}

const microsPerCent = 10_000

// priceTolerance is how far apart the two average prices of an order may be,
// in millionths of a dollar a share. The local book works in whole cents: it
// rounds the price (up to 2 cents a share) and the amount paid or received
// (up to 2 cents an order). The second part is large per share when only a
// fraction of a share was traded (D-081).
func priceTolerance(q money.Shares) int64 {
	return 2*microsPerCent + 2*microsPerCent*int64(money.ShareUnit)/int64(q)
}

// fillMismatch describes how the broker's record of an order differs from the
// local one in quantity or average price ("" = they agree).
func fillMismatch(o broker.Order, ro alpacapaper.Order) (string, error) {
	rq, err := parseQty(ro.FilledQty)
	if err != nil {
		return "", err
	}
	if rq != o.FilledQty {
		return fmt.Sprintf("%s %s order %s: broker filled %s, local book %s", o.Symbol, o.Side, o.ID, rq, o.FilledQty), nil
	}
	if ro.FilledAvgPrice == nil || *ro.FilledAvgPrice == "" || rq <= 0 {
		return "", nil
	}
	avg, err := alpacapaper.PriceMicros(*ro.FilledAvgPrice)
	if err != nil {
		// Not an error: that would stop every other comparison too.
		return fmt.Sprintf("%s %s order %s: broker average price %q is unreadable", o.Symbol, o.Side, o.ID, *ro.FilledAvgPrice), nil
	}
	if d := avg - int64(o.AvgFillPrice)*microsPerCent; max(d, -d) > priceTolerance(rq) {
		return fmt.Sprintf("%s %s order %s: broker average price $%s, local %s", o.Symbol, o.Side, o.ID, *ro.FilledAvgPrice, o.AvgFillPrice), nil
	}
	return "", nil
}

// compareFills checks every local order with fills in the window against
// the broker's record of the same order (quantity and average price), and
// looks for broker fills this app never booked. Fills of an earlier, ended
// session are known when that session booked the same quantity and price.
func (m *Manager) compareFills(ctx context.Context, acct string, now time.Time) ([]string, error) {
	hist, ok := m.d.Remote.(OrderHistory)
	if !ok || m.d.LocalOrders == nil {
		return nil, nil
	}
	since := now.Add(-fillWindow)
	local, err := m.d.LocalOrders(ctx, acct, since.Add(-localLead))
	if err != nil {
		return nil, fmt.Errorf("local orders: %w", err)
	}
	ended := map[string]broker.Order{}
	if m.d.EndedOrders != nil {
		os, err := m.d.EndedOrders(ctx, since.Add(-localLead))
		if err != nil {
			return nil, fmt.Errorf("orders of ended sessions: %w", err)
		}
		for _, o := range os {
			ended[alpacapaper.RemoteClientID(o.AccountID, o.ClientOrderID)] = o
		}
	}
	remote, err := hist.OrdersSince(ctx, since.Add(-remoteLead))
	if err != nil {
		return nil, fmt.Errorf("broker orders: %w", err)
	}
	byID := map[string]alpacapaper.Order{}
	for _, ro := range remote {
		byID[ro.ClientOrderID] = ro
	}
	var problems []string
	ours := map[string]bool{}
	for _, o := range local {
		cid := alpacapaper.RemoteClientID(acct, o.ClientOrderID)
		ours[cid] = true
		if o.CreatedAt.Before(since) || o.FilledQty == 0 || !o.Status.Final() || now.Sub(o.UpdatedAt) < settleGrace {
			continue
		}
		ro, found := byID[cid]
		if !found {
			problems = append(problems, fmt.Sprintf("%s %s order %s: filled locally but unknown at the broker", o.Symbol, o.Side, o.ID))
			continue
		}
		p, err := fillMismatch(o, ro)
		if err != nil {
			return nil, err
		}
		if p != "" {
			problems = append(problems, p)
		}
	}
	for _, ro := range remote {
		if ours[ro.ClientOrderID] {
			continue
		}
		q, err := parseQty(ro.FilledQty)
		if err != nil || q == 0 {
			continue
		}
		if upd, err := time.Parse(time.RFC3339Nano, ro.UpdatedAt); err == nil && now.Sub(upd) < settleGrace {
			continue // a protective stop that just executed is booked on the next tick
		}
		if o, ok := ended[ro.ClientOrderID]; ok {
			p, err := fillMismatch(o, ro)
			if err != nil {
				return nil, err
			}
			if p != "" {
				problems = append(problems, "ended session: "+p)
			}
			continue
		}
		if strings.HasPrefix(ro.ClientOrderID, alpacapaper.StopClientPrefix) {
			problems = append(problems, fmt.Sprintf("broker protective stop for %s filled %s shares but no exit is booked", ro.Symbol, q))
			continue
		}
		problems = append(problems, fmt.Sprintf("broker filled a %s %s order for %s shares that this app did not place", ro.Side, ro.Symbol, q))
	}
	return problems, nil
}

// compareCash checks that the broker's cash moved by the same amount as
// the local ledger's since the baseline. Small differences are expected
// from the simulator's fee estimates, so the tolerance is $1 plus 2 cents
// per fill since the baseline.
func (m *Manager) compareCash(ctx context.Context, acct string, now time.Time, openOrders bool) (problem string, drift *money.Cents, err error) {
	if m.d.Remote == nil || m.d.LocalAccount == nil {
		return "", nil, nil
	}
	ra, err := m.d.Remote.Account(ctx)
	if err != nil {
		return "", nil, fmt.Errorf("broker account: %w", err)
	}
	la, err := m.d.LocalAccount(ctx, acct)
	if err != nil {
		return "", nil, fmt.Errorf("local account: %w", err)
	}
	var base CashBaseline
	ok, err := m.load(ctx, KeyCashBaseline, &base)
	if err != nil {
		return "", nil, err
	}
	if !ok || base.AccountID != acct {
		if openOrders {
			return "", nil, nil // set the baseline only when nothing is in flight
		}
		base = CashBaseline{AccountID: acct, RemoteCash: ra.Cash.Cents(), LocalCash: la.Cash, At: now}
		return "", nil, m.save(ctx, KeyCashBaseline, base)
	}
	d := (ra.Cash.Cents() - base.RemoteCash) - (la.Cash - base.LocalCash)
	drift = &d
	if openOrders {
		return "", drift, nil
	}
	tol := money.Cents(100)
	if m.d.Fills != nil {
		if fs, err := m.d.Fills(ctx, acct); err == nil {
			for _, f := range fs {
				if f.FilledAt.After(base.At) {
					tol += 2
				}
			}
		}
	}
	if d > tol || d < -tol {
		return fmt.Sprintf("broker cash moved %s more than the local ledger since %s (tolerance %s): deposits, withdrawals, fees or trades outside this app",
			d, base.At.Format("Jan 2 15:04 MST"), tol), drift, nil
	}
	return "", drift, nil
}

// rebaseCash restarts cash reconciliation from the current balances (used
// when a halt is cleared after the person checked the account).
func (m *Manager) rebaseCash(ctx context.Context) error {
	if m.d.Remote == nil || m.d.LocalAccount == nil {
		return nil
	}
	acct := m.d.Engine.AccountID(ctx)
	ra, err := m.d.Remote.Account(ctx)
	if err != nil {
		return err
	}
	la, err := m.d.LocalAccount(ctx, acct)
	if err != nil {
		return err
	}
	return m.save(ctx, KeyCashBaseline, CashBaseline{AccountID: acct, RemoteCash: ra.Cash.Cents(), LocalCash: la.Cash, At: m.d.Now().UTC()})
}

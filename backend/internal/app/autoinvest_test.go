package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jhedlund79/gopher-capital/backend/internal/autoinvest"
	"github.com/jhedlund79/gopher-capital/backend/internal/safeguards"
)

const plan = `{"name":"S&P 500","holdings":[{"symbol":"SPY","weight_bps":10000}],"amount_cents":10000,"limit_cents":100000,"day":4,"on":true}`

func TestMonthlyInvestingIsOffByDefault(t *testing.T) {
	a := newTestApp(t, nil)
	code, body, _ := call(t, a, "GET", "/api/v1/autoinvest", "", "")
	if code != 200 || body["mode"] != "off" || body["connected"] != false || body["can_arm"] != false {
		t.Fatalf("%d %v", code, body)
	}
	for _, path := range []string{"arm", "disarm", "buy", "sell", "accept"} {
		if code, _, _ := call(t, a, "POST", "/api/v1/autoinvest/"+path, "", "{}"); code != 401 {
			t.Fatalf("%s without token: %d", path, code)
		}
	}
	if code, _, _ := call(t, a, "PUT", "/api/v1/autoinvest/plan", "", plan); code != 401 {
		t.Fatalf("plan without token: %d", code)
	}
	if code, _, _ := call(t, a, "PUT", "/api/v1/autoinvest/plan", "tok", `{"holdings":[],"surprise":1}`); code != 400 {
		t.Fatalf("unknown field: %d", code)
	}
	if code, body, _ := call(t, a, "PUT", "/api/v1/autoinvest/plan", "tok", strings.Replace(plan, "10000}", "5000}", 1)); code != 409 {
		t.Fatalf("half a mix: %d %v", code, body)
	}
	if code, body, _ := call(t, a, "PUT", "/api/v1/autoinvest/plan", "tok", plan); code != 200 || body["plans"].([]any)[0].(map[string]any)["day"] != float64(4) {
		t.Fatalf("plan: %d %v", code, body)
	}
	for path, b := range map[string]string{"buy": `{"id":1,"holdings":[{"symbol":"SPY","weight_bps":10000}],"amount_cents":10000}`, "sell": `{"plan":1,"symbol":"SPY"}`, "arm": `{"phrase":"ARM MONTHLY INVESTING WITH $100.00 A MONTH UP TO $1000.00","plans":[{"id":1,"holdings":[{"symbol":"SPY","weight_bps":10000}],"amount_cents":10000}]}`} {
		if code, body, _ := call(t, a, "POST", "/api/v1/autoinvest/"+path, "tok", b); code != 409 {
			t.Fatalf("%s while off: %d %v", path, code, body)
		}
	}
}

func TestMonthlyPlansOverTheAPI(t *testing.T) {
	a := newTestApp(t, nil)
	put := func(b string) (int, map[string]any) {
		code, body, _ := call(t, a, "PUT", "/api/v1/autoinvest/plan", "tok", b)
		return code, body
	}
	put(plan)
	if code, body := put(strings.Replace(plan, "S&P 500", "Second", 1)); code != 200 || len(body["plans"].([]any)) != 2 || body["monthly_cents"] != float64(20_000) || body["limit_cents"] != float64(100_000) {
		t.Fatalf("%d %v", code, body)
	}
	if code, body := put(strings.Replace(plan, `{"name"`, `{"id":1,"name"`, 1)); code != 200 || len(body["plans"].([]any)) != 2 {
		t.Fatalf("a change made a new plan: %d %v", code, body)
	}
	if code, _, _ := call(t, a, "DELETE", "/api/v1/autoinvest/plan/2", "", ""); code != 401 {
		t.Fatalf("removed without token: %d", code)
	}
	if code, _, _ := call(t, a, "DELETE", "/api/v1/autoinvest/plan/x", "tok", ""); code != 404 {
		t.Fatal(code)
	}
	if code, body, _ := call(t, a, "DELETE", "/api/v1/autoinvest/plan/2", "tok", ""); code != 200 || len(body["plans"].([]any)) != 1 {
		t.Fatalf("%d %v", code, body)
	}
	if code, _, _ := call(t, a, "DELETE", "/api/v1/autoinvest/plan/2", "tok", ""); code != 409 {
		t.Fatal(code)
	}
}

// Missing keys must never stop the app: the trading run goes on.
func TestMonthlyInvestingWithoutKeysDoesNotStopTheApp(t *testing.T) {
	keychainRunner = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("exit status 44") }
	defer func() { keychainRunner = nil }()
	for mode, want := range map[string]string{"paper": "AUTOINVEST_PAPER_KEY_ID", "live": "Keychain"} {
		a := newTestApp(t, map[string]string{"AUTOINVEST_MODE": mode})
		code, body, _ := call(t, a, "GET", "/api/v1/autoinvest", "", "")
		if code != 200 || body["connected"] != false || !strings.Contains(body["error"].(string), want) {
			t.Fatalf("%s: %d %v", mode, code, body)
		}
		a.autoinvest.Tick(context.Background())
	}
}

func TestMonthlyInvestingLiveStartsInDryRun(t *testing.T) {
	keychainRunner = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[2] != "gopher-capital-autoinvest-live" {
			t.Errorf("keychain service %q", args[2])
		}
		return []byte("AKTEST\n"), nil
	}
	defer func() { keychainRunner = nil }()
	a := newTestApp(t, map[string]string{"AUTOINVEST_MODE": "live"})
	_, body, _ := call(t, a, "GET", "/api/v1/autoinvest", "", "")
	if body["dry_run"] != true || body["can_arm"] != false || a.live.Config().Active || a.paper != nil {
		t.Fatalf("%v", body)
	}
	// What the trading strategy needs is not asked here.
	n := 0
	for _, it := range body["requirements"].([]any) {
		title := it.(map[string]any)["title"].(string)
		if strings.Contains(title, "SIP") || strings.Contains(title, "30") {
			t.Errorf("asks for %q", title)
		}
		n++
	}
	if n != 6+len(autoinvestShared) {
		t.Fatalf("%d requirements: %v", n, body["requirements"])
	}
	if code, body, _ := call(t, a, "POST", "/api/v1/autoinvest/arm", "tok", `{"phrase":"x"}`); code != 409 || !strings.Contains(body["error"].(string), "DRY_RUN") {
		t.Fatalf("%d %v", code, body)
	}
}

func TestMonthlyInvestingInTheSummary(t *testing.T) {
	r := monthlyInvesting(true, []autoinvest.Point{{Date: "2027-02-03", Value: 11_000, Cost: 10_000}, {Date: "2027-02-04", Value: 21_110, Cost: 20_000}})
	today, _ := r.Today("2027-02-04") // $100 bought today is not a gain
	if today < .005 || today > .0053 || r.Total() < .055 || r.Total() > .056 || r.Notes[0] != "real money" {
		t.Fatalf("%+v today %v", r, today)
	}
}

// The strategy's own hurdles, such as its profit check, must not lock this
// out: with only the shared items met, everything shared is met.
func TestSharedSafeguardsLeaveOutTheStrategy(t *testing.T) {
	a := newTestApp(t, nil)
	r, err := a.guards.Readiness(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	seen := false
	for i := range r.Items {
		r.Items[i].Status = "not_met"
		if slices.Contains(autoinvestShared, r.Items[i].ID) {
			r.Items[i].Status = "met"
		}
		seen = seen || r.Items[i].ID == "profit_check"
	}
	out, err := sharedItems(r.Items)
	if err != nil || len(out) != 6 || !seen {
		t.Fatalf("%v %v %v", out, err, seen)
	}
	for _, it := range out {
		if !it.Met || strings.Contains(it.Title, "SPY") {
			t.Errorf("%+v", it)
		}
	}
}

func TestMissingSharedSafeguardIsAnError(t *testing.T) {
	var all []safeguards.Item
	for _, id := range autoinvestShared {
		all = append(all, safeguards.Item{ID: id, Status: "met"})
	}
	if out, err := sharedItems(all); err != nil || len(out) != len(all) || !out[0].Met {
		t.Fatalf("%v %v", out, err)
	}
	if _, err := sharedItems(all[1:]); err == nil {
		t.Fatal("a missing safeguard went unnoticed")
	}
}

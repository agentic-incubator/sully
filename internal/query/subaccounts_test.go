package query

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// TestSubscriptionAccounts checks that each subscription names the accounts its sender writes to: the
// busiest first, and never one that is turned off.
func TestSubscriptionAccounts(t *testing.T) {
	mb := newMailbox(t)
	deals := bridge.Address{Name: "Shop Deals", Email: "deals@shop.example"}
	// The shop also writes twice to the work account, and often to the account that is turned off.
	for i := range 2 {
		mb.put(msg{account: "o", folder: "Inbox", id: fmt.Sprintf("work-deal%d@shop.example", i), from: deals,
			to: []bridge.Address{danaWork}, subject: "Deals for work", at: ago(time.Duration(i+1) * day), listID: "<deals.shop.example>"})
	}
	for i := range 40 {
		mb.put(msg{account: "x", folder: "INBOX", id: fmt.Sprintf("off-deal%d@shop.example", i), from: deals,
			subject: "Deals elsewhere", at: ago(time.Duration(i+1) * time.Hour), listID: "<deals.shop.example>"})
	}
	if err := mb.db.RebuildSenderStats(ctx); err != nil {
		t.Fatal(err)
	}
	e := mb.engine(Options{})

	all, err := e.Subscriptions(ctx, SubFilters{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	assertMetadataOnly(t, "subscriptions", all)
	by := map[string]Subscription{}
	for _, s := range all {
		if s.Accounts == nil {
			t.Errorf("%s: Accounts is nil, want a list", s.Email)
		}
		by[s.Email] = s
	}
	if got, want := by["deals@shop.example"].Accounts, []string{meGmail, meWork}; !slices.Equal(got, want) {
		t.Errorf("the shop writes to %v, want %v (busiest first, none turned off)", got, want)
	}
	if got, want := by["security@contoso.example"].Accounts, []string{meWork}; !slices.Equal(got, want) {
		t.Errorf("the security notices go to %v, want %v", got, want)
	}
	if got, want := by["digest@godigest.example"].Accounts, []string{meGmail}; !slices.Equal(got, want) {
		t.Errorf("the digest goes to %v, want %v", got, want)
	}

	// In JSON the field is "accounts", next to the fields that were there before.
	raw, err := json.Marshal(by["deals@shop.example"])
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"accounts":["` + meGmail + `","` + meWork + `"]`, `"email":"deals@shop.example"`, `"unsubscribe_link":`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("JSON %s lacks %s", raw, key)
		}
	}
}

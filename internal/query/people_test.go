package query

import (
	"math"
	"slices"
	"sort"
	"testing"
	"time"
)

func senderEmails(ss []Sender) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = s.Email
	}
	return out
}

func sorted(xs []string) []string {
	out := slices.Clone(xs)
	sort.Strings(out)
	return out
}

func TestSenders(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})

	all, err := e.Senders(ctx, SenderFilters{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	assertMetadataOnly(t, "senders", all)
	byEmail := map[string]Sender{}
	for _, s := range all {
		byEmail[s.Email] = s
	}
	// Dana's own addresses and the landlord, who only wrote to the account that is turned off, are not senders.
	for _, hidden := range []string{meGmail, meWork, landlord.Email, "dana@fastmail.example"} {
		if _, ok := byEmail[hidden]; ok {
			t.Errorf("%s is listed as a sender", hidden)
		}
	}
	if all[0].Email != "deals@shop.example" || all[0].Count != 30 || !all[0].Bulk || all[0].ReadRate != 0 {
		t.Errorf("the sender with most mail = %+v, want Shop Deals with 30 unread", all[0])
	}
	if got := byEmail["digest@godigest.example"]; got.Count != 12 || got.ReadRate != 0.25 || !got.Bulk || got.YouReplied ||
		math.Abs(got.MedianGapDays-7) > 0.01 || !got.LastSeen.Equal(ago(2*day)) || !got.FirstSeen.Equal(ago(79*day)) {
		t.Errorf("Go Digest = %+v", got)
	}
	if got := byEmail[priya.Email]; got.Name != "Priya Nair" || got.Domain != "northwind.example" || got.Count != 5 || got.Bulk || !got.YouReplied {
		t.Errorf("Priya = %+v", got)
	}
	if got := byEmail[riley.Email]; got.Count != 1 || got.Bulk || got.YouReplied || got.MedianGapDays != 0 {
		t.Errorf("Riley = %+v", got)
	}
	// No header says so, but nobody writes from noreply@.
	if got := byEmail["noreply@fabrikam.example"]; !got.Bulk {
		t.Errorf("noreply@fabrikam.example should count as bulk: %+v", got)
	}

	check := func(name string, f SenderFilters, want ...string) {
		t.Helper()
		got, err := e.Senders(ctx, f)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		assertMetadataOnly(t, name, got)
		if !slices.Equal(sorted(senderEmails(got)), sorted(want)) {
			t.Errorf("%s = %v, want %v", name, sorted(senderEmails(got)), sorted(want))
		}
	}
	check("people Dana has answered", SenderFilters{RepliedTo: boolPtr(true), Limit: 100},
		priya.Email, lee.Email, sam.Email, morgan.Email)
	check("new people since yesterday", SenderFilters{Kind: "personal", NewSince: ago(day)}, riley.Email, morgan.Email)
	check("new people in the last hour", SenderFilters{Kind: "people", NewSince: ago(time.Hour)}, riley.Email)
	check("new machines since yesterday", SenderFilters{Kind: "bulk", NewSince: ago(day)},
		"noreply@fabrikam.example", "tracking@northwind-parcel.example", "reservations@tailspin-hotels.example",
		"orders@fablebooks.example", "security@contoso.example")
	check("one domain", SenderFilters{Domain: "@Acme.example"}, sam.Email, morgan.Email)
	check("at least 20 mails", SenderFilters{MinCount: 20}, "deals@shop.example", "alex@contoso.example", "jo@contoso.example",
		"noor@contoso.example", "tomas@contoso.example", "ines@contoso.example", "kofi@contoso.example")
	check("nobody matches", SenderFilters{Domain: "nowhere.example"})

	// People only, never answered: the six colleagues and Riley.
	unanswered, err := e.Senders(ctx, SenderFilters{Kind: "personal", RepliedTo: boolPtr(false), Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(unanswered) != 7 {
		t.Errorf("people never answered = %v, want the six colleagues and Riley", senderEmails(unanswered))
	}
	for _, s := range unanswered {
		if s.Bulk || s.YouReplied {
			t.Errorf("%s is listed as a person never answered: %+v", s.Email, s)
		}
	}

	// A window counts the mail in it, and leaves out senders with none.
	window, err := e.Senders(ctx, SenderFilters{Since: ago(12 * time.Hour), Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, s := range window {
		counts[s.Email] = s.Count
	}
	wantCounts := map[string]int{
		morgan.Email: 2, "security@contoso.example": 2, sam.Email: 1, priya.Email: 1, riley.Email: 1, "deals@shop.example": 1,
		"no-reply@contoso-air.example": 1, "reservations@tailspin-hotels.example": 1, "noreply@fabrikam.example": 1,
		"tracking@northwind-parcel.example": 1, "orders@fablebooks.example": 1,
	}
	if len(counts) != len(wantCounts) {
		t.Errorf("senders in the last 12 hours = %v, want %v", counts, wantCounts)
	}
	for email, n := range wantCounts {
		if counts[email] != n {
			t.Errorf("%s wrote %d in the last 12 hours, want %d", email, counts[email], n)
		}
	}
	if window[0].Count != 2 || window[len(window)-1].Count != 1 {
		t.Errorf("a window should still list the most mail first: %v", counts)
	}
	old, err := e.Senders(ctx, SenderFilters{Until: ago(700 * day)})
	if err != nil {
		t.Fatal(err)
	}
	if len(old) != 1 || old[0].Email != "renewals@fabrikam-domains.example" || old[0].Count != 1 {
		t.Errorf("senders before two years ago = %+v", old)
	}

	// Sorting and limits.
	for sortBy, first := range map[string]string{"recent": riley.Email, "new": riley.Email, "count": "deals@shop.example", "": "deals@shop.example"} {
		got, err := e.Senders(ctx, SenderFilters{Sort: sortBy, Limit: 3})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 3 || got[0].Email != first {
			t.Errorf("sort %q: %v, want 3 with %s first", sortBy, senderEmails(got), first)
		}
	}
	if def, _ := e.Senders(ctx, SenderFilters{}); len(def) != DefaultResultLimit {
		t.Errorf("default limit gave %d senders, want %d", len(def), DefaultResultLimit)
	}
	if _, err := e.Senders(ctx, SenderFilters{Kind: "robots"}); err == nil {
		t.Error("an unknown kind should be an error")
	}
	if _, err := e.Senders(ctx, SenderFilters{Sort: "size"}); err == nil {
		t.Error("an unknown sort should be an error")
	}
}

func subEmails(ss []Subscription) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = s.Email
	}
	return out
}

func TestSubscriptions(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})

	all, err := e.Subscriptions(ctx, SubFilters{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	assertMetadataOnly(t, "subscriptions", all)
	want := []string{
		"deals@shop.example", "digest@godigest.example", "billing@northwind-internet.example", "news@climate.example",
		"billing@streamco.example", "renewals@fabrikam-domains.example", "policy@tailspin-insurance.example",
		"no-reply@contoso-air.example", "security@contoso.example",
	}
	if !slices.Equal(sorted(subEmails(all)), sorted(want)) {
		t.Fatalf("subscriptions = %v, want %v", sorted(subEmails(all)), sorted(want))
	}
	// Most mail first.
	if !slices.Equal(subEmails(all)[:5], want[:5]) {
		t.Errorf("order = %v, want %v first", subEmails(all), want[:5])
	}
	by := map[string]Subscription{}
	for _, s := range all {
		by[s.Email] = s
	}

	deals := by["deals@shop.example"]
	if deals.Cadence != CadenceDaily || deals.Count != 30 || deals.ReadRate != 0 || deals.UnsubscribeLink != "https://shop.example/unsub" ||
		deals.UnsubscribeOneClick || deals.LooksLikeReceipt || deals.LatestSubject != "Today's deals" || deals.LatestMessageID != mb.id("deals00@shop.example") {
		t.Errorf("Shop Deals = %+v", deals)
	}
	digest := by["digest@godigest.example"]
	if digest.Name != "The Go Digest" || digest.Domain != "godigest.example" || digest.Cadence != CadenceWeekly || digest.ReadRate != 0.25 ||
		digest.UnsubscribeLink != "https://godigest.example/unsubscribe?u=123" || !digest.UnsubscribeOneClick || digest.LooksLikeReceipt ||
		digest.LatestMessageID != mb.id("digest00@godigest.example") || !digest.LastSeen.Equal(ago(2*day)) {
		t.Errorf("Go Digest = %+v", digest)
	}
	internet := by["billing@northwind-internet.example"]
	if internet.Cadence != CadenceMonthly || !internet.LooksLikeReceipt || internet.UnsubscribeLink != "" || internet.UnsubscribeOneClick ||
		internet.ReadRate != 1 || internet.LatestSubject != "Your Northwind Internet invoice for November" {
		t.Errorf("Northwind Internet = %+v", internet)
	}
	climate := by["news@climate.example"]
	if climate.Cadence != CadenceMonthly || climate.LooksLikeReceipt || climate.ReadRate != 0.5 ||
		climate.UnsubscribeLink != "mailto:leave@climate.example?subject=unsubscribe" || climate.UnsubscribeOneClick {
		t.Errorf("Climate Monthly = %+v", climate)
	}
	if s := by["billing@streamco.example"]; s.Cadence != CadenceMonthly || !s.LooksLikeReceipt || !s.UnsubscribeOneClick {
		t.Errorf("StreamCo = %+v", s)
	}
	for _, email := range []string{"renewals@fabrikam-domains.example", "policy@tailspin-insurance.example"} {
		if s := by[email]; s.Cadence != CadenceYearly || !s.LooksLikeReceipt || s.Count != 2 {
			t.Errorf("%s = %+v, want a yearly receipt", email, s)
		}
	}
	if s := by["security@contoso.example"]; s.Cadence != CadenceIrregular || s.LooksLikeReceipt {
		t.Errorf("Contoso security notices = %+v", s)
	}

	check := func(name string, f SubFilters, want ...string) {
		t.Helper()
		got, err := e.Subscriptions(ctx, f)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		assertMetadataOnly(t, name, got)
		if !slices.Equal(subEmails(got), want) {
			t.Errorf("%s = %v, want %v", name, subEmails(got), want)
		}
	}
	check("never opened", SubFilters{NeverOpened: true}, "deals@shop.example")
	check("monthly", SubFilters{Cadence: "Monthly"}, "billing@northwind-internet.example", "news@climate.example", "billing@streamco.example")
	check("weekly", SubFilters{Cadence: CadenceWeekly}, "digest@godigest.example")
	check("at least ten", SubFilters{MinCount: 10}, "deals@shop.example", "digest@godigest.example")
	check("one sender", SubFilters{From: "*@shop.example"}, "deals@shop.example")
	check("by name", SubFilters{From: "streamco"}, "billing@streamco.example")
	check("limit", SubFilters{Limit: 2}, "deals@shop.example", "digest@godigest.example")
	check("nothing", SubFilters{From: "nobody@nowhere.example"})

	receipts, err := e.Subscriptions(ctx, SubFilters{ReceiptsOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	wantReceipts := []string{
		"billing@northwind-internet.example", "billing@streamco.example", "renewals@fabrikam-domains.example",
		"policy@tailspin-insurance.example", "no-reply@contoso-air.example",
	}
	if !slices.Equal(sorted(subEmails(receipts)), sorted(wantReceipts)) {
		t.Errorf("receipt senders = %v, want %v", sorted(subEmails(receipts)), sorted(wantReceipts))
	}
	if _, err := e.Subscriptions(ctx, SubFilters{Cadence: "fortnightly"}); err == nil {
		t.Error("an unknown cadence should be an error")
	}
}

func TestRenewals(t *testing.T) {
	mb := newMailbox(t)
	e := mb.engine(Options{})

	type due struct {
		email string
		days  int
	}
	check := func(within time.Duration, want ...due) {
		t.Helper()
		got, err := e.Renewals(ctx, within)
		if err != nil {
			t.Fatal(err)
		}
		assertMetadataOnly(t, "renewals", got)
		var have []due
		for _, r := range got {
			have = append(have, due{r.Email, r.DaysUntil})
			if !r.DueAt.Equal(fixedNow.Add(time.Duration(r.DaysUntil) * day)) {
				t.Errorf("%s is due at %s, which is not %d days from now", r.Email, r.DueAt, r.DaysUntil)
			}
			if !r.LooksLikeReceipt {
				t.Errorf("%s is listed as a renewal but does not look like a receipt", r.Email)
			}
		}
		if !slices.Equal(have, want) {
			t.Errorf("renewals within %s = %v, want %v", within, have, want)
		}
	}
	// The internet bill comes every 30 days and last came 27 days ago. The domain renewed 340 days ago:
	// a yearly renewal is listed from 35 days before it is due.
	check(14*day, due{"billing@northwind-internet.example", 3}, due{"renewals@fabrikam-domains.example", 25})
	// StreamCo charged 10 days ago, so about 20 days from now.
	check(30*day, due{"billing@northwind-internet.example", 3}, due{"billing@streamco.example", 20}, due{"renewals@fabrikam-domains.example", 25})
	check(2*day, due{"renewals@fabrikam-domains.example", 25})
	check(-time.Hour, due{"renewals@fabrikam-domains.example", 25})
	// The insurance renewed 100 days ago and the newsletters are not receipts: never listed.
	far, err := e.Renewals(ctx, 60*day)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range far {
		if r.Email == "policy@tailspin-insurance.example" || r.Email == "news@climate.example" || r.Email == "deals@shop.example" {
			t.Errorf("%s is not about to renew", r.Email)
		}
	}
}

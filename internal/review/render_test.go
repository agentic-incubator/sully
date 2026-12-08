package review

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestCatalog(t *testing.T) {
	want := "money by-month by-category merchants biggest refunds subscriptions travel deliveries people work inbox for-your-accountant next-year"
	var ids []string
	for _, s := range Catalog() {
		ids = append(ids, s.ID)
		if s.Title == "" || s.About == "" || strings.ContainsAny(s.About, "!") {
			t.Errorf("section %q needs a title and a plain line about it", s.ID)
		}
	}
	if got := strings.Join(ids, " "); got != want {
		t.Errorf("catalog = %s\n   want = %s", got, want)
	}
	// The caller's copy is its own.
	Catalog()[0].ID = "changed"
	if Catalog()[0].ID != SectionMoney {
		t.Error("Catalog handed out its own list")
	}
}

func TestRecipe(t *testing.T) {
	var all Recipe
	if len(all.Sections()) != len(Catalog()) || !all.Has(SectionTravel) {
		t.Error("the zero recipe must have every section")
	}
	r, err := NewRecipe([]string{" Travel ", "for_your_accountant", "next year", ""})
	if err != nil {
		t.Fatal(err)
	}
	if r.Has(SectionTravel) || r.Has(SectionAccountant) || r.Has(SectionNextYear) || !r.Has(SectionMoney) || len(r.Sections()) != len(Catalog())-3 {
		t.Errorf("sections = %+v", r.Sections())
	}
	if first := r.Sections()[0]; first.ID != SectionMoney {
		t.Errorf("sections are out of order: %+v", r.Sections())
	}
	_, err = NewRecipe([]string{"travel", "bigest"})
	if err == nil || !strings.Contains(err.Error(), `"bigest" is not a section`) || !strings.Contains(err.Error(), "biggest") {
		t.Errorf("a misspelt section gave %v", err)
	}
}

func TestTable(t *testing.T) {
	tb := table{head: []string{"Month", "Spent", "", "Why"}, right: []bool{false, true, false, false}}
	tb.add("Jan", "€1,654.65", "████", "Hotel")
	tb.add("Feb", "€9.00", "█", "")
	want := "" +
		"| Month |     Spent |      | Why   |\n" +
		"|-------|----------:|------|-------|\n" +
		"| Jan   | €1,654.65 | ████ | Hotel |\n" +
		"| Feb   |     €9.00 | █    |       |\n"
	if got := tb.String(); got != want {
		t.Errorf("table:\n%s\nwant:\n%s", got, want)
	}
	if got := (&table{head: []string{"A"}, right: []bool{false}}).String(); got != "" {
		t.Errorf("a table with no rows printed %q", got)
	}
}

func TestBar(t *testing.T) {
	for _, tc := range []struct {
		value, most int64
		want        int
	}{{100, 100, 20}, {50, 100, 10}, {1, 100000, 1}, {0, 100, 0}, {26, 100, 5}, {5, 0, 0}, {-5, 100, 0}} {
		if got := strings.Count(bar(tc.value, tc.most), "█"); got != tc.want {
			t.Errorf("bar(%d, %d) has %d blocks, want %d", tc.value, tc.most, got, tc.want)
		}
	}
}

func TestSmallWords(t *testing.T) {
	d := func(m time.Month, day int) time.Time { return on(2025, m, day) }
	for got, want := range map[string]string{
		span(d(time.July, 10), d(time.July, 10)):   "10 Jul",
		span(d(time.April, 18), d(time.April, 21)): "18 to 21 Apr",
		span(d(time.June, 28), d(time.July, 3)):    "28 Jun to 3 Jul",
		howLong(20 * time.Second):                  "1 minute",
		howLong(30 * time.Minute):                  "30 minutes",
		howLong(90 * time.Minute):                  "2 hours",
		howLong(60 * time.Minute):                  "1 hour",
		howLong(72 * time.Hour):                    "3 days",
		share(0):                                   "0%",
		share(4):                                   "<1%",
		share(5):                                   "1%",
		share(264):                                 "26%",
		share(1000):                                "100%",
		num(18342):                                 "18,342",
		num(7):                                     "7",
		plural(1, "receipt", "receipts"):           "1 receipt",
		plural(1412, "receipt", "receipts"):        "1,412 receipts",
		listOf([]string{"a"}):                      "a",
		listOf([]string{"a", "b", "c"}):            "a, b and c",
		foldTable([]item{{colWho: "a"}, {colWho: "b", colCount: "2"}}):                                                             "| Who | Count |\n| --- | ---: |\n| **a** |  |\n| **b** | 2 |\n",
		foldTable([]item{{colWho: "1"}, {colWho: "2"}, {colWho: "3"}, {colWho: "4"}, {colWho: "5"}, {colWho: "6"}, {colWho: "7"}}): "| Who |\n| --- |\n| **1** |\n| **2** |\n| **3** |\n| **4** |\n| **5** |\n\n- and 2 more\n\n| Who |\n| --- |\n| **6** |\n| **7** |\n",
		what("Flight to Lisbon, 2025-07-08 to 2025-07-15"):                                                                         "Flight to Lisbon",
		what("Hotel in Denver, 3 nights, 2025-04-18 to 2025-04-21"):                                                                "Hotel in Denver, 3 nights",
		what("Desk | chair [x](https://example.com)"):                                                                              "Desk chair x",
		link("receipt", "", "https://mail.example/m/1"):                                                                            " [receipt](https://mail.example/m/1)",
		link("receipt", "message://%3Cm1@mail.example%3E", "https://x.example"):                                                    " [receipt](message://%3Cm1@mail.example%3E)",
		link("receipt", "javascript:alert(1)", "data:text/html,x"):                                                                 "",
		link("receipt", "https://x.example/a) [more](https://evil.example", ""):                                                    "",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestChangeFromLastYear(t *testing.T) {
	p := newPage(Totals{Year: 2025}, Recipe{}, sentences{})
	for _, tc := range []struct {
		spent, previous int64
		want            string
	}{
		{548000, 357000, "up 1,910 USD"}, {391240, 415240, "down 240 USD"}, {114000, 113500, "flat"},
		{10000, 0, "new"}, {150, 100, "flat"}, {100000, 50, "up 1,000 USD"},
	} {
		if got := p.change(CategoryTotal{Spent: tc.spent, Previous: tc.previous}, "USD"); got != tc.want {
			t.Errorf("change(%d from %d) = %q, want %q", tc.spent, tc.previous, got, tc.want)
		}
	}
	if !p.allowed["1,910 USD"] || !p.allowed["240 USD"] {
		t.Errorf("the rounded changes were not remembered for the amount check: %v", p.allowed)
	}
}

// A review of currencies with no decimals, three decimals and no name at all, written without a
// model, with text out of mail that tries to be markup.
func TestWriteOtherCurrencies(t *testing.T) {
	jan := on(2025, time.January, 9)
	hotel := Row{Kind: KindBooking, Merchant: "Sakura **Inn**", Description: "Hotel in Kyoto, 2 nights | <b>deal</b> for 50 USD", Date: jan, AmountMinor: 25600, Currency: "JPY",
		ClientLink: "message://%3Cm1@mail.example%3E"}
	dates := Row{Kind: KindPurchase, Merchant: "Souk Al Mubarakiya", Description: "Dates", Date: jan, AmountMinor: 1250, Currency: "KWD"}
	months := func(r Row) [12]MonthTotal {
		var out [12]MonthTotal
		for i := range out {
			out[i].Month = time.Month(i + 1)
		}
		out[0] = MonthTotal{Month: time.January, Spent: r.AmountMinor, Count: 1, Top: []Row{r}}
		return out
	}
	one := func(r Row) CurrencyTotals {
		return CurrencyTotals{Currency: r.Currency, Spent: r.AmountMinor, Net: r.AmountMinor, MonthlyAverage: divRound(r.AmountMinor, 12), Purchases: 1,
			Months: months(r), Categories: []CategoryTotal{{Category: "Travel", Spent: r.AmountMinor, Count: 1, Permille: 1000}},
			Merchants: []MerchantTotal{{Merchant: r.Merchant, Spent: r.AmountMinor, Orders: 1}}, Biggest: []Row{r}}
	}
	bare := Row{Kind: KindPurchase, Merchant: "Corner Shop", Date: jan, AmountMinor: 700}
	totals := Totals{Year: 2025, Months: 12, Receipts: 3, Merchants: 3, Waiting: 1, Money: []CurrencyTotals{one(hotel), one(dates), one(bare)}}
	md, rep, err := Write(context.Background(), nil, totals, Recipe{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"3 receipts from 3 merchants.\n",
		"1 more mail looks like a receipt and has not been read yet: `sully extract --year 2025` reads them.",
		"You spent **25,600 JPY** that came with an email receipt, about 2,133 JPY a month.",
		"In KWD you spent **1.250 KWD**.",
		"On receipts that named no currency you spent **7.00**.",
		"### Other currencies (KWD)\n",
		"**By month, KWD**\n",
		"### Amounts with no currency\n",
		"| Jan   | 1.250 KWD | ████████████████████ | Dates         |",
		"**By month**\n",
		"| Jan   |  7.00 | ████████████████████ | Corner Shop   |",
		"| 9 Jan | **Sakura Inn** | Hotel in Kyoto, 2 nights deal for [amount removed] | 25,600 JPY | [receipt](message://%3Cm1@mail.example%3E) |",
		"| **Souk Al Mubarakiya** | 1.250 KWD | 1 |",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("the review lacks %q:\n%s", want, md)
		}
	}
	// The "50 USD" in the description is not an amount Go computed: it goes, wherever it is printed.
	if strings.Contains(md, "50 USD") || strings.Contains(md, "<b>") || strings.Contains(md, "**Inn**") || len(rep.Removed) == 0 {
		t.Errorf("mail text got through as written (removed %q):\n%s", rep.Removed, md)
	}
	if strings.Join(rep.Empty, " ") != "refunds subscriptions travel deliveries people work inbox for-your-accountant next-year" {
		t.Errorf("empty sections = %v", rep.Empty)
	}
}

func TestWriteEmptyAndRunningYears(t *testing.T) {
	ctx := context.Background()
	md, rep, err := Write(ctx, &writerModel{answer: carefulRemarks}, Totals{Year: 2025, Months: 12}, Recipe{})
	if err != nil {
		t.Fatal(err)
	}
	want := "# 2025 in mail\n0 receipts from 0 merchants.\n\nNo receipts were found in the mail of 2025.\n\n" +
		"*Every number here was added up by sully from the receipts it found.*\n"
	if md != want || len(rep.Sections) != 0 || len(rep.Empty) != len(Catalog()) || rep.ModelUsed {
		t.Errorf("an empty year:\n%s\nreport %+v", md, rep)
	}

	// A year that is still running shows the months so far and says so.
	var months [12]MonthTotal
	for i := range months {
		months[i].Month = time.Month(i + 1)
	}
	months[1].Spent, months[1].Count = 4200, 1
	running := Totals{Year: 2026, Months: 3, Receipts: 1, Merchants: 1, Money: []CurrencyTotals{{Currency: "USD", Spent: 4200, Net: 4200, MonthlyAverage: 1400, Purchases: 1, Months: months}},
		Subscriptions: Subscriptions{Cancelled: []Subscription{{Merchant: "Lingo"}}}, People: People{Waiting: 1, WaitingOldest: on(2026, time.February, 3)}}
	md, _, err = Write(ctx, nil, running, Recipe{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"The year is still running: this covers January to March.",
		"| Jan   |  0.00 USD |                      | No receipts   |",
		"| Mar   |  0.00 USD |",
		"None active now.",
		"- Still waiting on your reply now: 1 conversation, the oldest from 3 Feb",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("the running year lacks %q:\n%s", want, md)
		}
	}
	if strings.Contains(md, "| Apr") || strings.Contains(md, "at year end") {
		t.Errorf("the running year shows months that have not begun:\n%s", md)
	}
}

func TestParseSentences(t *testing.T) {
	got, err := parseSentences("<think>hm {\"x\": 1}</think>Sure: {\"note\": 1} then ```json\n{\"money\": \"A calm year.\", \"months\": {\"January\": \"a\", \"feb\": \"b\", \"3\": \"c\", \"2025-04\": \"d\", \"13\": \"x\", \"Smarch\": \"y\", \"May\": 5}}\n``` bye")
	if err != nil {
		t.Fatal(err)
	}
	if got.Money != "A calm year." || got.Months != [12]string{"a", "b", "c", "d"} {
		t.Errorf("sentences = %+v", got)
	}
	if got, err := parseSentences(`{"months": {"Dec": "gifts"}}`); err != nil || got.Months[11] != "gifts" || got.Money != "" {
		t.Errorf("months only = %+v, %v", got, err)
	}
	for _, bad := range []string{"", "no json here", `{"other": 1}`, `["money"]`, `{"money": `} {
		if _, err := parseSentences(bad); err == nil {
			t.Errorf("parseSentences(%q) found sentences", bad)
		}
	}
}

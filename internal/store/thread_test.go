package store

import (
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

func TestNormalizeSubject(t *testing.T) {
	for in, want := range map[string]string{
		"Kitchen remodel":                 "kitchen remodel",
		"Re: Kitchen remodel":             "kitchen remodel",
		"RE: Fwd:  FW: Kitchen   remodel": "kitchen remodel",
		"AW: SV: re:Kitchen remodel ":     "kitchen remodel",
		"Regarding the remodel":           "regarding the remodel",
		"Re:":                             "",
		"":                                "",
	} {
		if got := NormalizeSubject(in); got != want {
			t.Errorf("NormalizeSubject(%q) = %q, want %q", in, got, want)
		}
	}
}

func threadOf(t *testing.T, f fixture, id int64) int64 {
	t.Helper()
	return one[int64](t, f.DB, `SELECT thread_id FROM message WHERE id = ?`, id)
}

func TestThreadByProviderThreadID(t *testing.T) {
	f := newFixture(t)
	a := mail("p1@example.org", "sam@northwind.example", "Quote", 0)
	a.ProviderThreadID = "T-1"
	b := mail("p2@example.org", "lee@fabrikam.example", "Something else entirely", time.Hour)
	b.ProviderThreadID = "T-1"
	c := mail("p3@example.org", "sam@northwind.example", "Quote", 2*time.Hour)
	c.ProviderThreadID = "T-2" // same subject and sender, but the provider says it is another conversation
	ta, tb, tc := threadOf(t, f, f.put(t, a)), threadOf(t, f, f.put(t, b)), threadOf(t, f, f.put(t, c))
	if ta != tb {
		t.Error("messages with the same provider thread id must share a thread")
	}
	if tc == ta {
		t.Error("a different provider thread id must start a new thread")
	}
}

func TestThreadByReplyChain(t *testing.T) {
	f := newFixture(t)
	root := f.put(t, mail("root@example.org", "sam@northwind.example", "Venue deposit", 0))

	reply := mail("reply@example.com", me, "A new subject line", time.Hour)
	reply.FolderRef, reply.InReplyTo = sentG, "<root@example.org>"
	reply.To = []bridge.Address{{Email: "sam@northwind.example"}}
	if threadOf(t, f, f.put(t, reply)) != threadOf(t, f, root) {
		t.Error("a reply (In-Reply-To) must join the thread of the mail it answers")
	}

	deep := mail("deep@example.org", "sam@northwind.example", "Yet another subject", 2*time.Hour)
	deep.References = []string{"<gone@example.org>", "<root@example.org>"}
	if threadOf(t, f, f.put(t, deep)) != threadOf(t, f, root) {
		t.Error("a message citing a known one in References must join its thread")
	}

	// The same Message-IDs in the other account are another person's conversation.
	other := mail("reply2@example.org", "sam@northwind.example", "Unrelated", time.Hour)
	other.AccountRef, other.FolderRef, other.InReplyTo = "o", inboxO, "root@example.org"
	if threadOf(t, f, f.putIn(t, f.outlook.ID, other)) == threadOf(t, f, root) {
		t.Error("threads must not cross accounts")
	}
}

func TestThreadWhenTheReplyIsRecordedFirst(t *testing.T) {
	f := newFixture(t)
	reply := mail("late-reply@example.org", "sam@northwind.example", "Sounds good", time.Hour)
	reply.InReplyTo = "early@example.org"
	sibling := mail("sibling@example.org", "lee@fabrikam.example", "Also fine by me", 2*time.Hour)
	sibling.InReplyTo = "early@example.org"
	r, s := f.put(t, reply), f.put(t, sibling)
	if threadOf(t, f, r) != threadOf(t, f, s) {
		t.Error("two replies to the same mail must share a thread even when that mail is not in the index")
	}
	parent := f.put(t, mail("early@example.org", "pat@contoso.example", "Lunch on Friday 11 December?", 0))
	if threadOf(t, f, parent) != threadOf(t, f, r) {
		t.Error("the answered mail, recorded last, must join its replies' thread")
	}
	got := one[string](t, f.DB, `SELECT message_count || '|' || root_message_id || '|' || first_at || '|' || last_at FROM thread WHERE id = ?`, threadOf(t, f, r))
	want := "3|early@example.org|" + num(t0.Unix()) + "|" + num(t0.Add(2*time.Hour).Unix())
	if got != want {
		t.Errorf("thread = %q, want %q (the earliest message is the root)", got, want)
	}
}

func TestThreadBySubject(t *testing.T) {
	day := 24 * time.Hour
	for _, tc := range []struct {
		name   string
		second bridge.Message
		same   bool
	}{
		{"same sender, reply prefix, a week later", mail("s2@example.org", "sam@northwind.example", "RE: Kitchen remodel", 7*day), true},
		{"you answering the sender, no reply headers", func() bridge.Message {
			m := mail("s3@example.com", me, "Re: Kitchen remodel", day)
			m.FolderRef, m.To = sentG, []bridge.Address{{Email: "sam@northwind.example"}}
			return m
		}(), true},
		{"someone the first mail was copied to", func() bridge.Message {
			m := mail("s4@example.org", "lee@fabrikam.example", "Fwd: Kitchen remodel", day)
			return m
		}(), true},
		{"a stranger with the same subject (only you in common)", mail("s5@example.org", "promo@tailspin.example", "Kitchen remodel", day), false},
		{"same sender, 31 days later", mail("s6@example.org", "sam@northwind.example", "Re: Kitchen remodel", 31*day), false},
		{"same sender, another subject", mail("s7@example.org", "sam@northwind.example", "Bathroom remodel", day), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			first := mail("s1@example.org", "sam@northwind.example", "Kitchen remodel", 0)
			first.Cc = []bridge.Address{{Email: "lee@fabrikam.example"}}
			a, b := threadOf(t, f, f.put(t, first)), threadOf(t, f, f.put(t, tc.second))
			if (a == b) != tc.same {
				t.Errorf("same thread = %v, want %v", a == b, tc.same)
			}
		})
	}
}

func TestMailWithNoSubjectIsNotThreadedBySubject(t *testing.T) {
	f := newFixture(t)
	a := threadOf(t, f, f.put(t, mail("e1@example.org", "sam@northwind.example", "", 0)))
	b := threadOf(t, f, f.put(t, mail("e2@example.org", "sam@northwind.example", "Re:", time.Hour)))
	if a == b {
		t.Error("two mails with empty subjects must not be put in one thread")
	}
}

// planOf returns the detail lines of EXPLAIN QUERY PLAN for a query, as SQLite plans it on the writer
// handle that sync uses.
func planOf(t *testing.T, d *DB, query string, args ...any) string {
	t.Helper()
	rows, err := d.rw.Query(`EXPLAIN QUERY PLAN `+query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN %s: %v", query, err)
	}
	defer func() { _ = rows.Close() }()
	var lines []string
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if err := rows.Scan(&id, &parent, &notUsed, &detail); err != nil {
			t.Fatal(err)
		}
		lines = append(lines, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}

// Without the partial index, placing each new message scanned every thread of its account, so a first
// sync slowed down with every message it recorded and never finished on a large mailbox.
func TestThreadByProviderUsesItsIndex(t *testing.T) {
	f := newFixture(t)
	plan := planOf(t, f.DB, threadByProviderSQL, f.gmail.ID, "T-1")
	if !strings.Contains(plan, "INDEX thread_provider (account_id=? AND provider_thread_id=?)") {
		t.Errorf("finding a thread by the provider's id must use the index thread_provider; plan:\n%s", plan)
	}
	// The old query, without the index's own WHERE term, can't use the partial index. This shows the
	// test above would catch the term being dropped again.
	old := planOf(t, f.DB, `SELECT id FROM thread WHERE account_id = ? AND provider_thread_id = ? ORDER BY id LIMIT 1`, f.gmail.ID, "T-1")
	if strings.Contains(old, "thread_provider") {
		t.Errorf("expected the query without the extra term to miss thread_provider; plan:\n%s", old)
	}
}

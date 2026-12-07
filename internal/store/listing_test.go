package store

import (
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge"
)

// setSomething gives a field a value other than its zero value.
func setSomething(t *testing.T, v reflect.Value) {
	t.Helper()
	switch v.Kind() {
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(7)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		setSomething(t, s.Index(0))
		v.Set(s)
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		setSomething(t, p.Elem())
		v.Set(p)
	case reflect.Struct:
		if v.Type() == reflect.TypeFor[time.Time]() {
			v.Set(reflect.ValueOf(t0))
			return
		}
		setSomething(t, v.Field(0))
	default:
		t.Fatalf("setSomething: no value for a %s; teach the test this kind", v.Type())
	}
}

// Every field of a listing is part of its fingerprint: a field left out would let a change to it pass
// unrecorded.
func TestListingHashCoversEveryField(t *testing.T) {
	base, err := listingHash(bridge.ProviderGmail, me, "", bridge.Message{})
	if err != nil {
		t.Fatal(err)
	}
	typ := reflect.TypeFor[bridge.Message]()
	for i := range typ.NumField() {
		var m bridge.Message
		setSomething(t, reflect.ValueOf(&m).Elem().Field(i))
		got, err := listingHash(bridge.ProviderGmail, me, "", m)
		if err != nil {
			t.Fatal(err)
		}
		if got == base {
			t.Errorf("changing %s does not change the listing's fingerprint", typ.Field(i).Name)
		}
	}
	for name, h := range map[string][3]string{
		"provider":    {bridge.ProviderOutlook, me, ""},
		"account":     {bridge.ProviderGmail, meWork, ""},
		"client link": {bridge.ProviderGmail, me, "message://x"},
	} {
		if got, _ := listingHash(h[0], h[1], h[2], bridge.Message{}); got == base {
			t.Errorf("changing the %s does not change the listing's fingerprint", name)
		}
	}
}

// Moving the computer to another time zone does not make every listing look new.
func TestListingHashIgnoresTheTimeZone(t *testing.T) {
	m := mail("tz@example.org", "sam@northwind.example", "Time zones", 0)
	elsewhere := m
	zone := time.FixedZone("UTC-8", -8*60*60)
	elsewhere.Date, elsewhere.Received = m.Date.In(zone), m.Received.In(zone)
	a, _ := listingHash(bridge.ProviderGmail, me, "", m)
	b, _ := listingHash(bridge.ProviderGmail, me, "", elsewhere)
	if a != b {
		t.Error("the same moment in another time zone changed the listing's fingerprint")
	}
}

// changes is how many rows the writer has changed since it opened.
func changes(t *testing.T, d *DB) int64 {
	t.Helper()
	var n int64
	if err := d.rw.QueryRow(`SELECT total_changes()`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// A repeat sync of mail that has not changed writes nothing at all.
func TestUpsertMessagesWritesNothingForAnUnchangedPage(t *testing.T) {
	f := newFixture(t)
	msgs := page()
	msgs[1].Cc = []bridge.Address{{Name: "Lee", Email: "lee@fabrikam.example"}}
	msgs[1].InReplyTo, msgs[1].References = msgs[0].MessageID, []string{msgs[0].MessageID}
	if _, err := f.UpsertMessages(ctx, f.gmail.ID, msgs, links(msgs), t0); err != nil {
		t.Fatal(err)
	}
	before := changes(t, f.DB)
	got, err := f.UpsertMessages(ctx, f.gmail.ID, msgs, links(msgs), t0.Add(time.Hour))
	if err != nil || len(got) != len(msgs) {
		t.Fatalf("second UpsertMessages = %v, %v", got, err)
	}
	if after := changes(t, f.DB); after != before {
		t.Errorf("an unchanged page changed %d rows, want none", after-before)
	}
	for _, r := range got {
		if r.Created || r.ID == 0 {
			t.Errorf("unchanged message reported as %+v", r)
		}
	}
}

// Passing over unchanged mail leaves the index exactly as recording it again in full would.
func TestUnchangedListingMatchesRecordingInFull(t *testing.T) {
	quick, full := newFixture(t), newFixture(t)
	msgs := page()
	msgs[2].Cc = []bridge.Address{{Name: "Lee", Email: "lee@fabrikam.example"}}
	msgs[3].ListID, msgs[3].ListUnsubscribe = "news.example.org", "<https://example.org/unsub>"
	for _, f := range []fixture{quick, full} {
		if _, err := f.UpsertMessages(ctx, f.gmail.ID, msgs, links(msgs), t0); err != nil {
			t.Fatal(err)
		}
	}
	exec(t, full.DB, `UPDATE message SET listing_hash = ''`) // no fingerprints: every message is recorded in full
	for _, f := range []fixture{quick, full} {
		if _, err := f.UpsertMessages(ctx, f.gmail.ID, msgs, links(msgs), t0.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"message", "thread", "address", "message_recipient", "message_reference", "label", "message_label", "attachment", "message_fts"} {
		if a, b := dump(t, quick.DB, table), dump(t, full.DB, table); !slices.Equal(a, b) {
			t.Errorf("%s differs:\npassed over: %v\nin full:     %v", table, a, b)
		}
	}
}

// What changed in the mail client is recorded, and so is a row that something else changed since.
func TestUpsertMessagesRecordsWhatChanged(t *testing.T) {
	f := newFixture(t)
	m := mail("change@example.org", "sam@northwind.example", "Changing", 0)
	m.Labels = []string{"Before"}
	id := f.put(t, m)
	labels := func() []string {
		t.Helper()
		rows, err := f.Reader().Query(`SELECT l.name FROM message_label ml JOIN label l ON l.id = ml.label_id WHERE ml.message_id = ? ORDER BY l.name`, id)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		return out
	}

	m.Labels = []string{"After"} // only a label changed
	f.put(t, m)
	if got := labels(); !slices.Equal(got, []string{"After"}) {
		t.Errorf("labels = %v, want [After]", got)
	}

	// An older sully, or someone else, changed the row but not its fingerprint: the listing still wins.
	exec(t, f.DB, `UPDATE message SET seen = 1 WHERE id = ?`, id)
	f.put(t, m)
	if one[bool](t, f.DB, `SELECT seen FROM message WHERE id = ?`, id) {
		t.Error("the row's read mark must follow the listing again")
	}

	// sully filed it, and the client agrees it is in the month folder now.
	monthID := one[int64](t, f.DB, `SELECT id FROM folder WHERE client_ref = ?`, monthG)
	if err := f.MessageMoved(ctx, id, monthID, "ref-moved"); err != nil {
		t.Fatal(err)
	}
	f.put(t, m) // the old listing again, from the Inbox
	if got := one[string](t, f.DB, `SELECT f.client_ref FROM message m JOIN folder f ON f.id = m.folder_id WHERE m.id = ?`, id); got != inboxG {
		t.Errorf("folder = %s, want the Inbox the listing shows", got)
	}
}

// An index made before listing_hash existed gets the column when it is opened, and works as before.
func TestOpenAddsListingHashToAnOlderIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sully.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.rw.Exec(`ALTER TABLE message DROP COLUMN listing_hash`); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	d, err = Open(path)
	if err != nil {
		t.Fatalf("open an index without listing_hash: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if n := one[int](t, d, `SELECT count(*) FROM pragma_table_info('message') WHERE name = 'listing_hash'`); n != 1 {
		t.Fatal("listing_hash was not added")
	}
	if v := one[int](t, d, `PRAGMA user_version`); v != SchemaVersion {
		t.Errorf("user_version = %d, want %d: an older sully must still open the index", v, SchemaVersion)
	}
	a := mustAccount(t, d, bridge.Account{Ref: "g", Client: bridge.ClientAppleMail, Provider: bridge.ProviderGmail, Email: me})
	mustFolder(t, d, a.ID, bridge.Folder{AccountRef: "g", Ref: inboxG, Path: "INBOX", Role: bridge.RoleInbox})
	m := mail("old@example.org", "sam@northwind.example", "Older index", 0)
	for range 2 {
		if _, _, err := d.UpsertMessage(ctx, a.ID, m, "", t0); err != nil {
			t.Fatal(err)
		}
	}
	if h := one[string](t, d, `SELECT listing_hash FROM message`); h == "" {
		t.Error("the fingerprint was not filled in")
	}
}

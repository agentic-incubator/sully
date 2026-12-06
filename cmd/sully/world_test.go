package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
	"github.com/agentic-incubator/sully/internal/config"
	"github.com/agentic-incubator/sully/internal/store"
	"github.com/agentic-incubator/sully/tools/fakeosascript/fakemail"
)

// mail is one made-up message to deliver.
type mail struct {
	account  string // applemailtest.GmailAccount (the default) or applemailtest.OutlookAccount
	sent     bool   // in Sent rather than the Inbox
	from     string // default: a made-up sender
	fromName string // default: a made-up name
	to       []string
	subject  string
	received time.Time
	unread   bool
	flagged  bool
	body     string            // more text for the message, after the usual made-up line
	files    []string          // names of attached files
	headers  map[string]string // extra header lines, such as List-Unsubscribe
	absent   bool              // Mail has not downloaded the message: there is no file to read its text from
	thread   int64             // the conversation it belongs to, as Mail numbers them
}

// deliver puts a message into the made-up Mail: into the folder's index, as Mail's own sync would,
// and into what scripting shows. It returns the message's number.
func (w *world) deliver(m mail) int64 {
	w.t.Helper()
	if m.account == "" {
		m.account = applemailtest.GmailAccount
	}
	msg := applemailtest.Message{
		Account: m.account, From: m.from, FromName: m.fromName, To: m.to,
		Subject: subjectSentinel + " " + m.subject, Date: m.received.Add(-30 * time.Second), Received: m.received,
		Read: !m.unread, Flagged: m.flagged, Body: "Hello,\r\n" + bodySentinel + " made-up text.\r\n",
		Attachments: m.files, Headers: m.headers, NoFile: m.absent, Thread: m.thread,
	}
	if m.body != "" {
		msg.Body += m.body + "\r\n"
	}
	if msg.From == "" {
		msg.From = senderSentinel + "@fabrikam.example"
	}
	if msg.FromName == "" {
		msg.FromName = "Sam " + senderSentinel
	}
	shown := ""
	switch {
	case m.account == applemailtest.GmailAccount && m.sent:
		msg.Mailbox, shown = "[Gmail]/Sent Mail", "[Gmail]/Sent Mail"
	case m.account == applemailtest.GmailAccount:
		msg.Labels, shown = []string{"INBOX"}, "INBOX"
	case m.sent:
		msg.Mailbox, shown = "Sent Items", "Sent Items"
	default:
		msg.Mailbox, shown = "Inbox", "Inbox"
	}
	id := w.md.AddMessage(msg)
	w.shown[id], w.labeled[id] = shown, len(msg.Labels) > 0

	state := w.mailApp()
	state.Messages = append(state.Messages, fakemail.Message{ID: id, Account: m.account, Mailbox: shown, Content: msg.Body})
	w.save(state)
	return id
}

func (w *world) save(state *fakemail.State) {
	w.t.Helper()
	if err := state.Save(w.state); err != nil {
		w.t.Fatal(err)
	}
}

// index opens sully's index to look at it.
func (w *world) index() *store.DB {
	w.t.Helper()
	db, err := store.OpenReadOnly(w.db)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = db.Close() })
	return db
}

// filingSince reads the line between old mail and new from sully's index.
func (w *world) filingSince() string {
	w.t.Helper()
	value, err := w.index().Meta(context.Background(), store.MetaFilingSince)
	if err != nil {
		w.t.Fatal(err)
	}
	return value
}

// object runs a --json command and returns its output, which must be one JSON object and nothing else.
func (w *world) object(wantCode int, args ...string) map[string]any {
	w.t.Helper()
	res := w.sully(args...)
	if res.code != wantCode {
		w.t.Fatalf("sully %s: exit %d, want %d\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), res.code, wantCode, res.stdout, res.stderr)
	}
	return w.parse(strings.Join(args, " "), res.stdout)
}

func (w *world) parse(what, stdout string) map[string]any {
	w.t.Helper()
	var v map[string]any
	dec := json.NewDecoder(strings.NewReader(stdout))
	if err := dec.Decode(&v); err != nil {
		w.t.Fatalf("sully %s: standard output is not a JSON object: %v\n%s", what, err, stdout)
	}
	if dec.More() {
		w.t.Fatalf("sully %s: standard output holds more than one JSON value:\n%s", what, stdout)
	}
	if v == nil {
		w.t.Fatalf("sully %s printed null, want an object", what)
	}
	return v
}

// path digs a value out of parsed JSON: path(v, "plan", "accounts", 0, "email").
func path(t *testing.T, v any, keys ...any) any {
	t.Helper()
	for _, key := range keys {
		switch k := key.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				t.Fatalf("at %v: %v is not an object", key, v)
			}
			next, ok := m[k]
			if !ok {
				t.Fatalf("there is no key %q in %v", k, m)
			}
			v = next
		case int:
			list, ok := v.([]any)
			if !ok || k >= len(list) {
				t.Fatalf("at %v: %v is not a list that long", key, v)
			}
			v = list[k]
		}
	}
	return v
}

// setting reads one setting from the settings file, as text.
func (w *world) setting(key string) string {
	w.t.Helper()
	cfg, err := config.LoadFile(w.config)
	if err != nil {
		w.t.Fatal(err)
	}
	value, err := cfg.Get(key)
	if err != nil {
		w.t.Fatal(err)
	}
	return value
}

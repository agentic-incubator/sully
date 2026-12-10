package applemail

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/applemail/applemailtest"
	"github.com/agentic-incubator/sully/internal/filer"
	"github.com/agentic-incubator/sully/internal/store"
)

// archiveFixture is a made-up Gmail account with one message sully filed into 2026/12 that Gmail
// still shows in the Inbox, and one other Inbox message that must be left alone.
type archiveFixture struct {
	*fixture
	filed, other int64
	ref          bridge.MessageRef
}

func newArchiveFixture(t *testing.T, fill func(md *applemailtest.MailDir)) archiveFixture {
	t.Helper()
	var a archiveFixture
	a.fixture = realFixture(t, applemailtest.VariantMacOS26, func(md *applemailtest.MailDir) {
		a.filed = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX", "2026/12"}, MessageID: "filed-1@mail.example.com", Subject: "Your order has shipped"})
		a.other = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, MessageID: "keep-1@mail.example.com", Subject: "Lunch on Friday?"})
		if fill != nil {
			fill(md)
		}
	})
	a.ref = bridge.MessageRef{AccountRef: gmail, FolderRef: a.md.MailboxURL(gmail, "INBOX"), Ref: itoa(a.filed), MessageID: "filed-1@mail.example.com"}
	return a
}

func (a archiveFixture) inInboxWithLabel(t *testing.T) bool {
	t.Helper()
	ok, err := a.b.InboxWithLabel(ctx, a.ref, "2026/12")
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func (a archiveFixture) otherInInbox(t *testing.T) bool {
	t.Helper()
	ref := a.ref
	ref.Ref, ref.MessageID = itoa(a.other), "keep-1@mail.example.com"
	f, err := a.b.lookArchive(ctx, ref, "2026/12")
	if err != nil {
		t.Fatal(err)
	}
	return f.inInbox > 0
}

func TestArchiveTakesOneGmailMessageOutOfTheInbox(t *testing.T) {
	a := newArchiveFixture(t, nil)
	if !a.inInboxWithLabel(t) {
		t.Fatal("the filed message should start in the Inbox with its month label")
	}
	if err := a.b.Archive(ctx, a.ref, "2026/12"); err != nil {
		t.Fatal(err)
	}
	if a.inInboxWithLabel(t) {
		t.Error("the message is still in the Inbox")
	}
	look, err := a.b.lookArchive(ctx, a.ref, "2026/12")
	if err != nil || !look.labelled {
		t.Errorf("the month label must stay: %+v %v", look, err)
	}
	if !a.otherInInbox(t) {
		t.Error("the other message left the Inbox")
	}
	calls := a.runner.state.CallsOf(scripts.Archive)
	if len(calls) != 1 || !strings.Contains(string(calls[0].Arg), `"messageId":"filed-1@mail.example.com"`) {
		t.Errorf("archive runs: %+v", calls)
	}

	// Asked again, there is nothing left to do and Mail is not asked.
	err = a.b.Archive(ctx, a.ref, "2026/12")
	if !errors.Is(err, bridge.ErrNotFound) || a.runner.calls(scripts.Archive) != 1 {
		t.Errorf("asked again: %v, %d runs", err, a.runner.calls(scripts.Archive))
	}
}

func TestArchiveLeavesAloneWhatItShould(t *testing.T) {
	t.Run("not Gmail", func(t *testing.T) {
		var id int64
		a := newArchiveFixture(t, func(md *applemailtest.MailDir) {
			id = md.AddMessage(applemailtest.Message{Account: outlook, Mailbox: "Inbox", MessageID: "ex-1@contoso.example", Subject: "Hi"})
		})
		ref := outlookRef(a.md, id, "ex-1@contoso.example")
		if err := a.b.Archive(ctx, ref, "2026/12"); !errors.Is(err, bridge.ErrRefused) {
			t.Errorf("an Outlook message: %v", err)
		}
		if _, err := a.b.InboxWithLabel(ctx, ref, "2026/12"); !errors.Is(err, bridge.ErrRefused) {
			t.Errorf("an Outlook message: %v", err)
		}
	})
	t.Run("no month label", func(t *testing.T) {
		a := newArchiveFixture(t, nil)
		ref := a.ref
		ref.Ref, ref.MessageID = itoa(a.other), "keep-1@mail.example.com"
		if err := a.b.Archive(ctx, ref, "2026/12"); !errors.Is(err, bridge.ErrNotFound) {
			t.Errorf("a message without the label: %v", err)
		}
	})
	t.Run("not a month folder", func(t *testing.T) {
		a := newArchiveFixture(t, nil)
		if err := a.b.Archive(ctx, a.ref, "[Gmail]/Trash"); !errors.Is(err, bridge.ErrRefused) {
			t.Errorf("a label that is not a month folder: %v", err)
		}
	})
	t.Run("no Message-ID", func(t *testing.T) {
		a := newArchiveFixture(t, nil)
		ref := a.ref
		ref.MessageID = ""
		if err := a.b.Archive(ctx, ref, "2026/12"); !errors.Is(err, bridge.ErrRefused) {
			t.Errorf("no Message-ID: %v", err)
		}
	})
	t.Run("also in another account's Inbox", func(t *testing.T) {
		a := newArchiveFixture(t, func(md *applemailtest.MailDir) {
			md.AddMessage(applemailtest.Message{Account: outlook, Mailbox: "Inbox", MessageID: "filed-1@mail.example.com", Subject: "Your order has shipped"})
		})
		if err := a.b.Archive(ctx, a.ref, "2026/12"); !errors.Is(err, bridge.ErrRefused) || !strings.Contains(err.Error(), "another account") {
			t.Errorf("a copy in another account's Inbox: %v", err)
		}
	})
	t.Run("no subject", func(t *testing.T) {
		var id int64
		a := newArchiveFixture(t, func(md *applemailtest.MailDir) {
			id = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX", "2026/12"}, MessageID: "nosubject@mail.example.com"})
		})
		ref := a.ref
		ref.Ref, ref.MessageID = itoa(id), "nosubject@mail.example.com"
		if err := a.b.Archive(ctx, ref, "2026/12"); !errors.Is(err, bridge.ErrRefused) {
			t.Errorf("no subject: %v", err)
		}
		if !a.otherInInbox(t) {
			t.Error("something left the Inbox")
		}
	})
}

func TestArchivePermissionsAreNamed(t *testing.T) {
	for code, want := range map[string]error{"NEEDS_ACCESSIBILITY": ErrNeedsAccessibility, "NEEDS_AUTOMATION": ErrNeedsAutomation} {
		t.Run(code, func(t *testing.T) {
			a := newArchiveFixture(t, nil)
			a.runner.state.ArchiveFail = code
			err := a.b.Archive(ctx, a.ref, "2026/12")
			if !errors.Is(err, want) || !errors.Is(err, bridge.ErrPermission) {
				t.Fatalf("%s: %v", code, err)
			}
			if !strings.Contains(err.Error(), "System Settings > Privacy & Security") {
				t.Errorf("the words should say where to fix it: %v", err)
			}
			if !a.inInboxWithLabel(t) {
				t.Error("nothing should have changed")
			}

			a.runner.state.ArchiveCheckFail = code
			if err := a.b.ArchiveAccess(ctx); !errors.Is(err, want) {
				t.Errorf("the check: %v", err)
			}
		})
	}
}

func TestArchiveAccess(t *testing.T) {
	a := newArchiveFixture(t, nil)
	if err := a.b.ArchiveAccess(ctx); err != nil {
		t.Fatal(err)
	}
	a.runner.state.ArchiveNoMenu = true
	if err := a.b.ArchiveAccess(ctx); err == nil {
		t.Error("no Archive menu item should be reported")
	}
	a.runner.state.Running = false
	if err := a.b.ArchiveAccess(ctx); !errors.Is(err, bridge.ErrClientNotRunning) {
		t.Errorf("Mail closed: %v", err)
	}
	if a.runner.calls(scripts.Archive) != 0 {
		t.Error("the check ran the archive script")
	}
}

// Anything after the click that is not exactly "this message left the Inbox, nothing else did" is
// ErrUnexpected, which stops the archive pass.
func TestArchiveSurprisesStop(t *testing.T) {
	cases := []struct {
		name string
		set  func(a archiveFixture)
		want string
	}{
		{"the click did nothing", func(a archiveFixture) { a.runner.state.ArchiveDoesNothing = true }, "still in the Inbox"},
		{"another message left too", func(a archiveFixture) { a.runner.state.ArchiveAlsoTakes = "keep-1@mail.example.com" }, "another message left an Inbox"},
		{"the label went too", func(a archiveFixture) { a.runner.state.ArchiveDropsLabels = true }, "lost the label"},
		{"the wrong window", func(a archiveFixture) { a.runner.state.ArchiveFail = "WRONG_WINDOW" }, "did not click Archive"},
		{"the menu item is greyed out", func(a archiveFixture) { a.runner.state.ArchiveFail = "ARCHIVE_DISABLED" }, "greyed out"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := newArchiveFixture(t, nil)
			c.set(a)
			err := a.b.Archive(ctx, a.ref, "2026/12")
			if !errors.Is(err, bridge.ErrUnexpected) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("got %v, want ErrUnexpected saying %q", err, c.want)
			}
			if strings.Contains(err.Error(), "Your order") || strings.Contains(err.Error(), "Lunch") {
				t.Errorf("the error carries a subject: %v", err)
			}
		})
	}
}

// The scripts reach osascript in the right language.
func TestArchiveScriptLanguage(t *testing.T) {
	if scripts.LanguageOf(scripts.MustSource(scripts.Archive)) != scripts.AppleScript ||
		scripts.LanguageOf(scripts.MustSource(scripts.ArchiveCheck)) != scripts.AppleScript ||
		scripts.LanguageOf(scripts.MustSource(scripts.Move)) != scripts.JavaScript {
		t.Error("the language of a script is read from its first line")
	}
}

// TestArchiveThroughTheStandIn goes the whole way: the archive script reaches the stand-in for
// osascript as AppleScript, and the made-up Mail takes the Inbox label off.
func TestArchiveThroughTheStandIn(t *testing.T) {
	b, md, statePath := execFixture(t, 30*time.Second, func(md *applemailtest.MailDir) {
		md.AddMessage(applemailtest.Message{Labels: []string{"INBOX", "2026/12"}, MessageID: "filed-2@mail.example.com", Subject: "Receipt"})
	})
	b.sleep = func(context.Context, time.Duration) error { return nil }
	ref := bridge.MessageRef{AccountRef: gmail, FolderRef: md.MailboxURL(gmail, "INBOX"), MessageID: "filed-2@mail.example.com"}
	if err := b.ArchiveAccess(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.Archive(ctx, ref, "2026/12"); err != nil {
		t.Fatal(err)
	}
	if in, err := b.InboxWithLabel(ctx, ref, "2026/12"); err != nil || in {
		t.Errorf("still in the Inbox: %v %v", in, err)
	}
	if n := len(applemailtest.ReadState(t, statePath).CallsOf(scripts.Archive)); n != 1 {
		t.Errorf("%d archive runs", n)
	}
}

// TestLabelledReasonIsRecognised pins the words of a Gmail filing that only labelled to what the
// archive pass looks for in the filing log: change one and this fails.
func TestLabelledReasonIsRecognised(t *testing.T) {
	err := error(&labelledError{source: "INBOX", destination: "2026/12"})
	entry := store.FilingEntry{FromFolder: "INBOX", ToFolder: "2026/12", Error: filer.CantMoveReason(err)}
	if !filer.LabelledInInbox(entry) {
		t.Errorf("the archive pass would not find this entry: %q", entry.Error)
	}
	back := store.FilingEntry{FromFolder: "2026/12", ToFolder: "INBOX", Error: filer.CantMoveReason(&labelledError{source: "2026/12", destination: "INBOX"})}
	if filer.LabelledInInbox(back) {
		t.Errorf("an undo that only labelled must not be archived: %q", back.Error)
	}
}

func TestArchiveBulkInboxWithLabelsAndRowID(t *testing.T) {
	var second, outlookID int64
	a := newArchiveFixture(t, func(md *applemailtest.MailDir) {
		second = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX", "2026/12"}, MessageID: "filed-2@mail.example.com", Subject: "Second"})
		outlookID = md.AddMessage(applemailtest.Message{Account: outlook, Mailbox: "Inbox", MessageID: "ex-1@contoso.example", Subject: "Hi"})
	})
	checks := []bridge.InboxCheck{
		{Ref: a.ref, Label: "2026/12"}, // exact rowid hit
		{Ref: bridge.MessageRef{AccountRef: gmail, Ref: "999999", MessageID: "filed-2@mail.example.com"}, Label: "2026/12"},     // stale rowid -> Message-ID fallback
		{Ref: bridge.MessageRef{AccountRef: gmail, Ref: itoa(a.other), MessageID: "keep-1@mail.example.com"}, Label: "2026/12"}, // missing label
		{Ref: outlookRef(a.md, outlookID, "ex-1@contoso.example"), Label: "2026/12"},                                            // non-Gmail -> false
		{Ref: a.ref, Label: "[Gmail]/Trash"}, // invalid folder -> false
	}
	got, err := a.b.InboxWithLabels(ctx, checks)
	if err != nil {
		t.Fatal(err)
	}
	want := []bool{true, true, false, false, false}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("check[%d] = %v, want %v (second=%d)", i, got[i], want[i], second)
		}
	}
	// Archive sends the exact Envelope Index rowId for O(1) lookup in AppleScript.
	if err := a.b.Archive(ctx, a.ref, "2026/12"); err != nil {
		t.Fatal(err)
	}
	calls := a.runner.state.CallsOf(scripts.Archive)
	wantRow := `"rowId":` + itoa(a.filed)
	if len(calls) != 1 || !strings.Contains(string(calls[0].Arg), wantRow) {
		t.Errorf("archive call should pass %s, got %+v", wantRow, calls)
	}
}

func TestArchiveBatchTakesMultipleMessagesInOneClick(t *testing.T) {
	var id2, id3 int64
	a := newArchiveFixture(t, func(md *applemailtest.MailDir) {
		id2 = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX", "2026/12"}, MessageID: "filed-2@mail.example.com", Subject: "Second"})
		id3 = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX", "2026/12"}, MessageID: "filed-3@mail.example.com", Subject: "Third"})
	})
	items := []bridge.InboxCheck{
		{Ref: a.ref, Label: "2026/12"},
		{Ref: bridge.MessageRef{AccountRef: gmail, Ref: itoa(id2), MessageID: "filed-2@mail.example.com"}, Label: "2026/12"},
		{Ref: bridge.MessageRef{AccountRef: gmail, Ref: itoa(id3), MessageID: "filed-3@mail.example.com"}, Label: "2026/12"},
	}
	res, err := a.b.ArchiveBatch(ctx, items)
	if err != nil {
		t.Fatalf("ArchiveBatch: %v", err)
	}
	for i, itemErr := range res.ItemErrs {
		if itemErr != nil {
			t.Errorf("item[%d] err = %v, want nil", i, itemErr)
		}
	}
	if n := a.runner.calls(scripts.ArchiveBatch); n != 1 {
		t.Errorf("ArchiveBatch script calls = %d, want 1", n)
	}
	if n := a.runner.calls(scripts.Archive); n != 0 {
		t.Errorf("single Archive script calls = %d, want 0", n)
	}
	for i, it := range items {
		in, err := a.b.InboxWithLabel(ctx, it.Ref, "2026/12")
		if err != nil || in {
			t.Errorf("item[%d] still in Inbox: %v %v", i, in, err)
		}
		look, err := a.b.lookArchive(ctx, it.Ref, "2026/12")
		if err != nil || !look.labelled {
			t.Errorf("item[%d] lost month label: %+v %v", i, look, err)
		}
	}
	if !a.otherInInbox(t) {
		t.Error("the other Inbox message left the Inbox")
	}
}

func TestArchiveBatchConversationGuardExcludesPartialThread(t *testing.T) {
	var id2, threadedFiled int64
	a := newArchiveFixture(t, func(md *applemailtest.MailDir) {
		id2 = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX", "2026/12"}, MessageID: "filed-2@mail.example.com", Subject: "Second", Thread: 101})
		threadedFiled = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX", "2026/12"}, MessageID: "thread-filed@mail.example.com", Subject: "Shared thread", Thread: 777})
		// Non-batch sibling in the same Inbox conversation.
		md.AddMessage(applemailtest.Message{Labels: []string{"INBOX"}, MessageID: "thread-sibling@mail.example.com", Subject: "Re: Shared thread", Thread: 777})
	})
	items := []bridge.InboxCheck{
		{Ref: a.ref, Label: "2026/12"},
		{Ref: bridge.MessageRef{AccountRef: gmail, Ref: itoa(id2), MessageID: "filed-2@mail.example.com"}, Label: "2026/12"},
		{Ref: bridge.MessageRef{AccountRef: gmail, Ref: itoa(threadedFiled), MessageID: "thread-filed@mail.example.com"}, Label: "2026/12"},
	}
	res, err := a.b.ArchiveBatch(ctx, items)
	if err != nil {
		t.Fatalf("ArchiveBatch: %v", err)
	}
	if res.ItemErrs[0] != nil || res.ItemErrs[1] != nil {
		t.Errorf("unthreaded items should archive in batch: %v", res.ItemErrs)
	}
	if !errors.Is(res.ItemErrs[2], bridge.ErrBatchFallback) {
		t.Errorf("partial-thread item err = %v, want ErrBatchFallback", res.ItemErrs[2])
	}
	// The partial-thread message must still be in Inbox, untouched by the batch click.
	in, err := a.b.InboxWithLabel(ctx, items[2].Ref, "2026/12")
	if err != nil || !in {
		t.Errorf("partial-thread message should still be in Inbox: %v %v", in, err)
	}
}

func TestArchiveBatchFallsBackSafely(t *testing.T) {
	for _, code := range []string{"SELECTION_MISMATCH", "NO_ARCHIVE_VIEWER", "ARCHIVE_DISABLED"} {
		t.Run(code, func(t *testing.T) {
			var id2 int64
			a := newArchiveFixture(t, func(md *applemailtest.MailDir) {
				id2 = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX", "2026/12"}, MessageID: "filed-2@mail.example.com", Subject: "Second"})
			})
			a.runner.state.ArchiveBatchFail = code
			items := []bridge.InboxCheck{
				{Ref: a.ref, Label: "2026/12"},
				{Ref: bridge.MessageRef{AccountRef: gmail, Ref: itoa(id2), MessageID: "filed-2@mail.example.com"}, Label: "2026/12"},
			}
			res, err := a.b.ArchiveBatch(ctx, items)
			if err != nil {
				t.Fatalf("%s: unexpected fatal error: %v", code, err)
			}
			for i, itemErr := range res.ItemErrs {
				if !errors.Is(itemErr, bridge.ErrBatchFallback) {
					t.Errorf("%s: item[%d] = %v, want ErrBatchFallback", code, i, itemErr)
				}
			}
			if !a.inInboxWithLabel(t) {
				t.Errorf("%s: nothing should have moved", code)
			}
		})
	}
}

func TestArchiveBatchSurprisesStop(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(a archiveFixture)
		want string
	}{
		{"another message left too", func(a archiveFixture) { a.runner.state.ArchiveAlsoTakes = "keep-1@mail.example.com" }, "another message left an Inbox"},
		{"a label was dropped", func(a archiveFixture) { a.runner.state.ArchiveDropsLabels = true }, "lost the label"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var id2 int64
			a := newArchiveFixture(t, func(md *applemailtest.MailDir) {
				id2 = md.AddMessage(applemailtest.Message{Labels: []string{"INBOX", "2026/12"}, MessageID: "filed-2@mail.example.com", Subject: "Second"})
			})
			tc.set(a)
			items := []bridge.InboxCheck{
				{Ref: a.ref, Label: "2026/12"},
				{Ref: bridge.MessageRef{AccountRef: gmail, Ref: itoa(id2), MessageID: "filed-2@mail.example.com"}, Label: "2026/12"},
			}
			_, err := a.b.ArchiveBatch(ctx, items)
			if !errors.Is(err, bridge.ErrUnexpected) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want ErrUnexpected containing %q", err, tc.want)
			}
		})
	}
}

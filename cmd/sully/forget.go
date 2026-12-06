package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/agentic-incubator/sully/internal/store"
)

var forgetCommand = command{
	name: "forget",
	usage: []usageLine{
		{"forget --sender X | --folder F | --all [--yes] [--json]", "empty sully's index of some mail (the mail itself stays)"},
	},
	notes: "This only empties sully's own index. It never deletes, moves or changes a message in your mail app.\n\n" +
		"  --sender X   mail from one address (dana@example.com) or a whole domain (*@example.com)\n" +
		"  --folder F   mail in one folder, for example 2026/12\n" +
		"  --all        everything; your accounts and settings stay, and `sully sync` reads the mail again\n" +
		"  --yes        do not ask (for scripts)\n\n" +
		"With the mail, sully forgets its record of having filed it, what it read out of receipts, and what\n" +
		"it prepared for search. So `sully unfile` can no longer move that mail back.\n\n" +
		"Mail you moved back to the Inbox earlier stays where you put it, also after sully reads it anew:\n" +
		"sully keeps one scrambled mark per such mail, from which nothing about the mail can be read. The one\n" +
		"exception is mail without a Message-ID (rare): sully cannot tell it apart again, so it may be filed\n" +
		"again. Forgetting does not change which mail counts as the backlog.\n",
	run: runForget,
}

// forgetView is `sully forget --json`.
type forgetView struct {
	Forgotten int64 `json:"forgotten"` // messages deleted from sully's index
	NeedsYes  bool  `json:"needs_yes"` // true: nothing was deleted because nobody said yes
}

func runForget(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	sender := fs.String("sender", "", "")
	folder := fs.String("folder", "", "")
	all := fs.Bool("all", false, "")
	yes := fs.Bool("yes", false, "")
	asJSON := fs.Bool("json", false, "")
	if err := noWords(a.parse(fs, args)); err != nil {
		return err
	}
	filter := store.ForgetFilter{Sender: strings.TrimSpace(*sender), Folder: strings.TrimSpace(*folder), All: *all}
	given, question := 0, ""
	if filter.Sender != "" {
		given++
		question = fmt.Sprintf("Forget what sully knows about mail from %s?", filter.Sender)
	}
	if filter.Folder != "" {
		given++
		question = fmt.Sprintf("Forget what sully knows about the mail in the folder %s?", filter.Folder)
	}
	if filter.All {
		given++
		question = "Forget everything sully knows about your mail?"
	}
	switch {
	case given == 0:
		return usagef("say what to forget: --sender X, --folder F, or --all")
	case given > 1:
		return usagef("give one of --sender, --folder and --all, not several")
	}
	db, err := a.existingIndex()
	if errors.Is(err, errNoIndex) {
		if *asJSON {
			return a.printJSON(forgetView{})
		}
		a.out("sully's index is empty, so there is nothing to forget.\n")
		return nil
	}
	if err != nil {
		return err
	}
	// The question says what forgetting costs, not only what it spares: with the mail sully forgets
	// its record of having filed it. What the person moved back stays held back all the same: the
	// index keeps a keyed hash for it (store/heldback.go), except for mail without a Message-ID.
	answer, err := a.mayProceed(ctx, *yes, question+" Your mail itself is not touched. "+
		"But sully also forgets what it filed: `sully unfile` can no longer move that mail back. Mail you moved back to the Inbox stays there.")
	if err != nil {
		return err
	}
	if answer != goAhead {
		if *asJSON {
			if err := a.printJSON(forgetView{NeedsYes: true}); err != nil {
				return err
			}
		}
		if answer == unattended {
			a.errf("%s\n", needsYes)
			return errReported
		}
		a.errf("Nothing was forgotten.\n")
		return nil
	}

	n, err := db.Forget(ctx, filter)
	if err != nil && !errors.Is(err, store.ErrLogNotCleared) {
		return fmt.Errorf("could not forget: %w", err)
	}
	if *asJSON {
		if jsonErr := a.printJSON(forgetView{Forgotten: n}); jsonErr != nil {
			return jsonErr
		}
	} else {
		a.out("Forgot %s. Your mail itself is untouched.\n", count(int(n), "message"))
		if filter.All {
			a.out("`sully sync` reads your mail into the index again.\n")
		}
	}
	return err // nil, or the note that the index's log file could not be emptied yet
}

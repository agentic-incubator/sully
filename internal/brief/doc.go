// Package brief writes the mail brief: a short text that says what needs the person, written by a
// model from the window's mail and checked by Go before anyone reads it.
//
// One brief is made in six steps, and Run does them in order:
//
//	recipe.FromConfig   which sections, in which order, with which options
//	Collect             the window's metadata, and the text of the mail that matters, in memory
//	Writer.Write        the model writes the sections; Go adds the title, the counts and the folds
//	guard.Apply         links that were not in the mail are removed; Heads-up is written by Go
//	render.Page         the HTML page
//	deliver.All         Markdown, HTML, Obsidian, Notion
//
// What keeps this safe:
//
//   - The model gets no tools. The Writer asks an engine for plain writing and nothing else, so a mail
//     that tries to give the model orders can change words in a brief and nothing more.
//   - Mail is data. Every message text goes to the model inside a fence (agent.Fence), and mail that
//     reads like instructions to an AI is listed under Heads-up whatever the model wrote.
//   - Message text stays in memory. It is read from the mail program's own copy into a Bundle, which
//     cannot be written to a file, a log or JSON. Only the finished brief is saved.
//   - Go writes what must be right: the title, the counts, the links, the folds, the line about filing.
//     The model writes short references like [open](#m12); Go turns them into the real links.
//
// The pure functions Due and WindowFor decide when a scheduled brief is written and what span of time
// it covers. A brief is noted in the index only once it has reached a place the person can read it,
// so a brief that could not be delivered is written again, over the same mail, the next time.
//
// A preview (Options.Preview, or Preview) is written from a made-up mailbox that ships inside the
// program, fixtures/mailbox.json. It reads nothing of the person's and notes nothing.
//
// Adapted from willy's brief package (MIT, same owner): the writer, the split into several calls for a
// model with a small context, and the idea of checking a model's text in Go.
package brief

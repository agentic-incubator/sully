package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"unicode"
)

var openCommand = command{
	name: "open",
	usage: []usageLine{
		{"open <id> [--web] [--print] [--json]", "open one message in your mail app"},
	},
	notes: "<id> is the number `sully find` shows under each message. sully looks the message up in its index\n" +
		"and asks your computer to open it: in your mail app, or in the browser with --web (Gmail and\n" +
		"Outlook on the web). The message is only shown. Nothing about it is changed.\n\n" +
		"  --web     open it in the browser instead of the mail app\n" +
		"  --print   print the link and open nothing\n\n" +
		"sully opens three kinds of link and no other: message: and mid: links, which open a mail app, and\n" +
		"https: links. A link of any other kind is refused.\n",
	run: runOpen,
}

// openView is `sully open --json`.
type openView struct {
	ID     int64  `json:"id"`
	Link   string `json:"link"`
	Opened bool   `json:"opened"` // false with --print: the link was only printed
}

// launch asks the computer to open a link with the program that handles it. It is a variable so that no
// test ever opens a mail app or a browser.
var launch = func(ctx context.Context, program, link string) error {
	out, err := exec.CommandContext(ctx, program, link).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s could not open the link: %w (%s)", program, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// opener names the program that opens a link on this kind of computer.
//
// UNVERIFIED: that xdg-open hands a mid: link to Thunderbird on Linux was not tried on a Linux desktop.
func opener(goos string) (string, error) {
	switch goos {
	case "darwin":
		return "open", nil
	case "linux":
		return "xdg-open", nil
	}
	return "", fmt.Errorf("sully can't open links on this kind of computer (%s). `sully open <id> --print` prints the link instead", goos)
}

func runOpen(ctx context.Context, a *app, args []string) error {
	fs := a.flags()
	web := fs.Bool("web", false, "")
	printOnly := fs.Bool("print", false, "")
	asJSON := fs.Bool("json", false, "")
	words, err := a.parse(fs, args)
	if err != nil {
		return err
	}
	if len(words) != 1 {
		return usagef("say which message: its number, as `sully find` shows it")
	}
	id, err := messageNumber(words[0])
	if err != nil {
		return err
	}
	l, err := a.lookup()
	if err != nil {
		return err
	}
	m, err := l.q.Message(ctx, id)
	if err != nil {
		return lookupProblem(err)
	}
	link := m.ClientLink
	if *web {
		link = m.WebLink
	}
	switch {
	case link == "" && *web:
		return errors.New("sully has no link that opens this message in the browser. Leave out --web to open it in your mail app")
	case link == "":
		return errors.New("sully has no link that opens this message in your mail app. Try `sully open " + words[0] + " --web`")
	}
	if err := safeLink(link); err != nil {
		return err
	}
	view := openView{ID: id, Link: link}
	if !*printOnly {
		program, err := opener(runtime.GOOS)
		if err != nil {
			return err
		}
		if err := launch(ctx, program, link); err != nil {
			return err
		}
		view.Opened = true
	}
	switch {
	case *asJSON:
		return a.printJSON(view)
	case *printOnly:
		a.out("%s\n", link)
	case *web:
		a.out("Opened message %d in your browser.\n", id)
	default:
		a.out("Opened message %d in your mail app.\n", id)
	}
	return nil
}

// safeLink refuses every link that is not a message: or mid: link (they open a mail app) or an https:
// link. A link in the index is built by sully from what the mail app said, never from the text of a
// message; this check is the second lock, so that even a spoiled index cannot make sully start a
// program or open a file.
func safeLink(link string) error {
	refused := func(why string) error {
		return fmt.Errorf("sully will not open this link: %s. It only opens message: and mid: links and https: links", why)
	}
	for _, r := range link {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return refused("it holds a space or a control character")
		}
	}
	// The kind of link is read by hand: Mail's own links hold a Message-ID between %3c and %3e right
	// after message://, which Go's URL parser does not accept as an address.
	kind, rest, found := strings.Cut(link, ":")
	if !found || kind == "" {
		return refused("it does not say what kind of link it is")
	}
	switch strings.ToLower(kind) {
	case "message", "mid":
		if strings.Trim(rest, "/") == "" {
			return refused("it names no message")
		}
		return nil
	case "https":
		u, err := url.Parse(link)
		if err != nil || u.Host == "" || u.User != nil {
			return refused("it names no website, or carries a name to sign in with")
		}
		return nil
	}
	for _, r := range kind {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("+-.", r) {
			return refused("it does not say what kind of link it is")
		}
	}
	return refused(fmt.Sprintf("it is a %s: link", strings.ToLower(kind)))
}

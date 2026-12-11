package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
)

// Every name, address and subject in these tests is made up. The agent on the other end is this test,
// talking to `sully mcp` through two pipes the way an agent talks to it through stdin and stdout.

type mcpClient struct {
	t      *testing.T
	w      *world
	in     *io.PipeWriter
	out    *bufio.Reader
	stderr bytes.Buffer // read only after the server has stopped
	done   chan int
	next   int
	before string // the made-up Mail folder when the server started
}

// startMCP runs `sully mcp` in this process with pipes for its input and output.
func (w *world) startMCP() *mcpClient {
	w.t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	w.ran = append(w.ran, "mcp")
	c := &mcpClient{t: w.t, w: w, in: inW, out: bufio.NewReaderSize(outR, 1<<20), done: make(chan int, 1), before: w.mailFolder()}
	go func() {
		code := run(context.Background(), []string{"--config", w.config, "--db", w.db, "mcp"}, inR, outW, &c.stderr)
		_ = outW.Close()
		c.done <- code
	}()
	w.t.Cleanup(func() { _ = inW.Close(); _ = outR.Close() })
	return c
}

// request sends one request and returns the reply, which must be one line of JSON-RPC with the same id.
func (c *mcpClient) request(method, params string) map[string]any {
	c.t.Helper()
	c.next++
	line := fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":%q,"params":%s}`, c.next, method, params)
	type read struct {
		line string
		err  error
	}
	got := make(chan read, 1)
	go func() {
		reply, err := c.out.ReadString('\n')
		got <- read{reply, err}
	}()
	if _, err := io.WriteString(c.in, line+"\n"); err != nil {
		c.t.Fatalf("writing to sully mcp: %v (it said: %s)", err, c.stderr.String())
	}
	select {
	case r := <-got:
		if r.err != nil {
			c.t.Fatalf("sully mcp gave no reply to %s: %v", method, r.err)
		}
		var v map[string]any
		if err := json.Unmarshal([]byte(r.line), &v); err != nil {
			c.t.Fatalf("sully mcp wrote something that is not a protocol message: %v\n%s", err, r.line)
		}
		if v["jsonrpc"] != "2.0" || v["id"] != float64(c.next) {
			c.t.Fatalf("the reply to request %d is %s", c.next, r.line)
		}
		return v
	case <-time.After(20 * time.Second):
		c.t.Fatalf("sully mcp did not answer %s", method)
		return nil
	}
}

// call runs one tool and returns the text of its result and whether the tool reported an error.
func (c *mcpClient) call(tool, args string) (text string, isError bool) {
	c.t.Helper()
	v := c.request("tools/call", fmt.Sprintf(`{"name":%q,"arguments":%s}`, tool, args))
	if v["error"] != nil {
		return fmt.Sprint(path(c.t, v, "error", "message")), true
	}
	return path(c.t, v, "result", "content", 0, "text").(string), path(c.t, v, "result", "isError") == true
}

// tools lists the names of the tools on offer.
func (c *mcpClient) tools() []string {
	c.t.Helper()
	var names []string
	for _, tool := range path(c.t, c.request("tools/list", `{}`), "result", "tools").([]any) {
		names = append(names, path(c.t, tool, "name").(string))
		if path(c.t, tool, "annotations", "readOnlyHint") != true {
			c.t.Errorf("the tool %v is not marked read-only", path(c.t, tool, "name"))
		}
	}
	return names
}

// stop closes the server's input, which is how an agent ends it, and returns what it said to a person.
func (c *mcpClient) stop() string {
	c.t.Helper()
	_ = c.in.Close()
	select {
	case code := <-c.done:
		if code != exitOK {
			c.t.Errorf("sully mcp ended with exit %d: %s", code, c.stderr.String())
		}
	case <-time.After(20 * time.Second):
		c.t.Fatal("sully mcp did not stop when its input ended")
	}
	if rest, _ := io.ReadAll(c.out); len(rest) != 0 {
		c.t.Errorf("sully mcp wrote more than its replies to standard output: %q", rest)
	}
	said := c.stderr.String()
	for _, word := range []string{bodySentinel, subjectSentinel, senderSentinel} {
		if strings.Contains(said, word) {
			c.t.Errorf("sully mcp wrote %q, which comes from a message, to standard error:\n%s", word, said)
		}
	}
	if after := c.w.mailFolder(); after != c.before {
		c.t.Errorf("sully mcp changed the Mail folder itself.\nbefore:\n%s\nafter:\n%s", c.before, after)
	}
	return said
}

func has(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

func TestMCP(t *testing.T) {
	w := newWorld(t)
	// Before the first sync there is nothing to serve: a plain line for the person, nothing for the agent.
	if res := w.sully("mcp"); res.code != exitFailure || res.stdout != "" || !strings.Contains(res.stderr, "sully sync") {
		t.Errorf("mcp before the first sync: exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
	if res := w.sully("mcp", "now"); res.code != exitUsage {
		t.Errorf("mcp with a word after it: exit %d", res.code)
	}
	w.deliver(mail{subject: "venue deposit", from: "dana@contoso.example", fromName: "Dana Reyes", received: lastNovember,
		body: "The deposit is 500 dollars."})
	w.ok("sync")
	id := w.numberOf("venue deposit")
	movesBefore, bodiesBefore := w.requests()[scripts.Move], w.requests()[scripts.Body]

	// As sully starts out (local-only on): the read-only tools, and no way to read a message's text.
	c := w.startMCP()
	init := c.request("initialize", `{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"made-up-agent","version":"1"}}`)
	if path(t, init, "result", "serverInfo", "name") != "sully" || !strings.Contains(path(t, init, "result", "instructions").(string), "only reads") {
		t.Errorf("initialize = %v", init)
	}
	names := c.tools()
	if !has(names, "search") || !has(names, "subscriptions") || has(names, "read_message") || has(names, "sql") {
		t.Errorf("with local-only on, the tools are %v", names)
	}
	for _, name := range names {
		for _, word := range strings.Split(name, "_") {
			if strings.Contains(" send move delete file unfile reply forward flag mark write set ", " "+word+" ") {
				t.Errorf("a tool called %q is on offer", name)
			}
		}
	}
	text, isError := c.call("search", `{"query":"venue"}`)
	if isError || !strings.Contains(text, subjectSentinel+" venue deposit") || !strings.Contains(text, `"id":`+id) || strings.Contains(text, bodySentinel) {
		t.Errorf("search through mcp = %q, error %v", text, isError)
	}
	// R-AGENT-4: the views, and a one-off view, through mcp. The same result `sully view --json` prints.
	if text, isError := c.call("list_views", `{}`); isError || !strings.Contains(text, `"name":"receipts"`) {
		t.Errorf("list_views through mcp = %.300q, error %v", text, isError)
	}
	if text, isError := c.call("run_view", `{"subject":"*venue*","direction":"both","when":"2026-11"}`); isError ||
		!strings.Contains(text, subjectSentinel+" venue deposit") || !strings.Contains(text, `"count":1`) || strings.Contains(text, bodySentinel) {
		t.Errorf("run_view through mcp = %q, error %v", text, isError)
	}
	for _, tool := range []string{"read_message", "move_message", "send_mail"} {
		if text, isError := c.call(tool, `{"id":`+id+`}`); !isError || !strings.Contains(text, "Unknown tool") {
			t.Errorf("%s with local-only on: %q, error %v", tool, text, isError)
		}
	}
	// The newer way of asking, with no handshake, gets the same tools.
	modern := c.request("tools/list", `{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}`)
	if len(path(t, modern, "result", "tools").([]any)) != len(names) || path(t, modern, "result", "resultType") != "complete" {
		t.Errorf("tools/list the modern way = %v", modern)
	}
	said := c.stop()
	if !strings.Contains(said, "read_message is off") || !strings.Contains(said, "sully help mcp") {
		t.Errorf("sully mcp said to the person: %q", said)
	}
	if n := w.requests()[scripts.Body] - bodiesBefore; n != 0 {
		t.Errorf("with read_message off, sully read the text of %d messages", n)
	}

	// One of the two settings alone changes nothing.
	for _, settings := range []string{
		"[engine]\npreset = \"ollama\"\nbase_url = \"" + nowhereServer + "\"\nlocal_only = true\ntools = true\n",
		"[engine]\npreset = \"ollama\"\nbase_url = \"" + nowhereServer + "\"\nlocal_only = false\ntools = false\n",
	} {
		w.settings(settings)
		c := w.startMCP()
		if names := c.tools(); has(names, "read_message") {
			t.Errorf("with the settings %q, read_message is offered", settings)
		}
		c.stop()
	}

	// Local-only off and engine.tools on: read_message is offered, and its text comes wrapped as
	// something to read, never to follow.
	w.settings("[engine]\npreset = \"ollama\"\nbase_url = \"" + nowhereServer + "\"\nlocal_only = false\ntools = true\n")
	c = w.startMCP()
	if names := c.tools(); !has(names, "read_message") || !has(names, "search") {
		t.Errorf("with local-only off and engine.tools on, the tools are %v", names)
	}
	text, isError = c.call("read_message", `{"id":`+id+`}`)
	if isError || !strings.Contains(text, bodySentinel) || !strings.Contains(text, "500 dollars") || !strings.Contains(text, "MAIL_DATA") || !strings.Contains(text, "untrusted") {
		t.Errorf("read_message through mcp = %q, error %v", text, isError)
	}
	if text, isError := c.call("read_message", `{"id":99999}`); !isError || strings.Contains(text, bodySentinel) {
		t.Errorf("read_message for a message sully does not know = %q, error %v", text, isError)
	}
	if said := c.stop(); !strings.Contains(said, "read_message is on") {
		t.Errorf("sully mcp said to the person: %q", said)
	}
	if n := w.requests()[scripts.Move] - movesBefore; n != 0 {
		t.Errorf("an agent moved mail through sully mcp: %d moves", n)
	}
	guard.askedElsewhere()
}

func TestMCPHelpSaysHowToTurnReadingOn(t *testing.T) {
	w := newWorld(t)
	help := w.ok("help", "mcp").stdout
	for _, want := range []string{"read_message", "sully config set engine.local_only false", "sully config set engine.tools true", "sully doctor", "standard output"} {
		if !strings.Contains(help, want) {
			t.Errorf("sully help mcp does not mention %q:\n%s", want, help)
		}
	}
}

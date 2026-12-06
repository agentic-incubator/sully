package main

import (
	"context"
	"errors"

	"github.com/agentic-incubator/sully/internal/mcp"
)

var mcpCommand = command{
	name: "mcp",
	usage: []usageLine{
		{"mcp", "an MCP server: lets an agent ask about your mail"},
	},
	notes: "You do not run this yourself: an agent that speaks MCP (the Model Context Protocol) starts it and\n" +
		"talks to it. It offers the same read-only tools as `sully ask`: search, conversations, senders,\n" +
		"subscriptions, attached files and counts. Nothing here can send, move, file or delete mail.\n\n" +
		"To register it with an agent, give the agent this command: sully mcp\n" +
		"With Claude Code, for example: claude mcp add sully -- sully mcp\n\n" +
		"Reading the text of a message (the tool read_message) is off to begin with, because the agent on\n" +
		"the other end may run at a cloud provider. Without it the agent sees who wrote, when, the subject,\n" +
		"the folder and the names of attached files. To offer it, turn both of these on:\n\n" +
		"  sully config set engine.local_only false\n" +
		"  sully config set engine.tools true\n\n" +
		"`sully doctor` says whether read_message is offered. This rule is provisional and may change.\n\n" +
		"Only protocol messages go to standard output; anything for a person goes to standard error.\n",
	run: runMCP,
}

func runMCP(ctx context.Context, a *app, args []string) error {
	if err := noWords(a.parse(a.flags(), args)); err != nil {
		return err
	}
	l, err := a.lookup()
	if err != nil {
		return err
	}
	srv := mcpServer(l)
	offered := "read_message is off (`sully help mcp` says how to turn it on)"
	if srv.ReadMessage != nil {
		offered = "read_message is on: the agent may read the text of messages"
	}
	a.errf("sully mcp: serving %s to the agent that started it; %s.\n", count(len(srv.Tools.Tools()), "read-only tool"), offered)
	err = mcp.Serve(ctx, a.stdin, a.stdout, srv)
	if errors.Is(err, context.Canceled) {
		return nil // asked to stop: that is how a server like this ends
	}
	return err
}

// mcpServer builds what `sully mcp` serves: the read-only tools of the lookup, the same ones `sully
// ask` uses. The tool that hands over message text is added only when mcpMayReadBodies allows it;
// otherwise the server has no way to reach message text at all.
func mcpServer(l *lookup) mcp.Server {
	srv := mcp.Server{
		Name: "sully", Version: version, Tools: l.tools(),
		ReadMaxChars: l.cfg.Tools.ReadMaxChars, Log: l.a.stderr,
	}
	if mcpMayReadBodies(l.cfg.Engine) {
		srv.ReadMessage = l.readMessage()
	}
	return srv
}

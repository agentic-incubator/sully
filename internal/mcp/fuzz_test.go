package mcp

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentic-incubator/sully/internal/agent"
)

// FuzzServe feeds the server whatever bytes the fuzzer invents. Whatever arrives, the server must not
// panic or hang, must write only well-formed JSON-RPC replies (never more than one per line it was
// sent), and must never run a tool that is not read-only.
//
// Run it for a while with: go test -run '^$' -fuzz '^FuzzServe$' -fuzztime 30s ./internal/mcp
func FuzzServe(f *testing.F) {
	// Seeds: every client line of the transcripts, each whole transcript, and a few lines made to hurt.
	files, _ := filepath.Glob("testdata/*.txt")
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			f.Fatal(err)
		}
		var whole []string
		for _, line := range strings.Split(string(raw), "\n") {
			if strings.HasPrefix(line, fromClient) {
				line = strings.TrimPrefix(line, fromClient)
				whole = append(whole, line)
				f.Add([]byte(line + "\n"))
			}
		}
		f.Add([]byte(strings.Join(whole, "\n")))
	}
	for _, seed := range []string{
		"",
		"\n\n\r\n",
		"\x00\xff\xfe",
		"{",
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"broken"}}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_message","arguments":{"id":1e400}}}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_message","arguments":{"id":"42","max_chars":-1}}}`,
		`{"jsonrpc":"2.0","id":99999999999999999999999999,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":"` + strings.Repeat("x", 5000) + `","method":"ping"}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search","arguments":` + strings.Repeat("[", 3000) + strings.Repeat("]", 3000) + `}}`,
		`{"jsonrpc":"2.0","id":1,"id":2,"method":"ping","method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":null}}}`,
	} {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		b := newBox()
		b.specs = append(b.specs, agent.ToolSpec{Name: "broken", ReadOnly: true}, agent.ToolSpec{Name: "unwritable", ReadOnly: true})
		s := goldenServer(b, io.Discard)
		s.maxLine = 4096
		var out bytes.Buffer
		if err := Serve(context.Background(), bytes.NewReader(data), &out, s); err != nil {
			t.Fatalf("Serve: %v", err)
		}
		replies := splitLines(out.String())
		checkReplies(t, replies)
		if sent := bytes.Count(data, []byte("\n")) + 1; len(replies) > sent {
			t.Errorf("%d replies to %d lines", len(replies), sent)
		}
		for _, name := range b.ran {
			if name == "move_message" || name == agent.ReadMessageName {
				t.Errorf("%s reached the toolbox", name)
			}
		}
	})
}

package engine

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An error from a model server ends up in a log. When the request carried mail text, the error holds
// the HTTP status and sully's own fixed words, and never a word of what the server answered or of what
// was sent: a server may repeat its input, in whole, in part or changed.

const (
	leakSent  = "The heron lands on the frozen pond at midnight."
	leakReply = "canary-7f3a"
)

func assertNoLeak(t *testing.T, err error, wantStatus int) {
	t.Helper()
	if err == nil {
		t.Fatal("want an error")
	}
	msg := err.Error()
	for _, leak := range []string{leakReply, "heron", "HERON", "frozen pond", "midnight"} {
		if strings.Contains(msg, leak) {
			t.Errorf("the error carries %q: %v", leak, err)
		}
	}
	if wantStatus != 0 && !strings.Contains(msg, fmt.Sprintf("HTTP %d", wantStatus)) {
		t.Errorf("the error does not give the status %d: %v", wantStatus, err)
	}
}

func TestChatErrorsNeverCarryTheReplyOrTheText(t *testing.T) {
	ctx := context.Background()
	echo := func(body []byte) string { return leakReply + " " + strings.ToUpper(string(body)) + " " + string(body) }
	shapes := map[string]func(body []byte) string{
		"an error object": func(body []byte) string {
			return fmt.Sprintf(`{"error":{"message":%q}}`, "this model's maximum context length was passed by: "+echo(body))
		},
		"an error string":  func(body []byte) string { return fmt.Sprintf(`{"error":%q}`, echo(body)) },
		"an error array":   func(body []byte) string { return fmt.Sprintf(`{"error":[%q]}`, echo(body)) },
		"not JSON at all":  echo,
		"a short reply":    func([]byte) string { return leakReply },
		"some other shape": func(body []byte) string { return fmt.Sprintf(`{"detail":%q}`, echo(body)) },
	}
	statuses := []int{http.StatusOK, http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
		http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity, http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusServiceUnavailable}
	for name, shape := range shapes {
		for _, status := range statuses {
			t.Run(fmt.Sprintf("%s, %d", name, status), func(t *testing.T) {
				srv := newFakeServer(t, func(body []byte) (int, string) { return status, shape(body) })
				a := API{BaseURL: srv.URL + "/v1", Model: "m"}
				want := status
				if status == http.StatusOK || status == http.StatusNotFound {
					want = 0 // a 200 with no answer in it, and "no such model", have words of their own
				}
				_, err := a.Complete(ctx, "the rules", "write a brief", leakSent)
				assertNoLeak(t, err, want)
				_, err = a.Chat(ctx, []Message{{Role: RoleUser, Content: leakSent}}, []ToolDef{searchTool})
				assertNoLeak(t, err, want)
			})
		}
	}

	// The words after the number on the status line are the server's to choose as well.
	t.Run("a status line that repeats the text", func(t *testing.T) {
		a := API{BaseURL: "https://api.example.com/v1", Model: "m", HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			body, _ := io.ReadAll(r.Body)
			return &http.Response{StatusCode: 400, Status: "400 " + leakReply + " " + string(body), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(echo(body)))}, nil
		})}}
		_, err := a.Complete(ctx, "the rules", "write a brief", leakSent)
		assertNoLeak(t, err, http.StatusBadRequest)
		for _, status := range []int{401, 404} {
			a.HTTP = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: status, Status: fmt.Sprintf("%d %s", status, leakReply), Header: http.Header{}, Body: io.NopCloser(strings.NewReader(leakReply))}, nil
			})}
			_, err := a.Complete(ctx, "the rules", "write a brief", leakSent)
			assertNoLeak(t, err, status)
		}
	})
}

// A request that carried nothing of the person's (the list of models) may quote the server: its words
// cannot repeat mail, and they help.
func TestModelsErrorMayQuoteTheServer(t *testing.T) {
	a := API{BaseURL: "https://api.example.com/v1", Model: "m", HTTP: &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 500, Status: "500 Internal Server Error", Header: http.Header{}, Body: io.NopCloser(strings.NewReader("the model store is locked"))}, nil
	})}}
	_, err := a.Models(context.Background())
	if err == nil || !strings.Contains(err.Error(), "the model store is locked") || !strings.Contains(err.Error(), "HTTP 500") {
		t.Errorf("err = %v", err)
	}
}

// Claude Code is handed the mail text on stdin. Whatever it prints when it fails stays out of the error.
func TestClaudeErrorsNeverCarryWhatTheProgramPrinted(t *testing.T) {
	dir := t.TempDir()
	write := func(name, script string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil { //nolint:gosec // a stand-in program the test runs
			t.Fatal(err)
		}
		return path
	}
	echoing := write("echoing", `echo "`+leakReply+`" >&2; cat >&2; echo "`+leakReply+`"; exit 3`)
	_, err := ClaudeCode{Path: echoing}.Complete(context.Background(), "the rules", "write a brief", leakSent)
	assertNoLeak(t, err, 0)
	if !strings.Contains(err.Error(), "exit status 3") || !strings.Contains(err.Error(), "sully doctor") {
		t.Errorf("the error should give the exit status and what to do: %v", err)
	}

	signedOut := write("signed-out", `cat >/dev/null; echo "Please run /login `+leakReply+`" >&2; exit 1`)
	_, err = ClaudeCode{Path: signedOut}.Complete(context.Background(), "the rules", "write a brief", leakSent)
	assertNoLeak(t, err, 0)
	if !strings.Contains(err.Error(), "isn't signed in") {
		t.Errorf("a missing sign-in should be said plainly: %v", err)
	}
}

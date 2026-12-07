package brief

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/query"
)

// Text the mail app has not downloaded yet is said once, as a count, and not in a line per message.
func TestCollectSaysOnceWhatCouldNotBeRead(t *testing.T) {
	idx, _ := testMail()
	var personal []query.MessageSummary
	for i := range 8 { // and Sam's list mail, which is read because the person answers Sam: nine in all
		personal = append(personal, msg(int64(60+i), 30+i, me, dana, fmt.Sprintf("Note %d", i), false))
	}
	personal = append(personal, msg(70, 20, me, riley, "Moved away", false))
	idx.data.Personal = list(personal...)
	idx.needs, idx.waiting = nil, nil
	var lines []string
	src := Sources{Recipe: testRecipe(t, nil), Index: idx, Mail: notLocal{}, Logf: func(format string, args ...any) {
		lines = append(lines, fmt.Sprintf(format, args...))
	}}
	b, err := Collect(context.Background(), src, testWin)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"brief: 9 messages are in the brief by sender and subject only, because your mail app has not downloaded their text yet.",
		"brief: 1 message is in the brief by sender and subject only, because its text could not be read (not found in the mail client).",
	}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("log lines =\n%q\nwant\n%q", lines, want)
	}
	if _, read := b.Messages(); read != 0 {
		t.Errorf("%d texts read, want none", read)
	}
}

// notLocal is a mail app that has downloaded no text. Message 70 it cannot find at all.
type notLocal struct{}

func (notLocal) Body(_ context.Context, ref bridge.MessageRef, _ int) (bridge.Body, error) {
	if ref.Ref == "70" {
		return bridge.Body{}, bridge.ErrNotFound
	}
	return bridge.Body{}, fmt.Errorf("%w: the mail app has no text for this message yet", bridge.ErrBodyNotLocal)
}

package thunderbird

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/mailtext"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
	"github.com/agentic-incubator/sully/internal/textcut"
)

// Body reads one message's text from Thunderbird, cut to maxChars (0 = no limit). The text is
// held in memory only. Plain text is used when the message has it; otherwise its HTML is turned
// into text. Links holds every web and mail address found in either.
//
// UNVERIFIED: whether Thunderbird can hand over the body of a message it has not downloaded
// (it then answers ErrBodyNotLocal here) depends on the account's offline settings.
func (b *Bridge) Body(ctx context.Context, ref bridge.MessageRef, maxChars int) (bridge.Body, error) {
	account, path, ok := parseFolderRef(ref.FolderRef)
	id := ref.Ref
	if id == "" {
		id = bridge.CleanMessageID(ref.MessageID)
	}
	if !ok || id == "" || (ref.AccountRef != "" && ref.AccountRef != account) {
		return bridge.Body{}, fmt.Errorf("%w: sully does not know where this message is in Thunderbird", bridge.ErrNotFound)
	}
	var res wire.BodyResult
	if err := b.call(ctx, wire.OpBody, wire.BodyArgs{Account: account, Path: path, ID: id}, &res); err != nil {
		return bridge.Body{}, err
	}
	fromHTML, links := mailtext.FromHTML(res.HTML)
	text := strings.ReplaceAll(res.Plain, "\r\n", "\n")
	if strings.TrimSpace(text) == "" {
		text = fromHTML
	}
	text = strings.TrimRightFunc(text, unicode.IsSpace)
	links = mailtext.Unique(append(mailtext.Links(res.Plain), links...))
	text, cut := textcut.Runes(text, maxChars)
	return bridge.Body{Text: text, Links: links, Truncated: cut || res.Truncated}, nil
}

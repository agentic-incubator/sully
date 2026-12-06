package thunderbird

import (
	"context"
	"errors"
	"fmt"

	"github.com/agentic-incubator/sully/internal/bridge"
	"github.com/agentic-incubator/sully/internal/bridge/thunderbird/wire"
)

// moveChunk is how many messages go into one request. A request must stay under 1 MB, and a
// Message-ID may be up to 1000 characters, so 100 always fits; smaller chunks also keep each wait
// for Thunderbird short.
const moveChunk = 100

// EnsureFolder returns the folder at path in the account. A folder that is already there is
// simply returned (an undo asks for the Inbox this way). A missing one is created, level by
// level, only when it is a month folder such as "2026/12"; the add-on refuses to create anything
// else, and anything inside Trash, Junk, Drafts, Templates, Sent or the Archives.
//
// UNVERIFIED: some mail servers only allow new folders inside the Inbox. Thunderbird then refuses
// to create "2026" at the top of the account, and this returns that refusal as an error.
func (b *Bridge) EnsureFolder(ctx context.Context, accountRef, path string) (bridge.Folder, error) {
	if accountRef == "" {
		return bridge.Folder{}, fmt.Errorf("%w: no account was named", bridge.ErrNotFound)
	}
	if _, ok := wire.Levels(path); !ok {
		return bridge.Folder{}, fmt.Errorf("%w: %q is not a folder name sully can use", ErrRefused, path)
	}
	var res wire.EnsureFolderResult
	if err := b.call(ctx, wire.OpEnsureFolder, wire.EnsureFolderArgs{Account: accountRef, Path: path}, &res); err != nil {
		return bridge.Folder{}, err
	}
	if res.Folder.Path == "" {
		res.Folder.Path = path
	}
	return toFolder(accountRef, res.Folder), nil
}

// noMoveInto are the roles mail is never moved into, whatever is asked.
var noMoveInto = map[string]bool{
	bridge.RoleTrash: true, bridge.RoleJunk: true, bridge.RoleDrafts: true, bridge.RoleArchive: true, bridge.RoleAll: true,
}

// Move moves messages of one account into a folder and returns one result per message, in order.
// Every move is checked afterwards: a message counts as moved only when Thunderbird no longer
// shows it in the old folder and shows it in the new one. A message Thunderbird copied instead
// (it is in both) gets ErrCopiedNotMoved.
//
// A move into a month folder is a filing. A move into any other folder is treated as an undo
// (putting mail back where it was) and is only allowed into the Inbox, Sent or an ordinary
// folder. Nothing is ever moved into Trash, Junk, Drafts, Templates, the Outbox or the Archives:
// this method refuses by the folder's role, and the add-on refuses again by what Thunderbird
// says the folder is.
//
// UNVERIFIED: Gmail keeps sent mail in Sent whatever is done, so filing Gmail's sent mail is
// expected to end as "copied, not moved" here. Thunderbird's "just mark it as deleted" setting
// for IMAP accounts is expected to look the same.
func (b *Bridge) Move(ctx context.Context, refs []bridge.MessageRef, to bridge.Folder) ([]bridge.MoveResult, error) {
	account, toPath, ok := parseFolderRef(to.Ref)
	if !ok {
		account, toPath = to.AccountRef, to.Path
	}
	if _, usable := wire.Levels(toPath); account == "" || !usable || (to.AccountRef != "" && to.AccountRef != account) {
		return nil, fmt.Errorf("%w: sully does not know the folder to move into", bridge.ErrNotFound)
	}
	if noMoveInto[to.Role] {
		return nil, fmt.Errorf("%w: sully never moves mail into Trash, Junk, Drafts or the Archives", ErrRefused)
	}
	restore := !wire.IsMonthPath(toPath)

	results := make([]bridge.MoveResult, len(refs))
	type group struct {
		from  string
		index []int // positions in refs
	}
	var groups []*group
	byFrom := map[string]*group{}
	for i, ref := range refs {
		results[i].Ref = ref
		refAccount, from, ok := parseFolderRef(ref.FolderRef)
		id := moveID(ref)
		switch {
		case !ok || id == "":
			results[i].Err = fmt.Errorf("%w: sully does not know where this message is in Thunderbird", bridge.ErrNotFound)
			continue
		case refAccount != account || (ref.AccountRef != "" && ref.AccountRef != account):
			results[i].Err = fmt.Errorf("%w: this message belongs to another account than the folder", ErrRefused)
			continue
		}
		g := byFrom[from]
		if g == nil {
			g = &group{from: from}
			byFrom[from] = g
			groups = append(groups, g)
		}
		g.index = append(g.index, i)
	}

	asked := false
	for _, g := range groups {
		for start := 0; start < len(g.index); start += moveChunk {
			chunk := g.index[start:min(start+moveChunk, len(g.index))]
			ids := make([]string, len(chunk))
			for k, i := range chunk {
				ids[k] = moveID(refs[i])
			}
			var res wire.MoveResult
			err := b.call(ctx, wire.OpMove, wire.MoveArgs{Account: account, From: g.from, To: toPath, IDs: ids, Restore: restore}, &res)
			if err != nil {
				gone := errors.Is(err, bridge.ErrClientNotRunning) || errors.Is(err, bridge.ErrPermission)
				if gone && !asked {
					return nil, err // nothing was attempted
				}
				for _, i := range chunk {
					results[i].Err = err
				}
				if gone || ctx.Err() != nil {
					// Thunderbird went away, or the run was stopped: the rest was not attempted.
					for i := range results {
						if results[i].Err == nil && results[i].NewRef == "" {
							results[i].Err = err
						}
					}
					return results, nil
				}
				asked = true
				continue
			}
			asked = true
			byID := make(map[string]wire.MoveItem, len(res.Results))
			for _, item := range res.Results {
				byID[item.ID] = item
			}
			for k, i := range chunk {
				item, ok := byID[ids[k]]
				switch {
				case !ok:
					results[i].Err = errors.New("the add-on did not say what happened to this message")
				case item.OK:
					results[i].NewRef = ids[k] // the Message-ID stays the same in the new folder
				default:
					results[i].Err = moveError(item)
				}
			}
		}
	}
	return results, nil
}

func moveID(ref bridge.MessageRef) string {
	if ref.Ref != "" {
		return ref.Ref
	}
	return bridge.CleanMessageID(ref.MessageID)
}

func moveError(item wire.MoveItem) error {
	message := item.Message
	if message == "" {
		if item.Code == wire.MoveCopiedNotMoved {
			return ErrCopiedNotMoved // its own words say it all; "did not move" would be wrong here
		}
		message = "Thunderbird did not move this message."
	}
	switch item.Code {
	case wire.MoveNotFound:
		return fmt.Errorf("%w: %s", bridge.ErrNotFound, message)
	case wire.MoveCopiedNotMoved:
		return fmt.Errorf("%w: %s", ErrCopiedNotMoved, message)
	}
	return errors.New(message)
}

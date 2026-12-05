package applemail

import (
	"context"
	"errors"
	"fmt"
	"time"

	scripts "github.com/agentic-incubator/sully/bridges/applemail"
	"github.com/agentic-incubator/sully/internal/bridge"
)

// innerTimeoutGap is how much sooner a script gives up than the process deadline that kills
// osascript, so the script can still answer cleanly (the approach apple-tools describes).
const innerTimeoutGap = 5 * time.Second

// innerTimeoutSeconds is the time budget handed to a script: a little less than the deadline that
// kills osascript.
func (b *Bridge) innerTimeoutSeconds() int {
	inner := b.scriptTimeout - innerTimeoutGap
	if inner < b.scriptTimeout/2 {
		inner = b.scriptTimeout / 2
	}
	secs := int(inner.Seconds())
	if secs < 1 {
		secs = 1
	}
	return secs
}

// mailNeeded says whether an error means "Mail is not there to ask".
func mailNeeded(err error) bool {
	return errors.Is(err, bridge.ErrClientNotRunning)
}

// How long to wait for Mail after opening it.
const (
	launchPolls    = 20
	launchPollWait = time.Second
	launchSettle   = 2 * time.Second // Mail needs a moment to load its accounts
)

// runScriptWithMail runs a script that needs Mail. When Mail is closed it opens Mail in the
// background once, waits until it answers, and tries again. Used only for the two changes; reads
// never open Mail.
//
// UNVERIFIED: how long Mail needs after "open -g -j -a Mail" before its accounts answer scripts.
func (b *Bridge) runScriptWithMail(ctx context.Context, name string, arg, out any) error {
	err := b.runScript(ctx, name, arg, out)
	if !mailNeeded(err) || b.launch == nil {
		return err
	}
	if launchErr := b.launch(ctx); launchErr != nil {
		return fmt.Errorf("%w: Mail is closed and could not be opened (%v). Open Mail and try again", bridge.ErrClientNotRunning, launchErr)
	}
	for i := 0; i < launchPolls; i++ {
		var ping pingResult
		pingErr := b.runScript(ctx, scripts.Ping, struct{}{}, &ping)
		if pingErr == nil && ping.Running {
			if err := b.sleep(ctx, launchSettle); err != nil {
				return err
			}
			return b.runScript(ctx, name, arg, out)
		}
		if pingErr != nil && !mailNeeded(pingErr) {
			return pingErr
		}
		if err := b.sleep(ctx, launchPollWait); err != nil {
			return err
		}
	}
	return fmt.Errorf("%w: Mail was opened but did not answer. Open Mail and try again", bridge.ErrClientNotRunning)
}

type pingResult struct {
	Running    bool   `json:"running"`
	Scriptable bool   `json:"scriptable"`
	Version    string `json:"version"`
}

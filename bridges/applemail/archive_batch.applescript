-- sully-script: archive_batch
--
-- Archives a verified batch of Gmail messages that sully filed, in one Message > Archive click in
-- Mail's main message viewer. Every message is resolved by its Envelope Index ROWID (O(1)) and
-- checked against its Message-ID; after selecting them in the account's Inbox, the script reads
-- Mail's selected messages back and verifies exact 1-to-1 membership before clicking Archive once.
-- Any mismatch (such as Organize by Conversation expanding a thread, or no viewer window open)
-- restores the prior mailbox selection and returns without clicking so sully falls back safely to
-- archiving one message at a time.
--
-- Input:  one JSON argument {accountId, rowIds: [int...], messageIds: [text...], timeout}.
-- Output: {ok, data: {clicked, count}, error: {code, message}}
--
-- What comes back never carries anything from the mail: only fixed words, counts and error numbers.

use AppleScript version "2.4"
use framework "Foundation"
use scripting additions

on done(theData)
	return my toJSON({|ok|:true, |data|:theData, |error|:missing value})
end done

on fail(theCode, theText)
	return my toJSON({|ok|:false, |data|:missing value, |error|:{|code|:theCode, |message|:theText}})
end fail

on toJSON(theRecord)
	local theDict, theJSON, theString
	set theDict to current application's NSDictionary's dictionaryWithDictionary:theRecord
	set theJSON to current application's NSJSONSerialization's dataWithJSONObject:theDict options:0 |error|:(missing value)
	set theString to current application's NSString's alloc()'s initWithData:theJSON encoding:(current application's NSUTF8StringEncoding)
	return theString as text
end toJSON

on readRequest(theText)
	local theString, theJSON
	set theString to current application's NSString's stringWithString:theText
	set theJSON to theString's dataUsingEncoding:(current application's NSUTF8StringEncoding)
	return current application's NSJSONSerialization's JSONObjectWithData:theJSON options:0 |error|:(missing value)
end readRequest

on restoreBoxes(theOldBoxes)
	try
		tell application "Mail"
			if (count of message viewers) is not 0 then
				set selected mailboxes of message viewer 1 to theOldBoxes
			end if
		end tell
	end try
end restoreBoxes

on run argv
	local theRequest, theAccountId, theRowIds, theMessageIds, theTimeout, theCount, theIndex
	local theAccount, theInbox, theOldBoxes, theMessages, theWantedIds, theWantedMsgIds
	local theRowId, theMsgId, theMessage, theSelected, theSel
	try
		set theRequest to my readRequest(item 1 of argv)
		set theAccountId to (theRequest's objectForKey:"accountId") as text
		set theRowIds to (theRequest's objectForKey:"rowIds") as list
		set theMessageIds to (theRequest's objectForKey:"messageIds") as list
		set theTimeout to (theRequest's objectForKey:"timeout") as integer
	on error
		return my fail("BAD_REQUEST", "The request was not understood.")
	end try
	set theCount to count of theRowIds
	if theCount is 0 or theCount is not (count of theMessageIds) then return my fail("BAD_REQUEST", "The batch request is empty or mismatched.")
	if not (application "Mail" is running) then return my fail("MAIL_NOT_RUNNING", "Mail is closed.")

	-- In Mail: resolve every message by ROWID, verify its Message-ID, select them in the Inbox
	-- viewer, and read back the selection to confirm exact 1-to-1 membership before clicking.
	set theMessages to {}
	set theWantedIds to {}
	set theWantedMsgIds to {}
	try
		with timeout of theTimeout seconds
			tell application "Mail"
				if (count of message viewers) is 0 then return my fail("NO_ARCHIVE_VIEWER", "Mail has no message viewer window open.")
				set theAccount to account id theAccountId
				set theInbox to mailbox "INBOX" of theAccount
				repeat with theIndex from 1 to theCount
					set theRowId to (item theIndex of theRowIds) as integer
					set theMsgId to (item theIndex of theMessageIds) as text
					if theRowId is 0 or theMsgId is "" then return my fail("BAD_REQUEST", "A batch entry is missing its message id.")
					set theMessage to «class mssg» id theRowId of theInbox
					if (message id of theMessage) is not theMsgId then return my fail("NOT_FOUND", "A message in the batch is no longer in the Inbox.")
					set end of theMessages to theMessage
					set end of theWantedIds to theRowId
					set end of theWantedMsgIds to theMsgId
				end repeat
				set theOldBoxes to selected mailboxes of message viewer 1
				activate
				set selected mailboxes of message viewer 1 to {theInbox}
				delay 0.25
				set selected messages of message viewer 1 to theMessages
				delay 0.25
				set theSelected to selected messages of message viewer 1
				if (count of theSelected) is not theCount then
					my restoreBoxes(theOldBoxes)
					return my fail("SELECTION_MISMATCH", "Mail selected a different number of messages than asked.")
				end if
				repeat with theSel in theSelected
					if (id of theSel) is not in theWantedIds or (message id of theSel) is not in theWantedMsgIds then
						my restoreBoxes(theOldBoxes)
						return my fail("SELECTION_MISMATCH", "Mail selected a message outside the verified batch.")
					end if
				end repeat
			end tell
		end timeout
	on error errText number errNumber
		return my fail(errNumber as text, "Mail refused or failed.")
	end try

	-- Through the menus: verify Archive is enabled, click once, then restore prior mailbox view.
	try
		with timeout of theTimeout seconds
			tell application "System Events"
				tell process "Mail"
					set frontmost to true
					delay 0.25
					if not (exists menu item "Archive" of menu 1 of menu bar item "Message" of menu bar 1) then
						my restoreBoxes(theOldBoxes)
						return my fail("NO_ARCHIVE_ITEM", "Mail's Message menu has no Archive item.")
					end if
					if not (enabled of menu item "Archive" of menu 1 of menu bar item "Message" of menu bar 1) then
						my restoreBoxes(theOldBoxes)
						return my fail("ARCHIVE_DISABLED", "Mail's Archive menu item is greyed out for this selection.")
					end if
					click menu item "Archive" of menu 1 of menu bar item "Message" of menu bar 1
				end tell
			end tell
		end timeout
	on error errText number errNumber
		my restoreBoxes(theOldBoxes)
		if errNumber is -1743 or errNumber is -1744 then return my fail("NEEDS_AUTOMATION", "macOS has not allowed sully to control System Events.")
		if errNumber is -1719 or errNumber is -25211 or errText contains "assistive" then return my fail("NEEDS_ACCESSIBILITY", "macOS has not allowed sully to use the menus of other apps.")
		return my fail(errNumber as text, "System Events refused or failed.")
	end try

	my restoreBoxes(theOldBoxes)
	return my done({|clicked|:true, |count|:theCount})
end run

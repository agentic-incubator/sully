-- sully-script: archive
--
-- Archives ONE Gmail message that sully filed, through Mail's own Archive command. On Gmail, Mail's
-- scripting can only add a label, so a filed message stays in the Inbox as well. Mail's Archive
-- command (the toolbar button, Message > Archive) takes the Inbox label off and keeps the others,
-- and Mail's scripting has no verb for it, so this script opens the one message in its own window and
-- clicks that menu item, once. It is the only change sully asks Mail for besides creating a folder
-- and moving a message, and sully runs it only when the person turned the archive pass on.
--
-- Input:  one JSON argument {accountId, rowId, messageId, timeout, titleSeparator}. rowId is the
--         Envelope Index ROWID; messageId is the Message-ID without angle brackets; timeout is in seconds.
-- Output: {ok, data: {clicked, closed}, error: {code, message}}
--
-- Each step is checked before the next: look the message up directly in the account's Inbox by its
-- Envelope Index ROWID (avoiding a full Inbox scan) and verify its Message-ID matches; no window with
-- its title open already; open it; the front window shows it (its title is the message's subject, and
-- no other window has that title); Mail is in front; the Archive menu item is there and enabled; click
-- it; close the message's window if it stayed open. Afterwards sully checks in Mail's index that this
-- message, and nothing else, left the Inbox.
--
-- What comes back never carries anything from the mail (no subject, address or text, and none of
-- Mail's own error text): only fixed words and error numbers.
--
-- UNVERIFIED: the steps were run by hand on one Mac (macOS 27) in a spike, not this script as it is.
-- Still to confirm on a real Mac: that osascript runs it from standard input with "-l AppleScript -"
-- and passes the argument; the AppleScriptObjC reading and writing of JSON;  the error numbers for a missing Accessibility permission (-1719 and
-- -25211 are expected; the word "assistive" in the error is matched as well).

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

-- A message window's title is its subject, or on newer macOS its subject followed by " — " and the
-- account and mailbox, such as "Lunch — Personal (All Mail)" (seen on macOS 27). The separator comes
-- in the request, because only plain ASCII is allowed outside comments.
on isMessageTitle(theName, theSubject, theSeparator)
	local theRest
	if theName is theSubject then return true
	if not (theName starts with theSubject) then return false
	if (length of theName) is (length of theSubject) then return false
	set theRest to text ((length of theSubject) + 1) thru -1 of theName
	return theRest starts with theSeparator
end isMessageTitle

on closeShown(theSubject)
	try
		tell application "Mail"
			if (count of (windows whose name starts with theSubject)) is 1 then close (first window whose name starts with theSubject)
		end tell
		return true
	on error
		return false
	end try
end closeShown

on run argv
	local theRequest, theAccountId, theRowId, theMessageId, theTimeout, theAccount, theMessage, theSubject, theTries, theShown, theClosed, theSeparator
	try
		set theRequest to my readRequest(item 1 of argv)
		set theAccountId to (theRequest's objectForKey:"accountId") as text
		set theRowId to (theRequest's objectForKey:"rowId") as integer
		set theMessageId to (theRequest's objectForKey:"messageId") as text
		set theTimeout to (theRequest's objectForKey:"timeout") as integer
		set theSeparator to (theRequest's objectForKey:"titleSeparator") as text
	on error
		return my fail("BAD_REQUEST", "The request was not understood.")
	end try
	if theMessageId is "" then return my fail("BAD_REQUEST", "No Message-ID was given.")
	if theRowId is 0 then return my fail("BAD_REQUEST", "No message number was given.")
	if theSeparator is "" then return my fail("BAD_REQUEST", "No window title separator was given.")
	if not (application "Mail" is running) then return my fail("MAIL_NOT_RUNNING", "Mail is closed.")

	-- In Mail: look up the one message directly by its index ROWID (raw class code avoids the
	-- "message id" property name collision in AppleScript and skips scanning the whole Inbox),
	-- confirm its Message-ID matches, and open it in a window of its own.
	try
		with timeout of theTimeout seconds
			tell application "Mail"
				set theAccount to account id theAccountId
				set theMessage to «class mssg» id theRowId of mailbox "INBOX" of theAccount
				if (message id of theMessage) is not theMessageId then return my fail("NOT_FOUND", "The message is not in the Inbox.")
				set theSubject to subject of theMessage
				if theSubject is "" then return my fail("NO_SUBJECT", "The message has no subject, so its window can't be told apart from others.")
				if (count of (windows whose name starts with theSubject)) is not 0 then return my fail("WINDOW_IN_THE_WAY", "A window with the same title is open already.")
				activate
				open theMessage
				set theShown to false
				repeat with theTries from 1 to 20
					delay 0.25
					if (count of (windows whose name starts with theSubject)) is 1 then
						if my isMessageTitle(name of window 1, theSubject, theSeparator) then
							set theShown to true
							exit repeat
						end if
					end if
				end repeat
			end tell
		end timeout
	on error errText number errNumber
		return my fail(errNumber as text, "Mail refused or failed.")
	end try
	if not theShown then
		set theClosed to my closeShown(theSubject)
		return my fail("WRONG_WINDOW", "Mail did not show the message in a window of its own, in front.")
	end if

	-- Through the menus: check the front window once more, then click Archive, once.
	try
		with timeout of theTimeout seconds
			tell application "System Events"
				tell process "Mail"
					set frontmost to true
					delay 0.5
					if not my isMessageTitle(name of window 1, theSubject, theSeparator) then
						set theClosed to my closeShown(theSubject)
						return my fail("WRONG_WINDOW", "The front window is not the message's window.")
					end if
					if not (exists menu item "Archive" of menu 1 of menu bar item "Message" of menu bar 1) then
						set theClosed to my closeShown(theSubject)
						return my fail("NO_ARCHIVE_ITEM", "Mail's Message menu has no Archive item.")
					end if
					if not (enabled of menu item "Archive" of menu 1 of menu bar item "Message" of menu bar 1) then
						set theClosed to my closeShown(theSubject)
						return my fail("ARCHIVE_DISABLED", "Mail's Archive menu item is greyed out for this message.")
					end if
					click menu item "Archive" of menu 1 of menu bar item "Message" of menu bar 1
				end tell
			end tell
		end timeout
	on error errText number errNumber
		set theClosed to my closeShown(theSubject)
		if errNumber is -1743 or errNumber is -1744 then return my fail("NEEDS_AUTOMATION", "macOS has not allowed sully to control System Events.")
		if errNumber is -1719 or errNumber is -25211 or errText contains "assistive" then return my fail("NEEDS_ACCESSIBILITY", "macOS has not allowed sully to use the menus of other apps.")
		return my fail(errNumber as text, "System Events refused or failed.")
	end try

	set theClosed to my closeShown(theSubject)
	return my done({|clicked|:true, |closed|:theClosed})
end run

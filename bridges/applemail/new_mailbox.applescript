-- sully-script: new_mailbox
--
-- Creates ONE folder level in an Exchange account (Outlook.com, Hotmail, Microsoft 365) through
-- Mail's own Mailbox > New Mailbox command. On these accounts a folder that Mail's scripting creates
-- (ensure_mailbox) stays on the Mac and never reaches the server (seen on macOS 27, even after a full
-- resync), while the menu command creates it on the server. So for an Exchange account sully makes
-- each missing level here, one level per run: a name with "/" in it does not make a nested folder in
-- that dialog, it makes one flat folder with a different character in its name.
--
-- Input:  one JSON argument {accountId, parentLevels, parentPaths, leaf, menuItem, openQuote,
--         closeQuote, timeout}. parentLevels is the parent folder's path split into levels (empty for
--         a folder at the top of the account) and parentPaths the same levels as full paths
--         ("2026", "2026/12"). menuItem and the quotes come from sully, because only plain ASCII is
--         allowed outside comments here. timeout is in seconds.
-- Output: {ok, data: {clicked, existed}, error: {code, message}}
--
-- Each step is checked before the next: the account and the parent folder are there; the new folder
-- is not; a Mail viewer window is open and has no dialog open; select the parent folder in the
-- viewer (the Inbox for a folder at the top level), which is where the dialog puts the new folder;
-- open the dialog (no other dialog may be open); its sentence says exactly where the folder will
-- go ("at the top level in account X" or "inside P in account X"); type the one level's name; OK
-- is enabled; click OK; the dialog closes. If anything does not match, the dialog is cancelled and
-- nothing is made. The viewer's selection is put back afterwards, when Mail could say what it was.
-- sully then checks in Mail's index that exactly this folder, and nothing else, appeared.
--
-- What comes back never carries a folder or account name: only fixed words and error numbers.
--
-- UNVERIFIED: run by hand step by step on one Mac (macOS 27, an Outlook.com account), not this script
-- as it is. The dialog's sentence is matched in English only: on a Mac set to another language the
-- check fails and nothing is made. That selecting a folder nested two levels deep names only its
-- last level in the sentence is assumed.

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

-- dialogs lists the dialogs Mail has open: a sheet on one of its windows, or a window of its own
-- (Mail shows the New Mailbox dialog either way, seen on macOS 27). A window that is out of reach for
-- a moment is skipped.
on dialogs()
	local theList, theWin
	set theList to {}
	tell application "System Events"
		tell process "Mail"
			repeat with theWin in windows
				try
					if (subrole of theWin) is "AXDialog" then set end of theList to contents of theWin
					if (count of sheets of theWin) is not 0 then set end of theList to sheet 1 of theWin
				on error errText number errNumber
					if errNumber is -25211 or errText contains "assistive" then error errText number errNumber
				end try
			end repeat
		end tell
	end tell
	return theList
end dialogs

-- cancelDialogs closes every dialog Mail has open without making anything. It is called only after
-- sully checked that none was open before it opened its own.
on cancelDialogs()
	local theDialog
	try
		repeat with theDialog in my dialogs()
			try
				tell application "System Events" to click button "Cancel" of theDialog
			end try
		end repeat
	end try
end cancelDialogs

-- putBack restores the viewer's selection as it was before, when Mail could say what it was.
on putBack(theOld)
	if theOld is missing value then return
	try
		tell application "Mail"
			set selected mailboxes of message viewer 1 to theOld
		end tell
	end try
end putBack

on run argv
	local theRequest, theAccountId, theLevels, thePaths, theLeaf, theMenuItem, theOpen, theClose, theTimeout
	local theAccount, theAccountName, theParent, theTry, theIndex, theNext, theWanted, theOld, theTries, theReady, theSheet, theTexts, theFound, theTyped, theGone, theOpened
	try
		set theRequest to my readRequest(item 1 of argv)
		set theAccountId to (theRequest's objectForKey:"accountId") as text
		set theLevels to (theRequest's objectForKey:"parentLevels") as list
		set thePaths to (theRequest's objectForKey:"parentPaths") as list
		set theLeaf to (theRequest's objectForKey:"leaf") as text
		set theMenuItem to (theRequest's objectForKey:"menuItem") as text
		set theOpen to (theRequest's objectForKey:"openQuote") as text
		set theClose to (theRequest's objectForKey:"closeQuote") as text
		set theTimeout to (theRequest's objectForKey:"timeout") as integer
	on error
		return my fail("BAD_REQUEST", "The request was not understood.")
	end try
	if theLeaf is "" or theLeaf contains "/" then return my fail("BAD_REQUEST", "The folder name must be one level, with no slash.")
	if theOpen is "" or theClose is "" then return my fail("BAD_REQUEST", "The quote marks were not given.")
	if not (theMenuItem starts with "New Mailbox") then return my fail("BAD_REQUEST", "The only menu item allowed here is New Mailbox.")
	if (count of theLevels) is not (count of thePaths) then return my fail("BAD_REQUEST", "The parent folder's levels and paths differ.")
	if not (application "Mail" is running) then return my fail("MAIL_NOT_RUNNING", "Mail is closed.")

	-- In Mail: find the account and the parent folder, check the new folder is not there, and select
	-- the parent folder in the viewer.
	try
		with timeout of theTimeout seconds
			tell application "Mail"
				set theAccount to account id theAccountId
				set theAccountName to name of theAccount
				if (count of theLevels) is 0 then
					if exists mailbox theLeaf of theAccount then return my done({|clicked|:false, |existed|:true})
					set theParent to missing value
					repeat with theTry in {"Inbox", "INBOX"}
						if theParent is missing value and (exists mailbox (theTry as text) of theAccount) then set theParent to mailbox (theTry as text) of theAccount
					end repeat
					if theParent is missing value then return my fail("MAILBOX_MISSING", "Mail has no Inbox in that account.")
					set theWanted to "Enter name for new mailbox to be created at the top level in account " & theOpen & theAccountName & theClose & "."
				else
					if not (exists mailbox (item 1 of theLevels as text) of theAccount) then return my fail("MAILBOX_MISSING", "Mail has no folder at the place the new one should go.")
					set theParent to mailbox (item 1 of theLevels as text) of theAccount
					repeat with theIndex from 2 to count of theLevels
						set theNext to missing value
						if exists mailbox (item theIndex of theLevels as text) of theParent then
							set theNext to mailbox (item theIndex of theLevels as text) of theParent
						else if exists mailbox (item theIndex of thePaths as text) of theParent then
							set theNext to mailbox (item theIndex of thePaths as text) of theParent
						end if
						if theNext is missing value then return my fail("MAILBOX_MISSING", "Mail has no folder at the place the new one should go.")
						set theParent to theNext
					end repeat
					if exists mailbox theLeaf of theParent then return my done({|clicked|:false, |existed|:true})
					set theWanted to "Enter name for new mailbox to be created inside " & theOpen & (last item of theLevels as text) & theClose & " in account " & theOpen & theAccountName & theClose & "."
				end if
				if (count of message viewers) is 0 then return my fail("NO_VIEWER", "Mail has no viewer window.")
				-- Mail can't always say what is selected (seen as error -10000 for a folder of another
				-- account); then the selection is not put back.
				set theOld to missing value
				try
					set theOld to selected mailboxes of message viewer 1
				end try
				set selected mailboxes of message viewer 1 to {theParent}
				activate
			end tell
		end timeout
	on error errText number errNumber
		return my fail(errNumber as text, "Mail refused or failed.")
	end try

	-- Through the menus: open the dialog, check where it will put the folder, name it, click OK. A
	-- dialog is cancelled only once sully opened its own (theOpened).
	set theOpened to false
	try
		with timeout of theTimeout seconds
			tell application "System Events"
				tell process "Mail"
					set frontmost to true
					-- Right after Mail made a folder its menu bar can be out of reach for a moment
					-- (seen as error -1719, "Invalid index"), so wait for it.
					set theReady to false
					repeat with theTries from 1 to 40
						try
							if exists menu item theMenuItem of menu 1 of menu bar item "Mailbox" of menu bar 1 then
								set theReady to true
								exit repeat
							end if
						on error errText number errNumber
							if errText contains "assistive" or errNumber is -25211 then error errText number errNumber
						end try
						delay 0.25
					end repeat
					if not theReady then
						my putBack(theOld)
						return my fail("NO_MENU_ITEM", "Mail's Mailbox menu has no New Mailbox item.")
					end if
					if (count of my dialogs()) is not 0 then
						my putBack(theOld)
						return my fail("SHEET_IN_THE_WAY", "A dialog is showing in Mail already.")
					end if
					if not (enabled of menu item theMenuItem of menu 1 of menu bar item "Mailbox" of menu bar 1) then
						my putBack(theOld)
						return my fail("NO_MENU_ITEM", "Mail's New Mailbox menu item is greyed out.")
					end if
					click menu item theMenuItem of menu 1 of menu bar item "Mailbox" of menu bar 1
					set theOpened to true
					set theFound to {}
					repeat with theTries from 1 to 20
						delay 0.25
						set theFound to my dialogs()
						if (count of theFound) is not 0 then exit repeat
					end repeat
					if (count of theFound) is not 1 then
						my cancelDialogs()
						my putBack(theOld)
						return my fail("WRONG_PLACE", "Mail did not show one New Mailbox dialog.")
					end if
					set theSheet to item 1 of theFound
					set theTexts to value of static texts of theSheet
					if theTexts does not contain {theWanted} then
						my cancelDialogs()
						my putBack(theOld)
						return my fail("WRONG_PLACE", "Mail's dialog did not name the place sully wants the folder in.")
					end if
					set value of text field 1 of theSheet to theLeaf
					delay 0.25
					set theTyped to value of text field 1 of theSheet
					if theTyped is not theLeaf or not (enabled of button "OK" of theSheet) then
						my cancelDialogs()
						my putBack(theOld)
						return my fail("WRONG_PLACE", "Mail's dialog did not take the folder name.")
					end if
					click button "OK" of theSheet
					set theGone to false
					repeat with theTries from 1 to 20
						delay 0.25
						if (count of my dialogs()) is 0 then
							set theGone to true
							exit repeat
						end if
					end repeat
				end tell
			end tell
		end timeout
	on error errText number errNumber
		if theOpened then my cancelDialogs()
		my putBack(theOld)
		if errNumber is -1743 or errNumber is -1744 then return my fail("NEEDS_AUTOMATION", "macOS has not allowed sully to control System Events.")
		if errNumber is -25211 or errText contains "assistive" then return my fail("NEEDS_ACCESSIBILITY", "macOS has not allowed sully to use the menus of other apps.")
		return my fail(errNumber as text, "System Events refused or failed.")
	end try
	if not theGone then
		my cancelDialogs()
		my putBack(theOld)
		return my fail("NOT_CREATED", "Mail's dialog stayed after OK, so the folder was not created.")
	end if
	my putBack(theOld)
	return my done({|clicked|:true, |existed|:false})
end run

-- sully-script: archive_check
--
-- Looks, changing nothing, whether sully may use Mail's Archive command: it asks System Events
-- whether Mail's Message menu has an Archive item. That needs the same two permissions the archive
-- pass needs (Automation for System Events, and Accessibility), so `sully doctor` runs it to say
-- whether they are there. It never clicks anything.
--
-- Input:  one JSON argument {timeout}, in seconds.
-- Output: {ok, data: {archiveItem}, error: {code, message}}
--
-- UNVERIFIED: not run on a real Mac yet. See archive.applescript for what is still to confirm.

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

on run argv
	local theRequest, theTimeout, theShown
	try
		set theRequest to my readRequest(item 1 of argv)
		set theTimeout to (theRequest's objectForKey:"timeout") as integer
	on error
		return my fail("BAD_REQUEST", "The request was not understood.")
	end try
	if not (application "Mail" is running) then return my fail("MAIL_NOT_RUNNING", "Mail is closed.")
	try
		with timeout of theTimeout seconds
			tell application "System Events"
				tell process "Mail"
					set theShown to (exists menu item "Archive" of menu 1 of menu bar item "Message" of menu bar 1)
				end tell
			end tell
		end timeout
	on error errText number errNumber
		if errNumber is -1743 or errNumber is -1744 then return my fail("NEEDS_AUTOMATION", "macOS has not allowed sully to control System Events.")
		if errNumber is -1719 or errNumber is -25211 or errText contains "assistive" then return my fail("NEEDS_ACCESSIBILITY", "macOS has not allowed sully to use the menus of other apps.")
		return my fail(errNumber as text, "System Events refused or failed.")
	end try
	return my done({|archiveItem|:theShown})
end run

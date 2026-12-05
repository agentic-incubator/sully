package applemail

// Where to grant the two permissions. The deep links are given with the click path beside them,
// because only the first is documented by Apple.
//
// UNVERIFIED: neither link was opened on macOS 27. The Full Disk Access link is the one Apple lists
// in the macOS 27.2 SDK (EndpointSecurity/ESClient.h); the Automation link is undocumented and is
// the form cupertino and apple-tools use.
const (
	FullDiskAccessLink = "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_AllFiles"
	AutomationLink     = "x-apple.systempreferences:com.apple.settings.PrivacySecurity.extension?Privacy_Automation"

	fullDiskAccessFix = "Open System Settings > Privacy & Security > Full Disk Access and switch on the app you run sully from " +
		"(for example Terminal), then quit and reopen that app. Shortcut: open \"" + FullDiskAccessLink + "\""
	automationFix = "Open System Settings > Privacy & Security > Automation, find the app you run sully from " +
		"(for example Terminal) and switch on Mail under it. Shortcut: open \"" + AutomationLink + "\""
)
